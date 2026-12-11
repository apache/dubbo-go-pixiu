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
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

func TestPluginGroupTransactionsStayBoundedInRealEtcd(t *testing.T) {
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

	store, err := NewPluginGroupDraftStore(client, "/pixiu/test/plugin-group-transaction-limit")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Seed 130 published plugin groups so any per-key txn comparison would exceed MaxTxnOps=128.
	for i := 1; i <= 130; i++ {
		group := schema.PluginGroup{
			Name:        fmt.Sprintf("seed-group-%03d", i),
			HTTPFilters: []schema.PluginGroupFilter{{Name: constant.HTTPCorsFilter}},
		}
		value, marshalErr := yaml.Marshal(group)
		require.NoError(t, marshalErr)
		_, err = client.Put(ctx, store.runtimeKey(group.Name), string(value))
		require.NoError(t, err)
	}

	draft, err := store.CreateDraft(ctx, testPluginGroupObject("published-131", "bounded txn", constant.HTTPRateLimitFilter))
	require.NoError(t, err)
	published, err := store.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)
	require.Equal(t, "published-131", published.RuntimeName)

	// Concurrent publishes for the same name serialize cleanly on the generation key.
	first, err := store.CreateDraft(ctx, testPluginGroupObject("concurrent-group", "a", constant.HTTPCorsFilter))
	require.NoError(t, err)
	second, err := store.CreateDraft(ctx, testPluginGroupObject("concurrent-group", "b", constant.HTTPAuthOPAFilter))
	require.NoError(t, err)
	results := make(chan error, 2)
	for _, candidate := range []PluginGroupDraft{first, second} {
		go func(candidate PluginGroupDraft) {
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
	require.True(t, errors.Is(conflict, ErrPluginGroupPublishConflict) || errors.Is(conflict, ErrPluginGroupNameConflict), "unexpected error: %v", conflict)

	// Legacy staged release and draft publish for the same name serialize on plugin-group-generation.
	stagedYAML := "name: race-legacy-group\nhttp_filters:\n  - name: dgp.filter.http.cors\n"
	_, err = client.Put(ctx, store.legacyStagedPrefix()+"race-legacy-group", stagedYAML)
	require.NoError(t, err)
	raceDraft, err := store.CreateDraft(ctx, testPluginGroupObject("race-legacy-group", "draft", constant.HTTPRateLimitFilter))
	require.NoError(t, err)

	raceResults := make(chan error, 2)
	go func() {
		raceResults <- store.PublishLegacyStaged(ctx)
	}()
	go func() {
		_, publishErr := store.Publish(ctx, raceDraft.ID, raceDraft.Revision)
		raceResults <- publishErr
	}()
	r1, r2 := <-raceResults, <-raceResults
	require.True(t, (r1 == nil) != (r2 == nil), "exactly one of legacy staged publish and draft publish must succeed: %v, %v", r1, r2)
	raceErr := r1
	if raceErr == nil {
		raceErr = r2
	}
	require.True(t, errors.Is(raceErr, ErrPluginGroupPublishConflict) || errors.Is(raceErr, ErrPluginGroupNameConflict), "unexpected error: %v", raceErr)
}
