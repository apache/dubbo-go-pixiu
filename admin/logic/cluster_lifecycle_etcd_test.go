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
	"strconv"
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

func TestClusterTransactionsStayBoundedWithRealEtcd(t *testing.T) {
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
	client, err := clientv3.New(clientv3.Config{Endpoints: []string{etcd.Clients[0].Addr().String()}, DialTimeout: 5 * time.Second})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	store, err := NewClusterDraftStore(client, "/pixiu/test/cluster-transaction-limit")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Seed the boundary using real etcd. The old per-Cluster comparisons made
	// CreateRuntime for #127 and Publish for #128 exceed MaxTxnOps.
	for id := 1; id <= 126; id++ {
		cluster := legacyconfig.Cluster{ID: id, Name: fmt.Sprintf("seed-%03d", id), Type: "Static", Address: "127.0.0.1", Port: 20880}
		value, marshalErr := yaml.Marshal(cluster)
		require.NoError(t, marshalErr)
		_, err = client.Put(ctx, store.runtimeKey(id), string(value))
		require.NoError(t, err)
	}
	_, err = client.Put(ctx, store.counterKey(), "126")
	require.NoError(t, err)

	legacy := &legacyconfig.Cluster{Name: "legacy-127", Type: "Static", Address: "127.0.0.1", Port: 20880}
	require.NoError(t, store.CreateRuntime(ctx, legacy))
	require.Equal(t, 127, legacy.ID)
	draft, err := store.CreateDraft(ctx, testClusterObject("published-128", "127.0.0.1", 20880))
	require.NoError(t, err)
	published, err := store.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)
	require.Equal(t, 128, published.RuntimeID)

	duplicate, err := store.CreateDraft(ctx, testClusterObject(legacy.Name, "127.0.0.1", 20880))
	require.NoError(t, err)
	_, err = store.Publish(ctx, duplicate.ID, duplicate.Revision)
	require.ErrorIs(t, err, ErrClusterNameConflict)
	require.ErrorIs(t, store.CreateRuntime(ctx, &legacyconfig.Cluster{Name: "published-128"}), ErrClusterNameConflict)

	// Listener scans must also stay outside the transaction comparison list.
	for id := 1; id <= 130; id++ {
		listener := legacyconfig.Listener{Name: "listener-" + strconv.Itoa(id)}
		value, marshalErr := yaml.Marshal(listener)
		require.NoError(t, marshalErr)
		_, err = client.Put(ctx, store.root+"/"+Listeners+"/"+listener.Name, string(value))
		require.NoError(t, err)
	}
	legacy.Name = "renamed-127"
	require.NoError(t, store.UpdateRuntime(ctx, legacy))
	require.NoError(t, store.DeleteRuntime(ctx, legacy.ID))
	_, _, exists, err := store.getPublished(ctx, legacy.ID)
	require.NoError(t, err)
	require.False(t, exists)

	// Concurrent Admin writes to the same name still serialize on generation.
	first, err := store.CreateDraft(ctx, testClusterObject("concurrent", "127.0.0.1", 20880))
	require.NoError(t, err)
	second, err := store.CreateDraft(ctx, testClusterObject("concurrent", "127.0.0.2", 20880))
	require.NoError(t, err)
	results := make(chan error, 2)
	for _, candidate := range []ClusterDraft{first, second} {
		go func(candidate ClusterDraft) {
			_, publishErr := store.Publish(ctx, candidate.ID, candidate.Revision)
			results <- publishErr
		}(candidate)
	}
	one, two := <-results, <-results
	require.True(t, (one == nil) != (two == nil), "exactly one concurrent publish must succeed: %v, %v", one, two)
	conflict := one
	if conflict == nil {
		conflict = two
	}
	require.True(t, errors.Is(conflict, ErrClusterPublishConflict) || errors.Is(conflict, ErrClusterNameConflict), "unexpected concurrent publish error: %v", conflict)
}
