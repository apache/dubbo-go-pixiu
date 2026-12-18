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
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

import (
	"github.com/gin-gonic/gin"

	"gopkg.in/yaml.v3"
)

import (
	adminconfig "github.com/apache/dubbo-go-pixiu/admin/config"
	"github.com/apache/dubbo-go-pixiu/admin/logic"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

type listenerDraftService interface {
	CreateDraft(context.Context, schema.AdminObject) (logic.ListenerDraft, error)
	CreateFromPublished(context.Context, string) (logic.ListenerDraft, error)
	UpdateDraft(context.Context, string, schema.AdminObject, int64) (logic.ListenerDraft, error)
	GetDraft(context.Context, string) (logic.ListenerDraft, error)
	ListDrafts(context.Context) ([]logic.ListenerDraft, error)
	Status(context.Context, string) (logic.ListenerDraftStatus, error)
	Diff(context.Context, string) (logic.ListenerDraftDiff, error)
	ValidateRuntimeConstraints(context.Context, string, schema.CompiledListener) error
	Publish(context.Context, string, int64) (logic.ListenerPublishResult, error)
	History(context.Context, string) ([]logic.ListenerHistoryEntry, error)
	Rollback(context.Context, string, int64, int64) (logic.ListenerPublishResult, error)
	DeleteDraft(context.Context, string, int64) error
}

var (
	newListenerDraftService             = func() (listenerDraftService, error) { return logic.NewAdminListenerDraftStore() }
	errListenerExpectedRevisionRequired = errors.New("positive expectedRevision is required")
	errListenerHistoryRevisionRequired  = errors.New("positive history revision is required")
)

type listenerDraftRequest struct {
	Object           *schema.AdminObject `json:"object"`
	ExpectedRevision int64               `json:"expectedRevision"`
}

type listenerValidationResponse struct {
	Valid  bool               `json:"valid"`
	Object schema.AdminObject `json:"object"`
}

type listenerPreviewResponse struct {
	Object schema.AdminObject `json:"object"`
	YAML   string             `json:"yaml"`
}

type listenerErrorResponse struct {
	Message string                   `json:"message"`
	Issues  []schema.ValidationIssue `json:"issues,omitempty"`
}

// GetListenerSchema returns only the AdminListener form and validation schema.
func GetListenerSchema(c *gin.Context) {
	registry, err := schema.DefaultRegistry()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	definition, ok := registry.Lookup(schema.KindAdminListener)
	if !ok {
		writeListenerDraftError(c, schema.ErrSchemaNotFound)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet([]schema.ObjectSchema{definition}))
}

func CreateListenerDraft(c *gin.Context) {
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	if sourceName := c.Query("sourceName"); sourceName != "" {
		createListenerDraftFromSource(c, store, sourceName)
		return
	}
	object, _, err := decodeListenerDraftRequest(c)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	created, err := store.CreateDraft(c.Request.Context(), object)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(created))
}

func createListenerDraftFromSource(c *gin.Context, store listenerDraftService, sourceName string) {
	if c.Request.Body != nil {
		body, readErr := io.ReadAll(io.LimitReader(c.Request.Body, maxRouteBindingRequestBytes+1))
		if readErr != nil {
			writeListenerDraftError(c, readErr)
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			writeListenerDraftError(c, errors.New("sourceName creation does not accept a request body"))
			return
		}
	}
	created, err := store.CreateFromPublished(c.Request.Context(), sourceName)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(created))
}

func UpdateListenerDraft(c *gin.Context) {
	id := strings.TrimSpace(c.Query("id"))
	object, bodyRevision, err := decodeListenerDraftRequest(c)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	revision, err := resolveListenerExpectedRevision(c, bodyRevision)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	updated, err := store.UpdateDraft(c.Request.Context(), id, object, revision)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(updated))
}

func GetListenerDraft(c *gin.Context) {
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	draft, err := store.GetDraft(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(draft))
}

func ListListenerDrafts(c *gin.Context) {
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	drafts, err := store.ListDrafts(c.Request.Context())
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(drafts))
}

func ValidateListenerDraft(c *gin.Context) {
	compiled, err := compileAndValidateListenerRequest(c)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(listenerValidationResponse{Valid: true, Object: compiled.Source}))
}

func PreviewListenerDraft(c *gin.Context) {
	compiled, err := compileAndValidateListenerRequest(c)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	preview, err := compiled.PreviewYAML()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(listenerPreviewResponse{Object: compiled.Source, YAML: string(preview)}))
}

func compileAndValidateListenerRequest(c *gin.Context) (schema.CompiledListener, error) {
	object, _, err := decodeListenerDraftRequest(c)
	if err != nil {
		return schema.CompiledListener{}, err
	}
	registry, err := schema.DefaultRegistry()
	if err != nil {
		return schema.CompiledListener{}, err
	}
	if object.Kind == "" {
		object.Kind = schema.KindAdminListener
	}
	if object.Kind != schema.KindAdminListener {
		return schema.CompiledListener{}, errors.New("kind must be AdminListener")
	}
	compiled, err := schema.CompileAdminListener(registry, object)
	if err != nil {
		return schema.CompiledListener{}, err
	}
	store, err := newListenerDraftService()
	if err != nil {
		return schema.CompiledListener{}, err
	}
	if err := store.ValidateRuntimeConstraints(c.Request.Context(), strings.TrimSpace(c.Query("id")), compiled); err != nil {
		return schema.CompiledListener{}, err
	}
	return compiled, nil
}

func GetListenerDraftStatus(c *gin.Context) {
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	status, err := store.Status(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(status))
}

func GetListenerDraftDiff(c *gin.Context) {
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	diff, err := store.Diff(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(diff))
}

func PublishListenerDraft(c *gin.Context) {
	revision, err := resolveListenerExpectedRevision(c, 0)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	result, err := store.Publish(c.Request.Context(), strings.TrimSpace(c.Query("id")), revision)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(result))
}

func GetListenerHistory(c *gin.Context) {
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	entries, err := store.History(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(entries))
}

func RollbackListenerDraft(c *gin.Context) {
	historyRevision, err := parseListenerHistoryRevision(c)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	expectedRevision, err := resolveListenerExpectedRevision(c, 0)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	result, err := store.Rollback(c.Request.Context(), strings.TrimSpace(c.Query("id")), historyRevision, expectedRevision)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(result))
}

func DeleteListenerDraft(c *gin.Context) {
	revision, err := resolveListenerExpectedRevision(c, 0)
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	store, err := newListenerDraftService()
	if err != nil {
		writeListenerDraftError(c, err)
		return
	}
	if err := store.DeleteDraft(c.Request.Context(), strings.TrimSpace(c.Query("id")), revision); err != nil {
		writeListenerDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet("delete listener draft success!"))
}

func parseListenerHistoryRevision(c *gin.Context) (int64, error) {
	value := strings.TrimSpace(c.Query("revision"))
	if value == "" {
		return 0, errListenerHistoryRevisionRequired
	}
	revision, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("history revision %q is invalid", value)
	}
	if revision <= 0 {
		return 0, errListenerHistoryRevisionRequired
	}
	return revision, nil
}

func resolveListenerExpectedRevision(c *gin.Context, bodyRevision int64) (int64, error) {
	revision, err := listenerExpectedRevision(c)
	if err != nil {
		return 0, err
	}
	if bodyRevision > 0 {
		if revision > 0 && revision != bodyRevision {
			return 0, errors.New("expectedRevision values disagree")
		}
		revision = bodyRevision
	}
	if revision <= 0 {
		return 0, errListenerExpectedRevisionRequired
	}
	return revision, nil
}

func decodeListenerDraftRequest(c *gin.Context) (schema.AdminObject, int64, error) {
	if content := c.PostForm("content"); strings.TrimSpace(content) != "" {
		object, err := decodeListenerObjectYAML([]byte(content))
		return object, 0, err
	}
	body, err := readBoundedListenerBody(c)
	if err != nil {
		return schema.AdminObject{}, 0, err
	}
	if object, revision, ok, jsonErr := decodeListenerDraftJSON(body); ok {
		return object, revision, jsonErr
	}
	object, err := decodeListenerObjectYAML(body)
	if err != nil {
		return schema.AdminObject{}, 0, fmt.Errorf("decode listener draft request: %w", err)
	}
	return object, 0, nil
}

func readBoundedListenerBody(c *gin.Context) ([]byte, error) {
	if c.Request.Body == nil {
		return nil, errors.New("listener draft request body is empty")
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRouteBindingRequestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read listener draft request: %w", err)
	}
	if len(body) > maxRouteBindingRequestBytes {
		return nil, errors.New("listener draft request exceeds size limit")
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil, errors.New("listener draft request body is empty")
	}
	return body, nil
}

func decodeListenerDraftJSON(body []byte) (schema.AdminObject, int64, bool, error) {
	var jsonObject map[string]json.RawMessage
	if err := json.Unmarshal(body, &jsonObject); err != nil {
		return schema.AdminObject{}, 0, false, nil
	}
	if jsonObject == nil {
		return schema.AdminObject{}, 0, true, errors.New("listener draft request must be an object")
	}
	if _, wrapped := jsonObject["object"]; wrapped {
		var request listenerDraftRequest
		if err := decodeStrictListenerJSON(body, &request); err != nil {
			return schema.AdminObject{}, 0, true, err
		}
		if request.Object == nil {
			return schema.AdminObject{}, 0, true, errors.New("listener draft request object is required")
		}
		if request.ExpectedRevision < 0 {
			return schema.AdminObject{}, 0, true, errors.New("expectedRevision must not be negative")
		}
		return *request.Object, request.ExpectedRevision, true, nil
	}
	var object schema.AdminObject
	if err := decodeStrictListenerJSON(body, &object); err != nil {
		return schema.AdminObject{}, 0, true, err
	}
	return object, 0, true, nil
}

func decodeStrictListenerJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode listener draft JSON: %w", err)
	}
	return nil
}

func decodeListenerObjectYAML(data []byte) (schema.AdminObject, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var object schema.AdminObject
	if err := decoder.Decode(&object); err != nil {
		return schema.AdminObject{}, fmt.Errorf("decode listener draft YAML: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return schema.AdminObject{}, errors.New("listener draft YAML must contain one document")
		}
		return schema.AdminObject{}, fmt.Errorf("decode listener draft YAML: %w", err)
	}
	return object, nil
}

func listenerExpectedRevision(c *gin.Context) (int64, error) {
	value := strings.TrimSpace(c.Query("expectedRevision"))
	if value == "" {
		value = strings.Trim(strings.TrimSpace(c.GetHeader("If-Match")), `"`)
	}
	if value == "" {
		return 0, nil
	}
	revision, err := strconv.ParseInt(value, 10, 64)
	if err != nil || revision < 0 {
		return 0, fmt.Errorf("expectedRevision %q is invalid", value)
	}
	return revision, nil
}

func writeListenerDraftError(c *gin.Context, err error) {
	if errors.Is(err, logic.ErrListenerDraftConflict) || errors.Is(err, logic.ErrListenerPublishConflict) {
		c.JSON(http.StatusOK, adminconfig.RetData{Code: adminconfig.RETRY, Data: err.Error()})
		return
	}
	var issues schema.ValidationErrors
	if errors.As(err, &issues) {
		c.JSON(http.StatusOK, adminconfig.RetData{
			Code: adminconfig.ERR,
			Data: listenerErrorResponse{Message: err.Error(), Issues: []schema.ValidationIssue(issues)},
		})
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithError(err))
}
