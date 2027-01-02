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

func newTestPluginGroupDraftStore(t *testing.T) (*PluginGroupDraftStore, *fakeRouteBindingKV) {
	t.Helper()
	kv := newFakeRouteBindingKV()
	store, err := NewPluginGroupDraftStore(kv, "/pixiu/config/api")
	require.NoError(t, err)
	return store, kv
}

func testPluginGroupObject(name, description string, filterNames ...string) schema.AdminObject {
	filters := make([]any, 0, len(filterNames))
	for _, filterName := range filterNames {
		filters = append(filters, map[string]any{"name": filterName})
	}
	spec := map[string]any{"httpFilters": filters}
	if description != "" {
		spec["description"] = description
	}
	return schema.AdminObject{
		Kind:     schema.KindAdminPluginGroup,
		Metadata: schema.ObjectMetadata{Name: name},
		Spec:     spec,
	}
}

func TestPluginGroupDraftSavesInvalidObjectAndRejectsCompile(t *testing.T) {
	store, kv := newTestPluginGroupDraftStore(t)
	object := schema.AdminObject{
		Kind: schema.KindAdminPluginGroup,
		Spec: map[string]any{"httpFilters": []any{}},
	}
	created, err := store.CreateDraft(context.Background(), object)
	require.NoError(t, err)
	require.Len(t, created.ID, 32)
	require.Positive(t, created.Revision)
	require.True(t, kv.fakeHasKey(store.draftKey(created.ID)))
	require.False(t, kv.fakeHasPrefix(store.runtimePrefix()))

	read, err := store.GetDraft(context.Background(), created.ID)
	require.NoError(t, err)
	require.Equal(t, object, read.Object)

	listed, err := store.ListDrafts(context.Background())
	require.NoError(t, err)
	require.Equal(t, []PluginGroupDraft{read}, listed)

	registry, err := schema.NewBuiltinRegistry()
	require.NoError(t, err)
	_, err = schema.CompileAdminPluginGroup(registry, read.Object)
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

func TestPluginGroupDraftFromPublishedStatusDiffAndRevision(t *testing.T) {
	store, kv := newTestPluginGroupDraftStore(t)
	published := schema.PluginGroup{
		Name:        "security-core",
		Description: "v1 security filters",
		HTTPFilters: []schema.PluginGroupFilter{{Name: constant.HTTPCorsFilter}},
	}
	raw, err := yaml.Marshal(published)
	require.NoError(t, err)
	kv.fakePut(store.runtimeKey("security-core"), raw)

	draft, err := store.CreateFromPublished(context.Background(), "security-core")
	require.NoError(t, err)
	require.Equal(t, "security-core", draft.SourceName)

	status, err := store.Status(context.Background(), draft.ID)
	require.NoError(t, err)
	require.True(t, status.PublishedExists)
	require.False(t, status.Dirty)
	require.Positive(t, status.PublishedRevision)

	diff, err := store.Diff(context.Background(), draft.ID)
	require.NoError(t, err)
	require.NotNil(t, diff.Published)
	require.Empty(t, diff.Changes)

	modified := testPluginGroupObject("security-core", "v2 security filters", constant.HTTPCorsFilter)
	updated, err := store.UpdateDraft(context.Background(), draft.ID, modified, draft.Revision)
	require.NoError(t, err)
	require.Greater(t, updated.Revision, draft.Revision)
	require.Equal(t, "security-core", updated.SourceName)

	status, err = store.Status(context.Background(), draft.ID)
	require.NoError(t, err)
	require.True(t, status.Dirty)

	diff, err = store.Diff(context.Background(), draft.ID)
	require.NoError(t, err)
	require.Equal(t, []PluginGroupDiffChange{{
		Path:   "spec.description",
		Before: "v1 security filters",
		After:  "v2 security filters",
	}}, diff.Changes)
	require.Equal(t, raw, kv.fakeValue(store.runtimeKey("security-core")), "draft writes must not alter published keys")

	_, err = store.UpdateDraft(context.Background(), draft.ID, modified, draft.Revision)
	require.ErrorIs(t, err, ErrPluginGroupDraftConflict)
	_, err = store.UpdateDraft(context.Background(), draft.ID, modified, 0)
	require.ErrorContains(t, err, "expectedRevision")
	_, err = store.CreateFromPublished(context.Background(), "missing")
	require.ErrorIs(t, err, ErrPluginGroupRuntimeNotFound)
	_, err = store.CreateFromPublished(context.Background(), "bad/name")
	require.ErrorContains(t, err, "sourceName")
	_, err = store.CreateDraft(context.Background(), schema.AdminObject{Kind: schema.KindAdminCluster})
	require.ErrorContains(t, err, schema.KindAdminPluginGroup)
}

func TestPluginGroupValidateRuntimeConstraints(t *testing.T) {
	store, _ := newTestPluginGroupDraftStore(t)
	ctx := context.Background()
	_, err := store.CreatePublished(ctx, testPluginGroupObject("security-core", "core", constant.HTTPCorsFilter))
	require.NoError(t, err)

	registry, err := schema.NewBuiltinRegistry()
	require.NoError(t, err)

	// New draft colliding with an existing published name fails with duplicate.
	dupCompiled, err := schema.CompileAdminPluginGroup(registry, testPluginGroupObject("security-core", "dup", constant.HTTPRateLimitFilter))
	require.NoError(t, err)
	err = store.ValidateRuntimeConstraints(ctx, "", dupCompiled)
	var issues schema.ValidationErrors
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "metadata.name", issues[0].Path)
	require.Equal(t, "duplicate", issues[0].Code)

	// Linked draft keeps its own name cleanly, but renaming fails as immutable.
	linked, err := store.CreateFromPublished(ctx, "security-core")
	require.NoError(t, err)
	require.NoError(t, store.ValidateRuntimeConstraints(ctx, linked.ID, dupCompiled))

	renamedCompiled, err := schema.CompileAdminPluginGroup(registry, testPluginGroupObject("security-v2", "renamed", constant.HTTPRateLimitFilter))
	require.NoError(t, err)
	err = store.ValidateRuntimeConstraints(ctx, linked.ID, renamedCompiled)
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "metadata.name", issues[0].Path)
	require.Equal(t, "immutable", issues[0].Code)
}

func TestPluginGroupDiffEscapesDottedAndBracketedFilterConfigKeys(t *testing.T) {
	ctx := context.Background()

	t.Run("dotted key vs nested object", func(t *testing.T) {
		store, kv := newTestPluginGroupDraftStore(t)
		published := schema.PluginGroup{
			Name: "dotted-keys",
			HTTPFilters: []schema.PluginGroupFilter{{
				Name:   "dgp.filter.http.custom",
				Config: map[string]any{"a.b": 1},
			}},
		}
		raw, err := yaml.Marshal(published)
		require.NoError(t, err)
		kv.fakePut(store.runtimeKey("dotted-keys"), raw)

		draft, err := store.CreateFromPublished(ctx, "dotted-keys")
		require.NoError(t, err)

		updatedObj := draft.Object.Clone()
		filters := updatedObj.Spec["httpFilters"].([]any)
		filters[0].(map[string]any)["config"] = map[string]any{"a": map[string]any{"b": 1}}
		_, err = store.UpdateDraft(ctx, draft.ID, updatedObj, draft.Revision)
		require.NoError(t, err)

		status, err := store.Status(ctx, draft.ID)
		require.NoError(t, err)
		require.True(t, status.Dirty)

		diff, err := store.Diff(ctx, draft.ID)
		require.NoError(t, err)
		require.Equal(t, []PluginGroupDiffChange{
			{Path: "spec.httpFilters[0].config.a.b", Before: nil, After: float64(1)},
			{Path: `spec.httpFilters[0].config["a.b"]`, Before: float64(1), After: nil},
		}, diff.Changes)
	})

	t.Run("bracketed key vs slice", func(t *testing.T) {
		store, kv := newTestPluginGroupDraftStore(t)
		published := schema.PluginGroup{
			Name: "bracketed-keys",
			HTTPFilters: []schema.PluginGroupFilter{{
				Name:   "dgp.filter.http.custom",
				Config: map[string]any{"items[0]": "v1"},
			}},
		}
		raw, err := yaml.Marshal(published)
		require.NoError(t, err)
		kv.fakePut(store.runtimeKey("bracketed-keys"), raw)

		draft, err := store.CreateFromPublished(ctx, "bracketed-keys")
		require.NoError(t, err)

		updatedObj := draft.Object.Clone()
		filters := updatedObj.Spec["httpFilters"].([]any)
		filters[0].(map[string]any)["config"] = map[string]any{"items": []any{"v1"}}
		_, err = store.UpdateDraft(ctx, draft.ID, updatedObj, draft.Revision)
		require.NoError(t, err)

		status, err := store.Status(ctx, draft.ID)
		require.NoError(t, err)
		require.True(t, status.Dirty)

		diff, err := store.Diff(ctx, draft.ID)
		require.NoError(t, err)
		require.Equal(t, []PluginGroupDiffChange{
			{Path: "spec.httpFilters[0].config.items[0]", Before: nil, After: "v1"},
			{Path: `spec.httpFilters[0].config["items[0]"]`, Before: "v1", After: nil},
		}, diff.Changes)
	})
}
