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
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

func runtimePluginGroupAt(t *testing.T, kv *fakeRouteBindingKV, key string) schema.PluginGroup {
	t.Helper()
	var group schema.PluginGroup
	require.NoError(t, yaml.Unmarshal(kv.fakeValue(key), &group))
	return group
}

func TestPluginGroupPublishHistoryRollbackAndDraftDeletion(t *testing.T) {
	store, kv := newTestPluginGroupDraftStore(t)
	ctx := context.Background()

	invalid, err := store.CreateDraft(ctx, schema.AdminObject{Kind: schema.KindAdminPluginGroup})
	require.NoError(t, err)
	_, err = store.Publish(ctx, invalid.ID, invalid.Revision)
	var issues schema.ValidationErrors
	require.ErrorAs(t, err, &issues)
	require.False(t, kv.fakeHasPrefix(store.runtimePrefix()))
	require.False(t, kv.fakeHasPrefix(store.root+"/"+pluginGroupHistorySegment+"/"))

	draft, err := store.CreateDraft(ctx, testPluginGroupObject("security-core", "v1", constant.HTTPCorsFilter))
	require.NoError(t, err)
	first, err := store.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)
	require.Equal(t, "security-core", first.RuntimeName)
	require.Equal(t, "v1", runtimePluginGroupAt(t, kv, store.runtimeKey("security-core")).Description)

	status, err := store.Status(ctx, draft.ID)
	require.NoError(t, err)
	require.True(t, status.PublishedExists)
	require.False(t, status.Dirty)
	diff, err := store.Diff(ctx, draft.ID)
	require.NoError(t, err)
	require.Empty(t, diff.Changes)

	current, err := store.GetDraft(ctx, draft.ID)
	require.NoError(t, err)
	current, err = store.UpdateDraft(ctx, draft.ID, testPluginGroupObject("security-core", "v2", constant.HTTPCorsFilter, constant.HTTPRateLimitFilter), current.Revision)
	require.NoError(t, err)
	_, err = store.Publish(ctx, draft.ID, draft.Revision)
	require.ErrorIs(t, err, ErrPluginGroupPublishConflict)

	second, err := store.Publish(ctx, draft.ID, current.Revision)
	require.NoError(t, err)
	require.Len(t, runtimePluginGroupAt(t, kv, store.runtimeKey("security-core")).HTTPFilters, 2)

	history, err := store.History(ctx, draft.ID)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, "v1", history[0].Object.Spec["description"])

	_, err = store.Rollback(ctx, draft.ID, history[0].Revision, current.Revision)
	require.ErrorIs(t, err, ErrPluginGroupPublishConflict)
	rolled, err := store.Rollback(ctx, draft.ID, history[0].Revision, second.DraftRevision)
	require.NoError(t, err)
	require.Equal(t, "v1", runtimePluginGroupAt(t, kv, store.runtimeKey("security-core")).Description)

	history, err = store.History(ctx, draft.ID)
	require.NoError(t, err)
	require.Len(t, history, 3)

	require.NoError(t, store.DeleteDraft(ctx, draft.ID, rolled.DraftRevision))
	require.True(t, kv.fakeHasKey(store.runtimeKey("security-core")), "draft deletion must keep published group")

	reopened, err := store.CreateFromPublished(ctx, "security-core")
	require.NoError(t, err)
	history, err = store.History(ctx, reopened.ID)
	require.NoError(t, err)
	require.Len(t, history, 3, "reopening a draft from the same published group preserves history")
}

func TestPluginGroupPublishConflictsDirectCRUDAndRollbackRestore(t *testing.T) {
	store, kv := newTestPluginGroupDraftStore(t)
	ctx := context.Background()

	// Direct CRUD accepts omitted Kind, lists, reads YAML, updates, and rejects duplicates.
	kindless := testPluginGroupObject("edge-auth", "direct v1", constant.HTTPAuthOPAFilter)
	kindless.Kind = ""
	created, err := store.CreatePublished(ctx, kindless)
	require.NoError(t, err)
	require.Equal(t, "edge-auth", created.Name)

	// Legacy entries without http_filters decode with a non-nil empty slice for JSON safety.
	kv.fakePut(store.runtimeKey("legacy-empty"), []byte("groupName: legacy-empty\n"))
	listedWithLegacy, err := store.ListPublished(ctx)
	require.NoError(t, err)
	require.Len(t, listedWithLegacy, 2)
	require.NotNil(t, listedWithLegacy[1].HTTPFilters)
	require.Empty(t, listedWithLegacy[1].HTTPFilters)
	require.NoError(t, store.DeletePublished(ctx, "legacy-empty"))

	_, err = store.CreatePublished(ctx, testPluginGroupObject("edge-auth", "dup", constant.HTTPAuthOPAFilter))
	require.ErrorIs(t, err, ErrPluginGroupNameConflict)

	listed, err := store.ListPublished(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, "edge-auth", listed[0].Name)

	rawYAML, err := store.GetPublishedYAML(ctx, "edge-auth")
	require.NoError(t, err)
	require.Contains(t, rawYAML, constant.HTTPAuthOPAFilter)

	// New draft colliding with published name is rejected.
	dupDraft, err := store.CreateDraft(ctx, testPluginGroupObject("edge-auth", "conflict", constant.HTTPCorsFilter))
	require.NoError(t, err)
	_, err = store.Publish(ctx, dupDraft.ID, dupDraft.Revision)
	require.ErrorIs(t, err, ErrPluginGroupNameConflict)

	// Direct update makes previously seeded draft stale.
	seeded, err := store.CreateFromPublished(ctx, "edge-auth")
	require.NoError(t, err)
	_, err = store.UpdatePublished(ctx, testPluginGroupObject("edge-auth", "direct v2", constant.HTTPAuthOPAFilter))
	require.NoError(t, err)
	_, err = store.Publish(ctx, seeded.ID, seeded.Revision)
	require.ErrorIs(t, err, ErrPluginGroupPublishConflict)

	// Publish a fresh draft, test immutable rename, delete published group, then restore via rollback.
	fresh, err := store.CreateDraft(ctx, testPluginGroupObject("observability", "metrics", constant.HTTPAccessLogFilter))
	require.NoError(t, err)
	published, err := store.Publish(ctx, fresh.ID, fresh.Revision)
	require.NoError(t, err)

	renamed, err := store.UpdateDraft(ctx, fresh.ID, testPluginGroupObject("observability-v2", "renamed", constant.HTTPAccessLogFilter), published.DraftRevision)
	require.NoError(t, err)
	_, err = store.Publish(ctx, renamed.ID, renamed.Revision)
	require.ErrorIs(t, err, ErrPluginGroupNameImmutable)

	require.NoError(t, store.DeletePublished(ctx, "observability"))
	require.False(t, kv.fakeHasKey(store.runtimeKey("observability")))
	require.ErrorIs(t, store.DeletePublished(ctx, "observability"), ErrPluginGroupRuntimeNotFound)

	restored, err := store.Rollback(ctx, fresh.ID, published.HistoryRevision, renamed.Revision)
	require.NoError(t, err)
	require.Equal(t, "observability", restored.RuntimeName)
	require.True(t, kv.fakeHasKey(store.runtimeKey("observability")))
}
