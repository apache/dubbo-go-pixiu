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

package configInfo

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

import (
	"github.com/gin-gonic/gin"

	"github.com/stretchr/testify/require"
)

import (
	adminconfig "github.com/apache/dubbo-go-pixiu/admin/config"
	"github.com/apache/dubbo-go-pixiu/admin/logic"
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

type fakePluginGroupDraftService struct {
	draft          logic.PluginGroupDraft
	seenObject     schema.AdminObject
	seenSource     string
	seenName       string
	seenDirectOp   string
	seenRevision   int64
	seenDraftID    string
	seenHistoryRev int64
	updateErr      error
	constraintErr  error
	publishErr     error
	published      []schema.PluginGroup
}

func (f *fakePluginGroupDraftService) CreateDraft(_ context.Context, object schema.AdminObject) (logic.PluginGroupDraft, error) {
	f.seenObject = object
	f.draft.Object = object
	return f.draft, nil
}
func (f *fakePluginGroupDraftService) CreateFromPublished(_ context.Context, source string) (logic.PluginGroupDraft, error) {
	f.seenSource = source
	return f.draft, nil
}
func (f *fakePluginGroupDraftService) UpdateDraft(_ context.Context, _ string, object schema.AdminObject, revision int64) (logic.PluginGroupDraft, error) {
	f.seenObject, f.seenRevision = object, revision
	return f.draft, f.updateErr
}
func (f *fakePluginGroupDraftService) GetDraft(context.Context, string) (logic.PluginGroupDraft, error) {
	return f.draft, nil
}
func (f *fakePluginGroupDraftService) ListDrafts(context.Context) ([]logic.PluginGroupDraft, error) {
	return []logic.PluginGroupDraft{f.draft}, nil
}
func (f *fakePluginGroupDraftService) Status(context.Context, string) (logic.PluginGroupDraftStatus, error) {
	return logic.PluginGroupDraftStatus{ID: f.draft.ID, DraftExists: true}, nil
}
func (f *fakePluginGroupDraftService) Diff(context.Context, string) (logic.PluginGroupDraftDiff, error) {
	return logic.PluginGroupDraftDiff{ID: f.draft.ID, Draft: f.draft}, nil
}
func (f *fakePluginGroupDraftService) ValidateRuntimeConstraints(_ context.Context, draftID string, _ schema.CompiledPluginGroup) error {
	f.seenDraftID = draftID
	return f.constraintErr
}
func (f *fakePluginGroupDraftService) Publish(_ context.Context, id string, revision int64) (logic.PluginGroupPublishResult, error) {
	f.seenRevision = revision
	if f.publishErr != nil {
		return logic.PluginGroupPublishResult{}, f.publishErr
	}
	return logic.PluginGroupPublishResult{ID: id, RuntimeName: "security-core", DraftRevision: revision + 1, PublishedRevision: revision + 1, HistoryRevision: 1}, nil
}
func (f *fakePluginGroupDraftService) History(context.Context, string) ([]logic.PluginGroupHistoryEntry, error) {
	return []logic.PluginGroupHistoryEntry{}, nil
}
func (f *fakePluginGroupDraftService) Rollback(_ context.Context, id string, historyRev, revision int64) (logic.PluginGroupPublishResult, error) {
	f.seenHistoryRev = historyRev
	f.seenRevision = revision
	return logic.PluginGroupPublishResult{ID: id, RuntimeName: "security-core", DraftRevision: revision + 1, PublishedRevision: revision + 1, HistoryRevision: historyRev + 1}, nil
}
func (f *fakePluginGroupDraftService) DeleteDraft(_ context.Context, _ string, revision int64) error {
	f.seenRevision = revision
	return nil
}
func (f *fakePluginGroupDraftService) ListPublished(context.Context) ([]schema.PluginGroup, error) {
	return f.published, nil
}
func (f *fakePluginGroupDraftService) GetPublishedYAML(_ context.Context, name string) (string, error) {
	f.seenName = name
	return "name: security-core\nhttp_filters:\n  - name: dgp.filter.http.cors\n", nil
}
func (f *fakePluginGroupDraftService) CreatePublished(_ context.Context, object schema.AdminObject) (schema.PluginGroup, error) {
	f.seenDirectOp = "create"
	f.seenObject = object
	return schema.PluginGroup{Name: object.Metadata.Name}, nil
}
func (f *fakePluginGroupDraftService) UpdatePublished(_ context.Context, object schema.AdminObject) (schema.PluginGroup, error) {
	f.seenDirectOp = "update"
	f.seenObject = object
	return schema.PluginGroup{Name: object.Metadata.Name}, nil
}
func (f *fakePluginGroupDraftService) DeletePublished(_ context.Context, name string) error {
	f.seenName = name
	return nil
}

type pluginGroupTestResponse struct {
	Code string          `json:"code"`
	Data json.RawMessage `json:"data"`
}

func invokePluginGroupHandler(t *testing.T, method, target string, body []byte, headers map[string]string, handler gin.HandlerFunc) pluginGroupTestResponse {
	t.Helper()
	gin.SetMode(gin.TestMode)
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if body != nil && headers["Content-Type"] == "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	response := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = request
	handler(ctx)
	require.Equal(t, http.StatusOK, response.Code)
	var result pluginGroupTestResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	return result
}

func TestPluginGroupSchemaDirectCRUDAndDraftEndpoints(t *testing.T) {
	previous := newPluginGroupDraftService
	fake := &fakePluginGroupDraftService{
		draft: logic.PluginGroupDraft{ID: "0123456789abcdef0123456789abcdef", Revision: 5},
		published: []schema.PluginGroup{{
			Name:        "security-core",
			HTTPFilters: []schema.PluginGroupFilter{{Name: constant.HTTPCorsFilter}},
		}},
	}
	newPluginGroupDraftService = func() (pluginGroupDraftService, error) { return fake, nil }
	t.Cleanup(func() { newPluginGroupDraftService = previous })

	schemaResp := invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/schema", nil, nil, GetPluginGroupSchema)
	require.Equal(t, adminconfig.OK, schemaResp.Code)
	var definitions []schema.ObjectSchema
	require.NoError(t, json.Unmarshal(schemaResp.Data, &definitions))
	require.Len(t, definitions, 1)
	require.Equal(t, schema.KindAdminPluginGroup, definitions[0].Kind)

	// Direct published CRUD endpoints
	listResp := invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/list", nil, nil, GetPluginGroupList)
	require.Equal(t, adminconfig.OK, listResp.Code)
	var groups []schema.PluginGroup
	require.NoError(t, json.Unmarshal(listResp.Data, &groups))
	require.Len(t, groups, 1)
	require.Equal(t, "security-core", groups[0].Name)

	detailResp := invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/detail?name=security-core", nil, nil, DetailPluginGroup)
	require.Equal(t, adminconfig.OK, detailResp.Code)
	require.Equal(t, "security-core", fake.seenName)

	// Direct create/update accepts persisted YAML form content and persisted/Admin JSON
	form := url.Values{"content": {"name: edge-filters\nhttp_filters:\n  - name: dgp.filter.http.cors\n"}}
	createDirect := invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group", []byte(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, CreatePluginGroup)
	require.Equal(t, adminconfig.OK, createDirect.Code)
	require.Equal(t, "create", fake.seenDirectOp)
	require.Equal(t, "edge-filters", fake.seenObject.Metadata.Name)

	persistedJSON := []byte(`{"name":"edge-filters-json","http_filters":[{"name":"dgp.filter.http.cors"}]}`)
	createJSON := invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group", persistedJSON, nil, CreatePluginGroup)
	require.Equal(t, adminconfig.OK, createJSON.Code)
	require.Equal(t, "create", fake.seenDirectOp)
	require.Equal(t, "edge-filters-json", fake.seenObject.Metadata.Name)

	updateDirect := invokePluginGroupHandler(t, http.MethodPut, "/config/api/plugin_group", []byte(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, UpdatePluginGroup)
	require.Equal(t, adminconfig.OK, updateDirect.Code)
	require.Equal(t, "update", fake.seenDirectOp)

	delDirect := invokePluginGroupHandler(t, http.MethodDelete, "/config/api/plugin_group?name=edge-filters", nil, nil, DeletePluginGroup)
	require.Equal(t, adminconfig.OK, delDirect.Code)
	require.Equal(t, "edge-filters", fake.seenName)

	// Draft creation (JSON & ?sourceName=) and optimistic revision update
	payload := []byte(`{"object":{"kind":"AdminPluginGroup","metadata":{"name":"security-core"},"spec":{"httpFilters":[{"name":"dgp.filter.http.cors"}]}}}`)
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group/draft", payload, nil, CreatePluginGroupDraft).Code)
	require.Equal(t, adminconfig.ERR, invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group/draft?sourceName=security-core", payload, nil, CreatePluginGroupDraft).Code)
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group/draft?sourceName=security-core", nil, nil, CreatePluginGroupDraft).Code)
	require.Equal(t, "security-core", fake.seenSource)

	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodPut, "/config/api/plugin_group/draft?id="+fake.draft.ID, payload, map[string]string{"If-Match": `"5"`}, UpdatePluginGroupDraft).Code)
	require.Equal(t, int64(5), fake.seenRevision)

	fake.updateErr = logic.ErrPluginGroupDraftConflict
	require.Equal(t, adminconfig.RETRY, invokePluginGroupHandler(t, http.MethodPut, "/config/api/plugin_group/draft?id="+fake.draft.ID+"&expectedRevision=5", payload, nil, UpdatePluginGroupDraft).Code)
	fake.updateErr = nil

	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/draft/list", nil, nil, ListPluginGroupDrafts).Code)
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/draft/detail?id="+fake.draft.ID, nil, nil, GetPluginGroupDraft).Code)
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/status?id="+fake.draft.ID, nil, nil, GetPluginGroupDraftStatus).Code)
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/diff?id="+fake.draft.ID, nil, nil, GetPluginGroupDraftDiff).Code)
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodGet, "/config/api/plugin_group/history?id="+fake.draft.ID, nil, nil, GetPluginGroupHistory).Code)
}

func TestPluginGroupValidatePreviewPublishRollbackAndDeleteEndpoints(t *testing.T) {
	previous := newPluginGroupDraftService
	fake := &fakePluginGroupDraftService{draft: logic.PluginGroupDraft{ID: "0123456789abcdef0123456789abcdef", Revision: 9}}
	newPluginGroupDraftService = func() (pluginGroupDraftService, error) { return fake, nil }
	t.Cleanup(func() { newPluginGroupDraftService = previous })

	raw := []byte(`{"metadata":{"name":"security-core"},"spec":{"httpFilters":[{"name":"dgp.filter.http.cors","config":{"allow_origin":["*"]}}]}}`)
	validateResp := invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group/validate?id="+fake.draft.ID, raw, nil, ValidatePluginGroupDraft)
	require.Equal(t, adminconfig.OK, validateResp.Code)
	require.Equal(t, fake.draft.ID, fake.seenDraftID)

	previewResp := invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group/preview?id="+fake.draft.ID, raw, nil, PreviewPluginGroupDraft)
	require.Equal(t, adminconfig.OK, previewResp.Code)
	var preview pluginGroupPreviewResponse
	require.NoError(t, json.Unmarshal(previewResp.Data, &preview))
	require.True(t, strings.Contains(preview.YAML, "http_filters:"))
	require.True(t, strings.Contains(preview.YAML, constant.HTTPCorsFilter))

	fake.constraintErr = schema.ValidationErrors{{Path: "metadata.name", Code: "duplicate", Message: "published plugin group name already exists"}}
	errResp := invokePluginGroupHandler(t, http.MethodPost, "/config/api/plugin_group/validate", raw, nil, ValidatePluginGroupDraft)
	require.Equal(t, adminconfig.ERR, errResp.Code)
	var structured pluginGroupErrorResponse
	require.NoError(t, json.Unmarshal(errResp.Data, &structured))
	require.Len(t, structured.Issues, 1)
	require.Equal(t, "metadata.name", structured.Issues[0].Path)
	fake.constraintErr = nil

	// PublishPluginGroup dispatches draft publish when id/expectedRevision is passed,
	// and falls back to legacy BatchReleasePluginGroup when called without them.
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodPut, "/config/api/plugin_group/publish?id="+fake.draft.ID+"&expectedRevision=9", nil, nil, PublishPluginGroup).Code)
	require.Equal(t, int64(9), fake.seenRevision)

	fake.seenRevision = 0
	legacyPublish := invokePluginGroupHandler(t, http.MethodPut, "/config/api/plugin_group/publish", nil, nil, PublishPluginGroup)
	require.Equal(t, adminconfig.ERR, legacyPublish.Code)
	require.Zero(t, fake.seenRevision, "parameterless publish must dispatch to legacy BatchReleasePluginGroup, not draft publish")

	fake.publishErr = logic.ErrPluginGroupPublishConflict
	require.Equal(t, adminconfig.RETRY, invokePluginGroupHandler(t, http.MethodPut, "/config/api/plugin_group/publish?id="+fake.draft.ID+"&expectedRevision=9", nil, nil, PublishPluginGroup).Code)
	fake.publishErr = nil

	// Rollback & delete draft
	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodPut, "/config/api/plugin_group/rollback?id="+fake.draft.ID+"&revision=2&expectedRevision=10", nil, nil, RollbackPluginGroupDraft).Code)
	require.Equal(t, int64(2), fake.seenHistoryRev)
	require.Equal(t, int64(10), fake.seenRevision)

	require.Equal(t, adminconfig.OK, invokePluginGroupHandler(t, http.MethodDelete, "/config/api/plugin_group/draft?id="+fake.draft.ID+"&expectedRevision=11", nil, nil, DeletePluginGroupDraft).Code)
	require.Equal(t, int64(11), fake.seenRevision)
}
