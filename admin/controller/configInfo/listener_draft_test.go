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
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

type fakeListenerDraftService struct {
	draft          logic.ListenerDraft
	seenObject     schema.AdminObject
	seenSource     string
	seenRevision   int64
	seenDraftID    string
	updateErr      error
	constraintErr  error
	publishErr     error
	seenHistoryRev int64
}

func (f *fakeListenerDraftService) CreateDraft(_ context.Context, object schema.AdminObject) (logic.ListenerDraft, error) {
	f.seenObject = object
	f.draft.Object = object
	return f.draft, nil
}
func (f *fakeListenerDraftService) CreateFromPublished(_ context.Context, source string) (logic.ListenerDraft, error) {
	f.seenSource = source
	return f.draft, nil
}
func (f *fakeListenerDraftService) UpdateDraft(_ context.Context, _ string, object schema.AdminObject, revision int64) (logic.ListenerDraft, error) {
	f.seenObject, f.seenRevision = object, revision
	return f.draft, f.updateErr
}
func (f *fakeListenerDraftService) GetDraft(context.Context, string) (logic.ListenerDraft, error) {
	return f.draft, nil
}
func (f *fakeListenerDraftService) ListDrafts(context.Context) ([]logic.ListenerDraft, error) {
	return []logic.ListenerDraft{f.draft}, nil
}
func (f *fakeListenerDraftService) Status(context.Context, string) (logic.ListenerDraftStatus, error) {
	return logic.ListenerDraftStatus{ID: f.draft.ID, DraftExists: true}, nil
}
func (f *fakeListenerDraftService) Diff(context.Context, string) (logic.ListenerDraftDiff, error) {
	return logic.ListenerDraftDiff{ID: f.draft.ID, Draft: f.draft}, nil
}
func (f *fakeListenerDraftService) ValidateRuntimeConstraints(_ context.Context, draftID string, _ schema.CompiledListener) error {
	f.seenDraftID = draftID
	return f.constraintErr
}
func (f *fakeListenerDraftService) Publish(_ context.Context, id string, revision int64) (logic.ListenerPublishResult, error) {
	f.seenRevision = revision
	if f.publishErr != nil {
		return logic.ListenerPublishResult{}, f.publishErr
	}
	return logic.ListenerPublishResult{ID: id, RuntimeName: "http-gateway", DraftRevision: revision + 1, PublishedRevision: revision + 1, HistoryRevision: 1}, nil
}
func (f *fakeListenerDraftService) History(context.Context, string) ([]logic.ListenerHistoryEntry, error) {
	return []logic.ListenerHistoryEntry{}, nil
}
func (f *fakeListenerDraftService) Rollback(_ context.Context, id string, historyRev, revision int64) (logic.ListenerPublishResult, error) {
	f.seenHistoryRev = historyRev
	f.seenRevision = revision
	return logic.ListenerPublishResult{ID: id, RuntimeName: "http-gateway", DraftRevision: revision + 1, PublishedRevision: revision + 1, HistoryRevision: historyRev + 1}, nil
}
func (f *fakeListenerDraftService) DeleteDraft(_ context.Context, _ string, revision int64) error {
	f.seenRevision = revision
	return nil
}

type listenerTestResponse struct {
	Code string          `json:"code"`
	Data json.RawMessage `json:"data"`
}

func invokeListenerHandler(t *testing.T, method, target string, body []byte, headers map[string]string, handler gin.HandlerFunc) listenerTestResponse {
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
	var result listenerTestResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	return result
}

func TestListenerSchemaAndDraftEndpoints(t *testing.T) {
	previous := newListenerDraftService
	fake := &fakeListenerDraftService{draft: logic.ListenerDraft{ID: "0123456789abcdef0123456789abcdef", Revision: 7}}
	newListenerDraftService = func() (listenerDraftService, error) { return fake, nil }
	t.Cleanup(func() { newListenerDraftService = previous })

	schemaResp := invokeListenerHandler(t, http.MethodGet, "/config/api/listener/schema", nil, nil, GetListenerSchema)
	require.Equal(t, adminconfig.OK, schemaResp.Code)
	var definitions []schema.ObjectSchema
	require.NoError(t, json.Unmarshal(schemaResp.Data, &definitions))
	require.Len(t, definitions, 1)
	require.Equal(t, schema.KindAdminListener, definitions[0].Kind)

	// Create from JSON wrapped object
	validPayload := []byte(`{"object":{"kind":"AdminListener","metadata":{"name":"http-gateway"},"spec":{"address":{"address":"0.0.0.0","port":8888}}}}`)
	created := invokeListenerHandler(t, http.MethodPost, "/config/api/listener/draft", validPayload, nil, CreateListenerDraft)
	require.Equal(t, adminconfig.OK, created.Code)
	require.Equal(t, "http-gateway", fake.seenObject.Metadata.Name)

	// Create from published rejects body, succeeds without body
	badFromPub := invokeListenerHandler(t, http.MethodPost, "/config/api/listener/draft?sourceName=http-gateway", validPayload, nil, CreateListenerDraft)
	require.Equal(t, adminconfig.ERR, badFromPub.Code)
	fromPub := invokeListenerHandler(t, http.MethodPost, "/config/api/listener/draft?sourceName=http-gateway", nil, nil, CreateListenerDraft)
	require.Equal(t, adminconfig.OK, fromPub.Code)
	require.Equal(t, "http-gateway", fake.seenSource)

	// Form YAML creation
	form := url.Values{"content": {"kind: AdminListener\nmetadata:\n  name: yaml-listener\nspec:\n  address:\n    address: 127.0.0.1\n    port: 8890\n"}}
	formResp := invokeListenerHandler(t, http.MethodPost, "/config/api/listener/draft", []byte(form.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, CreateListenerDraft)
	require.Equal(t, adminconfig.OK, formResp.Code)
	require.Equal(t, "yaml-listener", fake.seenObject.Metadata.Name)

	// Update honors If-Match and maps conflict to RETRY
	updated := invokeListenerHandler(t, http.MethodPut, "/config/api/listener/draft?id="+fake.draft.ID, validPayload, map[string]string{"If-Match": `"7"`}, UpdateListenerDraft)
	require.Equal(t, adminconfig.OK, updated.Code)
	require.Equal(t, int64(7), fake.seenRevision)

	fake.updateErr = logic.ErrListenerDraftConflict
	conflict := invokeListenerHandler(t, http.MethodPut, "/config/api/listener/draft?id="+fake.draft.ID+"&expectedRevision=7", validPayload, nil, UpdateListenerDraft)
	require.Equal(t, adminconfig.RETRY, conflict.Code)
	fake.updateErr = nil

	// Disagreeing expectedRevision values fail
	bodyWithRev := []byte(`{"expectedRevision":9,"object":{"kind":"AdminListener","metadata":{"name":"http-gateway"},"spec":{"address":{"address":"0.0.0.0","port":8888}}}}`)
	disagree := invokeListenerHandler(t, http.MethodPut, "/config/api/listener/draft?id="+fake.draft.ID+"&expectedRevision=7", bodyWithRev, nil, UpdateListenerDraft)
	require.Equal(t, adminconfig.ERR, disagree.Code)

	require.Equal(t, adminconfig.OK, invokeListenerHandler(t, http.MethodGet, "/config/api/listener/draft/list", nil, nil, ListListenerDrafts).Code)
	require.Equal(t, adminconfig.OK, invokeListenerHandler(t, http.MethodGet, "/config/api/listener/draft/detail?id="+fake.draft.ID, nil, nil, GetListenerDraft).Code)
	require.Equal(t, adminconfig.OK, invokeListenerHandler(t, http.MethodGet, "/config/api/listener/status?id="+fake.draft.ID, nil, nil, GetListenerDraftStatus).Code)
	require.Equal(t, adminconfig.OK, invokeListenerHandler(t, http.MethodGet, "/config/api/listener/diff?id="+fake.draft.ID, nil, nil, GetListenerDraftDiff).Code)
	require.Equal(t, adminconfig.OK, invokeListenerHandler(t, http.MethodGet, "/config/api/listener/history?id="+fake.draft.ID, nil, nil, GetListenerHistory).Code)
}

func TestListenerValidatePreviewPublishRollbackAndDeleteEndpoints(t *testing.T) {
	previous := newListenerDraftService
	fake := &fakeListenerDraftService{draft: logic.ListenerDraft{ID: "0123456789abcdef0123456789abcdef", Revision: 11}}
	newListenerDraftService = func() (listenerDraftService, error) { return fake, nil }
	t.Cleanup(func() { newListenerDraftService = previous })

	validRaw := []byte(`{"metadata":{"name":"http-gateway"},"spec":{"address":{"address":"0.0.0.0","port":8888},"routes":[{"match":{"prefix":"/"},"route":{"cluster":"backend"}}]}}`)
	validateResp := invokeListenerHandler(t, http.MethodPost, "/config/api/listener/validate?id="+fake.draft.ID, validRaw, nil, ValidateListenerDraft)
	require.Equal(t, adminconfig.OK, validateResp.Code)
	require.Equal(t, fake.draft.ID, fake.seenDraftID)

	previewResp := invokeListenerHandler(t, http.MethodPost, "/config/api/listener/preview?id="+fake.draft.ID, validRaw, nil, PreviewListenerDraft)
	require.Equal(t, adminconfig.OK, previewResp.Code)
	var preview listenerPreviewResponse
	require.NoError(t, json.Unmarshal(previewResp.Data, &preview))
	require.True(t, strings.Contains(preview.YAML, "socket-address:"))
	require.True(t, strings.Contains(preview.YAML, "cluster: backend"))

	// Runtime constraint validation errors surface structured issues.
	fake.constraintErr = schema.ValidationErrors{{Path: "spec.routes[0].route.cluster", Code: "not_found", Message: "referenced runtime cluster \"backend\" is not published"}}
	errResp := invokeListenerHandler(t, http.MethodPost, "/config/api/listener/validate", validRaw, nil, ValidateListenerDraft)
	require.Equal(t, adminconfig.ERR, errResp.Code)
	var structured listenerErrorResponse
	require.NoError(t, json.Unmarshal(errResp.Data, &structured))
	require.Len(t, structured.Issues, 1)
	require.Equal(t, "spec.routes[0].route.cluster", structured.Issues[0].Path)
	fake.constraintErr = nil

	// Publish, conflict RETRY, rollback, and delete draft.
	pubResp := invokeListenerHandler(t, http.MethodPut, "/config/api/listener/publish?id="+fake.draft.ID+"&expectedRevision=11", nil, nil, PublishListenerDraft)
	require.Equal(t, adminconfig.OK, pubResp.Code)
	require.Equal(t, int64(11), fake.seenRevision)

	fake.publishErr = logic.ErrListenerPublishConflict
	pubConflict := invokeListenerHandler(t, http.MethodPut, "/config/api/listener/publish?id="+fake.draft.ID+"&expectedRevision=11", nil, nil, PublishListenerDraft)
	require.Equal(t, adminconfig.RETRY, pubConflict.Code)
	fake.publishErr = nil

	rbResp := invokeListenerHandler(t, http.MethodPut, "/config/api/listener/rollback?id="+fake.draft.ID+"&revision=3&expectedRevision=12", nil, nil, RollbackListenerDraft)
	require.Equal(t, adminconfig.OK, rbResp.Code)
	require.Equal(t, int64(3), fake.seenHistoryRev)
	require.Equal(t, int64(12), fake.seenRevision)

	delResp := invokeListenerHandler(t, http.MethodDelete, "/config/api/listener/draft?id="+fake.draft.ID+"&expectedRevision=13", nil, nil, DeleteListenerDraft)
	require.Equal(t, adminconfig.OK, delResp.Code)
	require.Equal(t, int64(13), fake.seenRevision)
}

func TestListenerRevisionParsingPreservesInvalidFormatErrors(t *testing.T) {
	previous := newListenerDraftService
	fake := &fakeListenerDraftService{draft: logic.ListenerDraft{ID: "0123456789abcdef0123456789abcdef", Revision: 11}}
	newListenerDraftService = func() (listenerDraftService, error) { return fake, nil }
	t.Cleanup(func() { newListenerDraftService = previous })

	cases := []struct {
		name    string
		method  string
		target  string
		headers map[string]string
		handler gin.HandlerFunc
		wantMsg string
	}{
		{
			name:    "publish invalid expectedRevision",
			method:  http.MethodPut,
			target:  "/config/api/listener/publish?id=" + fake.draft.ID + "&expectedRevision=abc",
			handler: PublishListenerDraft,
			wantMsg: `expectedRevision "abc" is invalid`,
		},
		{
			name:    "publish missing expectedRevision",
			method:  http.MethodPut,
			target:  "/config/api/listener/publish?id=" + fake.draft.ID,
			handler: PublishListenerDraft,
			wantMsg: "positive expectedRevision is required",
		},
		{
			name:    "rollback invalid history revision",
			method:  http.MethodPut,
			target:  "/config/api/listener/rollback?id=" + fake.draft.ID + "&revision=abc&expectedRevision=11",
			handler: RollbackListenerDraft,
			wantMsg: `history revision "abc" is invalid`,
		},
		{
			name:    "rollback non-positive history revision",
			method:  http.MethodPut,
			target:  "/config/api/listener/rollback?id=" + fake.draft.ID + "&revision=0&expectedRevision=11",
			handler: RollbackListenerDraft,
			wantMsg: "positive history revision is required",
		},
		{
			name:    "rollback invalid expectedRevision header",
			method:  http.MethodPut,
			target:  "/config/api/listener/rollback?id=" + fake.draft.ID + "&revision=3",
			headers: map[string]string{"If-Match": `"bad"`},
			handler: RollbackListenerDraft,
			wantMsg: `expectedRevision "bad" is invalid`,
		},
		{
			name:    "delete invalid expectedRevision",
			method:  http.MethodDelete,
			target:  "/config/api/listener/draft?id=" + fake.draft.ID + "&expectedRevision=xyz",
			handler: DeleteListenerDraft,
			wantMsg: `expectedRevision "xyz" is invalid`,
		},
		{
			name:    "delete non-positive expectedRevision",
			method:  http.MethodDelete,
			target:  "/config/api/listener/draft?id=" + fake.draft.ID + "&expectedRevision=0",
			handler: DeleteListenerDraft,
			wantMsg: "positive expectedRevision is required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := invokeListenerHandler(t, tc.method, tc.target, nil, tc.headers, tc.handler)
			require.Equal(t, adminconfig.ERR, resp.Code)
			var msg string
			require.NoError(t, json.Unmarshal(resp.Data, &msg))
			require.Equal(t, tc.wantMsg, msg)
		})
	}
}
