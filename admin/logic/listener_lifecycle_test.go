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
	"sync/atomic"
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

func runtimeListenerAt(t *testing.T, kv *fakeRouteBindingKV, key string) legacyconfig.Listener {
	t.Helper()
	var listener legacyconfig.Listener
	require.NoError(t, yaml.Unmarshal(kv.fakeValue(key), &listener))
	return listener
}

func TestListenerPublishHistoryRollbackAndDraftDeletion(t *testing.T) {
	store, clusterStore, kv := newTestListenerDraftStore(t)
	require.Equal(t, clusterStore.lifecycleKey(), store.lifecycleKey())
	ctx := context.Background()
	require.NoError(t, clusterStore.CreateRuntime(ctx, &legacyconfig.Cluster{
		Name: "backend", Type: "Static", Address: "127.0.0.1", Port: 20880,
	}))

	invalid, err := store.CreateDraft(ctx, schema.AdminObject{Kind: schema.KindAdminListener})
	require.NoError(t, err)
	_, err = store.Publish(ctx, invalid.ID, invalid.Revision)
	var issues schema.ValidationErrors
	require.ErrorAs(t, err, &issues)
	require.False(t, kv.fakeHasPrefix(store.root+"/"+Listeners+"/"))
	require.False(t, kv.fakeHasPrefix(store.root+"/"+listenerHistorySegment+"/"))

	draft, err := store.CreateDraft(ctx, testListenerObject("http-gateway", "0.0.0.0", 8888, "backend"))
	require.NoError(t, err)
	first, err := store.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)
	require.Equal(t, "http-gateway", first.RuntimeName)
	require.Equal(t, 8888, runtimeListenerAt(t, kv, store.runtimeKey("http-gateway")).Address.SocketAddress.Port)

	status, err := store.Status(ctx, draft.ID)
	require.NoError(t, err)
	require.True(t, status.PublishedExists)
	require.False(t, status.Dirty)
	diff, err := store.Diff(ctx, draft.ID)
	require.NoError(t, err)
	require.Empty(t, diff.Changes)

	current, err := store.GetDraft(ctx, draft.ID)
	require.NoError(t, err)
	current, err = store.UpdateDraft(ctx, draft.ID, testListenerObject("http-gateway", "0.0.0.0", 8889, "backend"), current.Revision)
	require.NoError(t, err)
	_, err = store.Publish(ctx, draft.ID, draft.Revision)
	require.ErrorIs(t, err, ErrListenerPublishConflict)

	second, err := store.Publish(ctx, draft.ID, current.Revision)
	require.NoError(t, err)
	require.Equal(t, 8889, runtimeListenerAt(t, kv, store.runtimeKey("http-gateway")).Address.SocketAddress.Port)

	history, err := store.History(ctx, draft.ID)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, float64(8888), history[0].Object.Spec["address"].(map[string]any)["port"])

	_, err = store.Rollback(ctx, draft.ID, history[0].Revision, current.Revision)
	require.ErrorIs(t, err, ErrListenerPublishConflict)
	rolled, err := store.Rollback(ctx, draft.ID, history[0].Revision, second.DraftRevision)
	require.NoError(t, err)
	require.Equal(t, 8888, runtimeListenerAt(t, kv, store.runtimeKey("http-gateway")).Address.SocketAddress.Port)

	history, err = store.History(ctx, draft.ID)
	require.NoError(t, err)
	require.Len(t, history, 3)
	require.Greater(t, history[2].Revision, history[1].Revision)

	require.NoError(t, store.DeleteDraft(ctx, draft.ID, rolled.DraftRevision))
	require.True(t, kv.fakeHasKey(store.runtimeKey("http-gateway")), "draft deletion must preserve the published listener")

	reopened, err := store.CreateFromPublished(ctx, "http-gateway")
	require.NoError(t, err)
	require.NotEqual(t, draft.ID, reopened.ID)
	history, err = store.History(ctx, reopened.ID)
	require.NoError(t, err)
	require.Len(t, history, 3, "a new draft for the same runtime Listener must retain its history")
}

func TestListenerPublishRejectsNameAddressClusterAndLegacyConflicts(t *testing.T) {
	store, clusterStore, kv := newTestListenerDraftStore(t)
	ctx := context.Background()
	require.NoError(t, clusterStore.CreateRuntime(ctx, &legacyconfig.Cluster{
		Name: "backend", Type: "Static", Address: "127.0.0.1", Port: 20880,
	}))

	// Empty routes publish cleanly even without referencing a Cluster.
	emptyRoutesDraft, err := store.CreateDraft(ctx, testListenerObject("apiconfig-only", "0.0.0.0", 8880, ""))
	require.NoError(t, err)
	_, err = store.Publish(ctx, emptyRoutesDraft.ID, emptyRoutesDraft.Revision)
	require.NoError(t, err)

	// Missing cluster is rejected strictly when routes are non-empty and exposes structured issues.
	missingCluster, err := store.CreateDraft(ctx, testListenerObject("bad-ref", "0.0.0.0", 8881, "does-not-exist"))
	require.NoError(t, err)
	_, err = store.Publish(ctx, missingCluster.ID, missingCluster.Revision)
	require.ErrorIs(t, err, ErrListenerClusterNotFound)
	var issues schema.ValidationErrors
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "spec.routes[0].route.cluster", issues[0].Path)

	// Publish a primary listener and test duplicate name / duplicate & overlapping address / immutable rename.
	primary, err := store.CreateDraft(ctx, testListenerObject("http-primary", "0.0.0.0", 8888, "backend"))
	require.NoError(t, err)
	published, err := store.Publish(ctx, primary.ID, primary.Revision)
	require.NoError(t, err)

	dupName, err := store.CreateDraft(ctx, testListenerObject("http-primary", "0.0.0.0", 8890, "backend"))
	require.NoError(t, err)
	_, err = store.Publish(ctx, dupName.ID, dupName.Revision)
	require.ErrorIs(t, err, ErrListenerNameConflict)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "metadata.name", issues[0].Path)

	dupAddr, err := store.CreateDraft(ctx, testListenerObject("http-secondary", "0.0.0.0", 8888, "backend"))
	require.NoError(t, err)
	_, err = store.Publish(ctx, dupAddr.ID, dupAddr.Revision)
	require.ErrorIs(t, err, ErrListenerAddressConflict)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "spec.address", issues[0].Path)

	// Specific address on the same port as published wildcard 0.0.0.0:8888 must also be rejected.
	overlapAddr, err := store.CreateDraft(ctx, testListenerObject("http-loopback-overlap", "127.0.0.1", 8888, "backend"))
	require.NoError(t, err)
	_, err = store.Publish(ctx, overlapAddr.ID, overlapAddr.Revision)
	require.ErrorIs(t, err, ErrListenerAddressConflict)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "spec.address", issues[0].Path)

	renamed, err := store.UpdateDraft(ctx, primary.ID, testListenerObject("http-renamed", "0.0.0.0", 8891, "backend"), published.DraftRevision)
	require.NoError(t, err)
	_, err = store.Publish(ctx, renamed.ID, renamed.Revision)
	require.ErrorIs(t, err, ErrListenerNameImmutable)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "metadata.name", issues[0].Path)

	// Stale draft after legacy WriteListener update fails with publish conflict.
	fromPublished, err := store.CreateFromPublished(ctx, "http-primary")
	require.NoError(t, err)
	legacy := runtimeListenerAt(t, kv, store.runtimeKey("http-primary"))
	legacy.Address.SocketAddress.Port = 8892
	require.NoError(t, clusterStore.WriteListener(ctx, &legacy, false))
	_, err = store.Publish(ctx, fromPublished.ID, fromPublished.Revision)
	require.ErrorIs(t, err, ErrListenerPublishConflict)
	require.Equal(t, 8892, runtimeListenerAt(t, kv, store.runtimeKey("http-primary")).Address.SocketAddress.Port)
}

func TestListenerRollbackRestoresDeletedRuntimeAndChecksClusterRefs(t *testing.T) {
	store, clusterStore, kv := newTestListenerDraftStore(t)
	ctx := context.Background()
	cluster := &legacyconfig.Cluster{Name: "backend", Type: "Static", Address: "127.0.0.1", Port: 20880}
	require.NoError(t, clusterStore.CreateRuntime(ctx, cluster))

	draft, err := store.CreateDraft(ctx, testListenerObject("http-gateway", "0.0.0.0", 8888, "backend"))
	require.NoError(t, err)
	published, err := store.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)

	// Referenced Cluster cannot be deleted while Listener is published.
	require.ErrorIs(t, clusterStore.DeleteRuntime(ctx, cluster.ID), ErrClusterReferenced)

	// Delete Listener via legacy API -> normal Publish conflicts, Rollback restores it.
	require.NoError(t, clusterStore.DeleteListener(ctx, "http-gateway"))
	_, err = store.Publish(ctx, draft.ID, published.DraftRevision)
	require.ErrorIs(t, err, ErrListenerPublishConflict)
	require.False(t, kv.fakeHasKey(store.runtimeKey("http-gateway")))

	// Delete the now-unreferenced Cluster -> Rollback must fail strict cluster check.
	require.NoError(t, clusterStore.DeleteRuntime(ctx, cluster.ID))
	_, err = store.Rollback(ctx, draft.ID, published.HistoryRevision, published.DraftRevision)
	require.ErrorIs(t, err, ErrListenerClusterNotFound)

	// Recreate Cluster -> Rollback succeeds and restores the Listener.
	require.NoError(t, clusterStore.CreateRuntime(ctx, &legacyconfig.Cluster{
		Name: "backend", Type: "Static", Address: "127.0.0.1", Port: 20880,
	}))
	restored, err := store.Rollback(ctx, draft.ID, published.HistoryRevision, published.DraftRevision)
	require.NoError(t, err)
	require.Equal(t, "http-gateway", restored.RuntimeName)
	require.True(t, kv.fakeHasKey(store.runtimeKey("http-gateway")))
}

func TestListenerPublishGuardsConcurrentClusterDeletion(t *testing.T) {
	store, clusterStore, kv := newTestListenerDraftStore(t)
	ctx := context.Background()
	cluster := &legacyconfig.Cluster{Name: "backend", Type: "Static", Address: "127.0.0.1", Port: 20880}
	require.NoError(t, clusterStore.CreateRuntime(ctx, cluster))

	draft, err := store.CreateDraft(ctx, testListenerObject("http-gateway", "0.0.0.0", 8888, "backend"))
	require.NoError(t, err)

	triggered := false
	guarded := *store
	guarded.kv = &hookedRouteBindingKV{
		routeBindingKV: kv,
		afterGet: func(key string) {
			if triggered || key != store.root+"/"+Clusters+"/" {
				return
			}
			triggered = true
			require.NoError(t, clusterStore.DeleteRuntime(ctx, cluster.ID))
		},
	}
	_, err = guarded.Publish(ctx, draft.ID, draft.Revision)
	require.True(t, triggered)
	require.True(t, errors.Is(err, ErrListenerPublishConflict) || errors.Is(err, ErrListenerClusterNotFound))
	require.False(t, kv.fakeHasKey(store.runtimeKey("http-gateway")))
}

func TestListenerExtensionValidatorBlocksPublishAndRollback(t *testing.T) {
	registry, err := schema.DefaultRegistry()
	require.NoError(t, err)

	const forbiddenFilter = "dgp.filter.http.forbidden.listener"
	var enforceForbidden atomic.Bool
	t.Cleanup(func() { enforceForbidden.Store(false) })

	err = registry.RegisterValidator(schema.KindAdminListener, func(object schema.AdminObject) []schema.ValidationIssue {
		if !enforceForbidden.Load() {
			return nil
		}
		rawFilters, _ := object.Spec["httpFilters"].([]any)
		for _, item := range rawFilters {
			entry, ok := item.(map[string]any)
			if ok && entry["name"] == forbiddenFilter {
				return []schema.ValidationIssue{{
					Path:    "spec.httpFilters",
					Code:    "forbidden_filter",
					Message: "forbidden filter",
				}}
			}
		}
		return nil
	})
	require.NoError(t, err)

	listenerWithFilter := func(name string, port int, filterName string) schema.AdminObject {
		obj := testListenerObject(name, "0.0.0.0", port, "backend")
		obj.Spec["httpFilters"] = []any{map[string]any{"name": filterName}}
		return obj
	}

	store, clusterStore, kv := newTestListenerDraftStore(t)
	ctx := context.Background()
	require.NoError(t, clusterStore.CreateRuntime(ctx, &legacyconfig.Cluster{
		Name: "backend", Type: "Static", Address: "127.0.0.1", Port: 20880,
	}))

	// Seed a published listener whose history revision 1 contains the forbidden filter.
	draft, err := store.CreateDraft(ctx, listenerWithFilter("http-ext", 8896, forbiddenFilter))
	require.NoError(t, err)
	first, err := store.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)

	updated, err := store.UpdateDraft(ctx, draft.ID, listenerWithFilter("http-ext", 8896, "dgp.filter.http.httpproxy"), first.DraftRevision)
	require.NoError(t, err)
	second, err := store.Publish(ctx, updated.ID, updated.Revision)
	require.NoError(t, err)

	runtimeBefore := append([]byte(nil), kv.fakeValue(store.runtimeKey("http-ext"))...)
	genBefore, _, err := store.readNumber(ctx, store.lifecycleKey())
	require.NoError(t, err)

	enforceForbidden.Store(true)

	// Preview/validate path rejects via the same default registry.
	var issues schema.ValidationErrors
	_, err = schema.CompileAdminListener(registry, listenerWithFilter("http-ext-preview", 8897, forbiddenFilter))
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)

	// Publish must fail without writing runtime or history.
	blockedDraft, err := store.CreateDraft(ctx, listenerWithFilter("http-ext-blocked", 8897, forbiddenFilter))
	require.NoError(t, err)
	_, err = store.Publish(ctx, blockedDraft.ID, blockedDraft.Revision)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)
	require.False(t, kv.fakeHasKey(store.runtimeKey("http-ext-blocked")))
	require.False(t, kv.fakeHasPrefix(store.historyPrefix("http-ext-blocked")))

	// Rollback to historical revision containing the forbidden filter must fail without mutating runtime or history.
	_, err = store.Rollback(ctx, draft.ID, first.HistoryRevision, second.DraftRevision)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)
	require.Equal(t, runtimeBefore, kv.fakeValue(store.runtimeKey("http-ext")))
	history, err := store.History(ctx, draft.ID)
	require.NoError(t, err)
	require.Len(t, history, 2)

	genAfter, _, err := store.readNumber(ctx, store.lifecycleKey())
	require.NoError(t, err)
	require.Equal(t, genBefore, genAfter)
}
