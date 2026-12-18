/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to you under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package logic

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"
	"time"
)

import (
	"github.com/stretchr/testify/require"

	clientv3 "go.etcd.io/etcd/client/v3"

	"go.etcd.io/etcd/server/v3/embed"

	"gopkg.in/yaml.v3"
)

import (
	legacyconfig "github.com/apache/dubbo-go-pixiu/pkg/config"
)

func TestListenerTransactionsStayBoundedAndSerializeWithClustersInRealEtcd(t *testing.T) {
	etcdConfig := embed.NewConfig()
	etcdConfig.Dir = t.TempDir()
	etcdConfig.LogLevel = "error"
	etcdConfig.MaxTxnOps = 128
	etcdConfig.LCUrls = []url.URL{{Scheme: "http", Host: "127.0.0.1:0"}}
	etcdConfig.ACUrls = etcdConfig.LCUrls
	etcdConfig.LPUrls = []url.URL{{Scheme: "http", Host: "127.0.0.1:0"}}
	etcdConfig.APUrls = etcdConfig.LPUrls
	etcdConfig.InitialCluster = etcdConfig.InitialClusterFromName(etcdConfig.Name)
	etcd, err := embed.StartEtcd(etcdConfig)
	require.NoError(t, err)
	t.Cleanup(etcd.Close)
	select {
	case <-etcd.Server.ReadyNotify():
	case <-time.After(10 * time.Second):
		t.Fatal("embedded etcd did not start")
	}

	client, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{etcd.Clients[0].Addr().String()},
		DialTimeout: 5 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })

	root := "/pixiu/test/listener-transaction-limit"
	listenerStore, err := NewListenerDraftStore(client, root)
	require.NoError(t, err)
	clusterStore, err := NewClusterDraftStore(client, root)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Seed 130 clusters and 130 listeners so any per-key txn comparison would exceed MaxTxnOps=128.
	for id := 1; id <= 130; id++ {
		cluster := legacyconfig.Cluster{ID: id, Name: fmt.Sprintf("seed-cluster-%03d", id), Type: "Static", Address: "127.0.0.1", Port: 20000 + id}
		value, marshalErr := yaml.Marshal(cluster)
		require.NoError(t, marshalErr)
		_, err = client.Put(ctx, clusterStore.runtimeKey(id), string(value))
		require.NoError(t, err)

		var listener legacyconfig.Listener
		listener.Name = fmt.Sprintf("seed-listener-%03d", id)
		listener.Address.SocketAddress.Address = "0.0.0.0"
		listener.Address.SocketAddress.Port = 30000 + id
		listenerBytes, marshalErr := yaml.Marshal(listener)
		require.NoError(t, marshalErr)
		_, err = client.Put(ctx, listenerStore.runtimeKey(listener.Name), string(listenerBytes))
		require.NoError(t, err)
	}
	_, err = client.Put(ctx, clusterStore.counterKey(), "130")
	require.NoError(t, err)

	draft, err := listenerStore.CreateDraft(ctx, testListenerObject("published-131", "0.0.0.0", 31131, "seed-cluster-130"))
	require.NoError(t, err)
	published, err := listenerStore.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)
	require.Equal(t, "published-131", published.RuntimeName)

	// Duplicate and overlapping wildcard/specific socket addresses and missing cluster are rejected.
	dupAddr, err := listenerStore.CreateDraft(ctx, testListenerObject("dup-addr", "0.0.0.0", 31131, "seed-cluster-130"))
	require.NoError(t, err)
	_, err = listenerStore.Publish(ctx, dupAddr.ID, dupAddr.Revision)
	require.ErrorIs(t, err, ErrListenerAddressConflict)

	overlapSpecific, err := listenerStore.CreateDraft(ctx, testListenerObject("overlap-specific", "127.0.0.1", 31131, "seed-cluster-130"))
	require.NoError(t, err)
	_, err = listenerStore.Publish(ctx, overlapSpecific.ID, overlapSpecific.Revision)
	require.ErrorIs(t, err, ErrListenerAddressConflict)

	missingRef, err := listenerStore.CreateDraft(ctx, testListenerObject("missing-ref", "0.0.0.0", 31132, "unknown-cluster"))
	require.NoError(t, err)
	_, err = listenerStore.Publish(ctx, missingRef.ID, missingRef.Revision)
	require.ErrorIs(t, err, ErrListenerClusterNotFound)

	// Concurrent publishes claiming overlapping wildcard and specific addresses on the same port serialize cleanly.
	first, err := listenerStore.CreateDraft(ctx, testListenerObject("concurrent-a", "0.0.0.0", 31200, "seed-cluster-001"))
	require.NoError(t, err)
	second, err := listenerStore.CreateDraft(ctx, testListenerObject("concurrent-b", "127.0.0.1", 31200, "seed-cluster-001"))
	require.NoError(t, err)
	results := make(chan error, 2)
	for _, candidate := range []ListenerDraft{first, second} {
		go func(candidate ListenerDraft) {
			_, publishErr := listenerStore.Publish(ctx, candidate.ID, candidate.Revision)
			results <- publishErr
		}(candidate)
	}
	one, two := <-results, <-results
	require.True(t, (one == nil) != (two == nil), "exactly one concurrent publish must succeed: %v, %v", one, two)
	conflict := one
	if conflict == nil {
		conflict = two
	}
	require.True(t, errors.Is(conflict, ErrListenerPublishConflict) || errors.Is(conflict, ErrListenerAddressConflict), "unexpected error: %v", conflict)

	// Concurrent Cluster delete vs Listener publish referencing that Cluster can never leave an orphan reference.
	raceCluster := &legacyconfig.Cluster{Name: "race-target", Type: "Static", Address: "127.0.0.1", Port: 21000}
	require.NoError(t, clusterStore.CreateRuntime(ctx, raceCluster))
	raceListener, err := listenerStore.CreateDraft(ctx, testListenerObject("race-listener", "0.0.0.0", 31300, "race-target"))
	require.NoError(t, err)

	deleteErrCh := make(chan error, 1)
	publishErrCh := make(chan error, 1)
	go func() {
		deleteErrCh <- clusterStore.DeleteRuntime(ctx, raceCluster.ID)
	}()
	go func() {
		_, publishErr := listenerStore.Publish(ctx, raceListener.ID, raceListener.Revision)
		publishErrCh <- publishErr
	}()
	deleteErr := <-deleteErrCh
	publishErr := <-publishErrCh
	require.True(t, (deleteErr == nil) != (publishErr == nil), "delete and publish must serialize cleanly: delete=%v publish=%v", deleteErr, publishErr)
	_, _, clusterExists, err := clusterStore.getPublished(ctx, raceCluster.ID)
	require.NoError(t, err)
	_, _, listenerExists, err := listenerStore.getPublished(ctx, "race-listener")
	require.NoError(t, err)
	require.False(t, listenerExists && !clusterExists, "published listener must never reference a deleted cluster")
}
