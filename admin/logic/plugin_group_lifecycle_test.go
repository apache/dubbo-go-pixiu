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
	"encoding/json"
	"sync/atomic"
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

	// Legacy entries without http_filters are explicitly flagged with LegacyFormat
	// and keep a non-nil empty http_filters slice for JSON safety.
	legacyRaw := []byte("groupName: legacy-empty\nplugins:\n  - name: rate limit\n    externalLookupName: ExternalPluginRateLimit\n")
	kv.fakePut(store.runtimeKey("legacy-empty"), legacyRaw)
	listedWithLegacy, err := store.ListPublished(ctx)
	require.NoError(t, err)
	require.Len(t, listedWithLegacy, 2)
	require.False(t, listedWithLegacy[0].LegacyFormat)
	require.True(t, listedWithLegacy[1].LegacyFormat)
	require.Equal(t, "legacy-empty", listedWithLegacy[1].Name)
	require.NotNil(t, listedWithLegacy[1].HTTPFilters)
	require.Empty(t, listedWithLegacy[1].HTTPFilters)
	encodedList, err := json.Marshal(listedWithLegacy)
	require.NoError(t, err)
	require.Contains(t, string(encodedList), `"legacyFormat":true`)
	// Raw YAML remains readable via DetailPluginGroup and can be migrated in-place via UpdatePublished.
	legacyDetail, err := store.GetPublishedYAML(ctx, "legacy-empty")
	require.NoError(t, err)
	require.Contains(t, legacyDetail, "externalLookupName")
	_, err = store.UpdatePublished(ctx, testPluginGroupObject("legacy-empty", "migrated", constant.HTTPRateLimitFilter))
	require.NoError(t, err)
	listedAfterMigrate, err := store.ListPublished(ctx)
	require.NoError(t, err)
	require.False(t, listedAfterMigrate[1].LegacyFormat)
	require.Len(t, listedAfterMigrate[1].HTTPFilters, 1)
	require.NoError(t, store.DeletePublished(ctx, "legacy-empty"))

	// Legacy entry can also be migrated via the draft lifecycle (CreateFromPublished -> UpdateDraft -> Publish).
	kv.fakePut(store.runtimeKey("legacy-draft-migrate"), []byte("groupName: legacy-draft-migrate\nplugins:\n  - name: access\n"))
	legacyDraft, err := store.CreateFromPublished(ctx, "legacy-draft-migrate")
	require.NoError(t, err)
	legacyDraft, err = store.UpdateDraft(ctx, legacyDraft.ID, testPluginGroupObject("legacy-draft-migrate", "migrated via draft", constant.HTTPAccessLogFilter), legacyDraft.Revision)
	require.NoError(t, err)
	_, err = store.Publish(ctx, legacyDraft.ID, legacyDraft.Revision)
	require.NoError(t, err)
	require.NoError(t, store.DeletePublished(ctx, "legacy-draft-migrate"))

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
	var immutableIssues schema.ValidationErrors
	require.ErrorAs(t, err, &immutableIssues)
	require.Len(t, immutableIssues, 1)
	require.Equal(t, "metadata.name", immutableIssues[0].Path)
	require.Equal(t, "immutable", immutableIssues[0].Code)

	require.NoError(t, store.DeletePublished(ctx, "observability"))
	require.False(t, kv.fakeHasKey(store.runtimeKey("observability")))
	require.ErrorIs(t, store.DeletePublished(ctx, "observability"), ErrPluginGroupRuntimeNotFound)

	restored, err := store.Rollback(ctx, fresh.ID, published.HistoryRevision, renamed.Revision)
	require.NoError(t, err)
	require.Equal(t, "observability", restored.RuntimeName)
	require.True(t, kv.fakeHasKey(store.runtimeKey("observability")))
}

func TestPluginGroupDirectCRUDCatalogDuplicateAndLegacyStagedPublish(t *testing.T) {
	store, kv := newTestPluginGroupDraftStore(t)
	ctx := context.Background()

	// Seed a mismatched published key whose inner document claims name "claimed-name".
	kv.fakePut(store.runtimeKey("legacy-key"), []byte("name: claimed-name\nhttp_filters:\n  - name: dgp.filter.http.cors\n"))

	// Direct CreatePublished must check the full catalog, not just the destination key.
	_, err := store.CreatePublished(ctx, testPluginGroupObject("claimed-name", "dup create", constant.HTTPRateLimitFilter))
	require.ErrorIs(t, err, ErrPluginGroupNameConflict)

	// Direct UpdatePublished also rejects colliding with another entry's inner name.
	kv.fakePut(store.runtimeKey("claimed-name"), []byte("name: claimed-name\nhttp_filters:\n  - name: dgp.filter.http.cors\n"))
	_, err = store.UpdatePublished(ctx, testPluginGroupObject("claimed-name", "dup update", constant.HTTPRateLimitFilter))
	require.ErrorIs(t, err, ErrPluginGroupNameConflict)

	// Legacy staged release validates schema, checks catalog-wide duplicates, and advances generation.
	require.ErrorContains(t, store.PublishLegacyStaged(ctx), "empty or invalid")

	// Legacy Go-plugin YAML without http_filters is rejected cleanly.
	kv.fakePut(store.legacyStagedPrefix()+"a-bad", []byte("groupName: old\nplugins:\n  - name: ratelimit\n"))
	require.Error(t, store.PublishLegacyStaged(ctx))

	// Valid staged document colliding with another key's inner name fails with ErrPluginGroupNameConflict.
	kv.fakePut(store.legacyStagedPrefix()+"a-bad", []byte("name: claimed-name\nhttp_filters:\n  - name: dgp.filter.http.cors\n"))
	require.ErrorIs(t, store.PublishLegacyStaged(ctx), ErrPluginGroupNameConflict)

	// Remove colliding key and stage a valid PluginGroup; PublishLegacyStaged writes by name and advances generation.
	require.NoError(t, store.DeletePublished(ctx, "legacy-key"))
	require.NoError(t, store.DeletePublished(ctx, "claimed-name"))
	genBefore, _, err := store.readNumber(ctx, store.lifecycleKey())
	require.NoError(t, err)

	kv.fakePut(store.legacyStagedPrefix()+"a-bad", []byte("name: staged-security\ndescription: staged v1\nhttp_filters:\n  - name: dgp.filter.http.cors\n"))
	require.NoError(t, store.PublishLegacyStaged(ctx))
	require.Equal(t, "staged v1", runtimePluginGroupAt(t, kv, store.runtimeKey("staged-security")).Description)

	genAfter, _, err := store.readNumber(ctx, store.lifecycleKey())
	require.NoError(t, err)
	require.Equal(t, genBefore+1, genAfter, "legacy staged publish must advance plugin-group-generation")
}

func TestPluginGroupExtensionValidatorBlocksAllWritePaths(t *testing.T) {
	registry, err := schema.DefaultRegistry()
	require.NoError(t, err)

	const forbiddenFilter = "dgp.filter.http.forbidden.pg"
	var enforceForbidden atomic.Bool
	t.Cleanup(func() { enforceForbidden.Store(false) })

	err = registry.RegisterValidator(schema.KindAdminPluginGroup, func(object schema.AdminObject) []schema.ValidationIssue {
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

	store, kv := newTestPluginGroupDraftStore(t)
	ctx := context.Background()

	// Seed a published plugin group whose history revision 1 contains the forbidden filter.
	draft, err := store.CreateDraft(ctx, testPluginGroupObject("pg-ext", "v1 forbidden", forbiddenFilter))
	require.NoError(t, err)
	first, err := store.Publish(ctx, draft.ID, draft.Revision)
	require.NoError(t, err)

	updated, err := store.UpdateDraft(ctx, draft.ID, testPluginGroupObject("pg-ext", "v2 allowed", constant.HTTPCorsFilter), first.DraftRevision)
	require.NoError(t, err)
	second, err := store.Publish(ctx, updated.ID, updated.Revision)
	require.NoError(t, err)

	runtimeBefore := append([]byte(nil), kv.fakeValue(store.runtimeKey("pg-ext"))...)
	genBefore, _, err := store.readNumber(ctx, store.lifecycleKey())
	require.NoError(t, err)

	enforceForbidden.Store(true)

	// Preview/validate path rejects via the same default registry.
	var issues schema.ValidationErrors
	_, err = schema.CompileAdminPluginGroup(registry, testPluginGroupObject("pg-preview", "blocked", forbiddenFilter))
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)

	// Publish must fail without writing runtime or history.
	blockedDraft, err := store.CreateDraft(ctx, testPluginGroupObject("pg-blocked", "blocked", forbiddenFilter))
	require.NoError(t, err)
	_, err = store.Publish(ctx, blockedDraft.ID, blockedDraft.Revision)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)
	require.False(t, kv.fakeHasKey(store.runtimeKey("pg-blocked")))
	require.False(t, kv.fakeHasPrefix(store.historyPrefix("pg-blocked")))

	// Rollback to historical revision containing the forbidden filter must fail without mutating runtime or history.
	_, err = store.Rollback(ctx, draft.ID, first.HistoryRevision, second.DraftRevision)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)
	require.Equal(t, runtimeBefore, kv.fakeValue(store.runtimeKey("pg-ext")))
	history, err := store.History(ctx, draft.ID)
	require.NoError(t, err)
	require.Len(t, history, 2)

	// Direct CreatePublished must fail without writing.
	_, err = store.CreatePublished(ctx, testPluginGroupObject("pg-direct-create", "blocked", forbiddenFilter))
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)
	require.False(t, kv.fakeHasKey(store.runtimeKey("pg-direct-create")))

	// Direct UpdatePublished must fail without overwriting runtime.
	_, err = store.UpdatePublished(ctx, testPluginGroupObject("pg-ext", "blocked update", forbiddenFilter))
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)
	require.Equal(t, runtimeBefore, kv.fakeValue(store.runtimeKey("pg-ext")))

	// Legacy staged publish must fail without writing runtime.
	kv.fakePut(store.legacyStagedPrefix()+"a-blocked", []byte("name: pg-staged-blocked\nhttp_filters:\n  - name: "+forbiddenFilter+"\n"))
	err = store.PublishLegacyStaged(ctx)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "forbidden_filter", issues[0].Code)
	require.False(t, kv.fakeHasKey(store.runtimeKey("pg-staged-blocked")))

	genAfter, _, err := store.readNumber(ctx, store.lifecycleKey())
	require.NoError(t, err)
	require.Equal(t, genBefore, genAfter)
}
