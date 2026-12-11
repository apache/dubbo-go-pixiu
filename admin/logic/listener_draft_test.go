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
	"testing"
)

import (
	"github.com/stretchr/testify/require"

	"gopkg.in/yaml.v3"
)

import (
	legacyconfig "github.com/apache/dubbo-go-pixiu/pkg/config"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

func newTestListenerDraftStore(t *testing.T) (*ListenerDraftStore, *ClusterDraftStore, *fakeRouteBindingKV) {
	t.Helper()
	kv := newFakeRouteBindingKV()
	root := "/pixiu/config/api"
	listenerStore, err := NewListenerDraftStore(kv, root)
	require.NoError(t, err)
	clusterStore, err := NewClusterDraftStore(kv, root)
	require.NoError(t, err)
	return listenerStore, clusterStore, kv
}

func testListenerObject(name, address string, port any, clusterName string) schema.AdminObject {
	routes := []any{}
	if clusterName != "" {
		routes = append(routes, map[string]any{
			"match": map[string]any{"prefix": "/"},
			"route": map[string]any{
				"cluster":                     clusterName,
				"clusterNotFoundResponseCode": 503,
			},
		})
	}
	return schema.AdminObject{
		Kind:     schema.KindAdminListener,
		Metadata: schema.ObjectMetadata{Name: name},
		Spec: map[string]any{
			"address": map[string]any{
				"address": address,
				"port":    port,
			},
			"routes": routes,
			"httpFilters": []any{
				map[string]any{"name": "dgp.filter.http.httpproxy"},
			},
		},
	}
}

func seedRuntimeListener(t *testing.T, kv *fakeRouteBindingKV, store *ListenerDraftStore, listener legacyconfig.Listener) []byte {
	t.Helper()
	value, err := yaml.Marshal(listener)
	require.NoError(t, err)
	kv.fakePut(store.runtimeKey(listener.Name), value)
	return value
}

func TestListenerDraftSavesInvalidObjectAndRejectsCompile(t *testing.T) {
	store, _, kv := newTestListenerDraftStore(t)
	object := schema.AdminObject{
		Kind: schema.KindAdminListener,
		Spec: map[string]any{"address": map[string]any{"port": float64(0)}},
	}
	created, err := store.CreateDraft(context.Background(), object)
	require.NoError(t, err)
	require.Len(t, created.ID, 32)
	require.Positive(t, created.Revision)
	require.True(t, kv.fakeHasKey(store.draftKey(created.ID)))
	require.False(t, kv.fakeHasPrefix(store.root+"/"+Listeners+"/"))

	read, err := store.GetDraft(context.Background(), created.ID)
	require.NoError(t, err)
	require.Equal(t, object, read.Object)

	listed, err := store.ListDrafts(context.Background())
	require.NoError(t, err)
	require.Equal(t, []ListenerDraft{read}, listed)

	registry, err := schema.NewBuiltinRegistry()
	require.NoError(t, err)
	_, err = schema.CompileAdminListener(registry, read.Object)
	var issues schema.ValidationErrors
	require.ErrorAs(t, err, &issues)
	require.Contains(t, err.Error(), "metadata.name")

	status, err := store.Status(context.Background(), created.ID)
	require.NoError(t, err)
	require.True(t, status.DraftExists)
	require.False(t, status.PublishedExists)
	require.True(t, status.Dirty)

	diff, err := store.Diff(context.Background(), created.ID)
	require.NoError(t, err)
	require.Nil(t, diff.Published)
	require.NotEmpty(t, diff.Changes)
}

func TestListenerDraftFromPublishedStatusDiffAndRevision(t *testing.T) {
	store, _, kv := newTestListenerDraftStore(t)
	var published legacyconfig.Listener
	require.NoError(t, yaml.Unmarshal([]byte(`name: http-8888
address:
  socket-address:
    address: 0.0.0.0
    port: 8888
route_config:
  routes:
    - match:
        prefix: /
      route:
        cluster: backend
        cluster_not_found_response_code: 503
http_filters:
  - name: dgp.filter.http.httpproxy
`), &published))
	raw := seedRuntimeListener(t, kv, store, published)

	draft, err := store.CreateFromPublished(context.Background(), "http-8888")
	require.NoError(t, err)
	require.Equal(t, "http-8888", draft.SourceName)

	status, err := store.Status(context.Background(), draft.ID)
	require.NoError(t, err)
	require.True(t, status.PublishedExists)
	require.False(t, status.Dirty)
	require.Positive(t, status.PublishedRevision)

	diff, err := store.Diff(context.Background(), draft.ID)
	require.NoError(t, err)
	require.NotNil(t, diff.Published)
	require.Empty(t, diff.Changes)

	modified := testListenerObject("http-8888", "0.0.0.0", 8889, "backend")
	updated, err := store.UpdateDraft(context.Background(), draft.ID, modified, draft.Revision)
	require.NoError(t, err)
	require.Greater(t, updated.Revision, draft.Revision)
	require.Equal(t, "http-8888", updated.SourceName)

	status, err = store.Status(context.Background(), draft.ID)
	require.NoError(t, err)
	require.True(t, status.Dirty)

	diff, err = store.Diff(context.Background(), draft.ID)
	require.NoError(t, err)
	require.Equal(t, []ListenerDiffChange{{Path: "spec.address.port", Before: float64(8888), After: float64(8889)}}, diff.Changes)
	require.Equal(t, raw, kv.fakeValue(store.runtimeKey("http-8888")), "draft writes must leave runtime keys unchanged")

	_, err = store.UpdateDraft(context.Background(), draft.ID, modified, draft.Revision)
	require.ErrorIs(t, err, ErrListenerDraftConflict)
	_, err = store.UpdateDraft(context.Background(), draft.ID, modified, 0)
	require.ErrorContains(t, err, "expectedRevision")
	_, err = store.CreateFromPublished(context.Background(), "missing")
	require.ErrorIs(t, err, ErrListenerRuntimeNotFound)
	_, err = store.CreateFromPublished(context.Background(), "bad/name")
	require.ErrorContains(t, err, "sourceName")
	_, err = store.CreateDraft(context.Background(), schema.AdminObject{Kind: schema.KindAdminCluster})
	require.ErrorContains(t, err, schema.KindAdminListener)
}

func TestListenerValidateRuntimeConstraints(t *testing.T) {
	store, clusterStore, kv := newTestListenerDraftStore(t)
	ctx := context.Background()
	require.NoError(t, clusterStore.CreateRuntime(ctx, &legacyconfig.Cluster{
		Name: "backend", Type: "Static", Address: "127.0.0.1", Port: 20880,
	}))
	var existing legacyconfig.Listener
	require.NoError(t, yaml.Unmarshal([]byte(`name: http-8888
address:
  socket-address:
    address: 0.0.0.0
    port: 8888
`), &existing))
	seedRuntimeListener(t, kv, store, existing)

	registry, err := schema.NewBuiltinRegistry()
	require.NoError(t, err)

	// Brand-new listener hitting duplicate name, duplicate socket address, and missing cluster.
	badCompiled, err := schema.CompileAdminListener(registry, testListenerObject("http-8888", "0.0.0.0", 8888, "missing-cluster"))
	require.NoError(t, err)
	err = store.ValidateRuntimeConstraints(ctx, "", badCompiled)
	var issues schema.ValidationErrors
	require.ErrorAs(t, err, &issues)
	paths := map[string]string{}
	for _, item := range issues {
		paths[item.Path] = item.Code
	}
	require.Equal(t, "duplicate", paths["metadata.name"])
	require.Equal(t, "duplicate", paths["spec.address"])
	require.Equal(t, "not_found", paths["spec.routes[0].route.cluster"])

	// Linked draft editing the published listener keeps its own name and address cleanly.
	linked, err := store.CreateFromPublished(ctx, "http-8888")
	require.NoError(t, err)
	sameCompiled, err := schema.CompileAdminListener(registry, testListenerObject("http-8888", "0.0.0.0", 8888, "backend"))
	require.NoError(t, err)
	require.NoError(t, store.ValidateRuntimeConstraints(ctx, linked.ID, sameCompiled))

	// Linked draft attempting to rename is rejected as immutable.
	renamedCompiled, err := schema.CompileAdminListener(registry, testListenerObject("http-9999", "0.0.0.0", 9999, "backend"))
	require.NoError(t, err)
	err = store.ValidateRuntimeConstraints(ctx, linked.ID, renamedCompiled)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "metadata.name", issues[0].Path)
	require.Equal(t, "immutable", issues[0].Code)

	// Empty routes are allowed without any Cluster reference.
	emptyRoutesCompiled, err := schema.CompileAdminListener(registry, testListenerObject("dubbo-gateway", "0.0.0.0", 8899, ""))
	require.NoError(t, err)
	require.NoError(t, store.ValidateRuntimeConstraints(ctx, "", emptyRoutesCompiled))

	// Wildcard vs specific address on the same port must be flagged as overlapping.
	overlapCompiled, err := schema.CompileAdminListener(registry, testListenerObject("specific-8888", "127.0.0.1", 8888, "backend"))
	require.NoError(t, err)
	err = store.ValidateRuntimeConstraints(ctx, "", overlapCompiled)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "spec.address", issues[0].Path)
	require.Equal(t, "duplicate", issues[0].Code)

	// Distinct specific IPv4 addresses on the same port do not overlap.
	var loopback legacyconfig.Listener
	require.NoError(t, yaml.Unmarshal([]byte("name: loopback-9000\naddress:\n  socket-address:\n    address: 127.0.0.1\n    port: 9000\n"), &loopback))
	seedRuntimeListener(t, kv, store, loopback)
	peerSpecific, err := schema.CompileAdminListener(registry, testListenerObject("loopback-9000-b", "127.0.0.2", 9000, "backend"))
	require.NoError(t, err)
	require.NoError(t, store.ValidateRuntimeConstraints(ctx, "", peerSpecific))
	wildcardOverlap, err := schema.CompileAdminListener(registry, testListenerObject("wildcard-9000", "0.0.0.0", 9000, "backend"))
	require.NoError(t, err)
	err = store.ValidateRuntimeConstraints(ctx, "", wildcardOverlap)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "spec.address", issues[0].Path)
}

func TestListenerDiffPreservesDottedFilterConfigKeys(t *testing.T) {
	store, _, kv := newTestListenerDraftStore(t)
	var published legacyconfig.Listener
	require.NoError(t, yaml.Unmarshal([]byte(`name: dotted-keys
address:
  socket-address:
    address: 127.0.0.1
    port: 8895
http_filters:
  - name: dgp.filter.http.custom
    config:
      a:
        b: 1
      a.b: 2
`), &published))
	seedRuntimeListener(t, kv, store, published)

	draft, err := store.CreateFromPublished(context.Background(), "dotted-keys")
	require.NoError(t, err)

	updatedObj := draft.Object.Clone()
	filters := updatedObj.Spec["httpFilters"].([]any)
	cfg := filters[0].(map[string]any)["config"].(map[string]any)
	cfg["a"].(map[string]any)["b"] = 99
	_, err = store.UpdateDraft(context.Background(), draft.ID, updatedObj, draft.Revision)
	require.NoError(t, err)

	diff, err := store.Diff(context.Background(), draft.ID)
	require.NoError(t, err)
	require.Equal(t, []ListenerDiffChange{{
		Path:   "spec.httpFilters[0].config.a.b",
		Before: float64(1),
		After:  float64(99),
	}}, diff.Changes)
}
