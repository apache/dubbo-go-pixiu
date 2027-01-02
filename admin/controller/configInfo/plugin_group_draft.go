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

type pluginGroupDraftService interface {
	CreateDraft(context.Context, schema.AdminObject) (logic.PluginGroupDraft, error)
	CreateFromPublished(context.Context, string) (logic.PluginGroupDraft, error)
	UpdateDraft(context.Context, string, schema.AdminObject, int64) (logic.PluginGroupDraft, error)
	GetDraft(context.Context, string) (logic.PluginGroupDraft, error)
	ListDrafts(context.Context) ([]logic.PluginGroupDraft, error)
	Status(context.Context, string) (logic.PluginGroupDraftStatus, error)
	Diff(context.Context, string) (logic.PluginGroupDraftDiff, error)
	ValidateRuntimeConstraints(context.Context, string, schema.CompiledPluginGroup) error
	Publish(context.Context, string, int64) (logic.PluginGroupPublishResult, error)
	History(context.Context, string) ([]logic.PluginGroupHistoryEntry, error)
	Rollback(context.Context, string, int64, int64) (logic.PluginGroupPublishResult, error)
	DeleteDraft(context.Context, string, int64) error
	ListPublished(context.Context) ([]logic.PublishedPluginGroup, error)
	GetPublishedYAML(context.Context, string) (string, error)
	CreatePublished(context.Context, schema.AdminObject) (schema.PluginGroup, error)
	UpdatePublished(context.Context, schema.AdminObject) (schema.PluginGroup, error)
	DeletePublished(context.Context, string) error
	PublishLegacyStaged(context.Context) error
}

var (
	newPluginGroupDraftService             = func() (pluginGroupDraftService, error) { return logic.NewAdminPluginGroupDraftStore() }
	errPluginGroupExpectedRevisionRequired = errors.New("positive expectedRevision is required")
	errPluginGroupHistoryRevisionRequired  = errors.New("positive history revision is required")
	errPluginGroupRequestTooLarge          = errors.New("plugin group request exceeds size limit")
	errPluginGroupRequestEmpty             = errors.New("plugin group request body is empty")
)

type pluginGroupDraftRequest struct {
	Object           *schema.AdminObject `json:"object"`
	ExpectedRevision int64               `json:"expectedRevision"`
}

type pluginGroupValidationResponse struct {
	Valid  bool               `json:"valid"`
	Object schema.AdminObject `json:"object"`
}

type pluginGroupPreviewResponse struct {
	Object schema.AdminObject `json:"object"`
	YAML   string             `json:"yaml"`
}

type pluginGroupErrorResponse struct {
	Message string                   `json:"message"`
	Issues  []schema.ValidationIssue `json:"issues,omitempty"`
}

// GetPluginGroupSchema returns only the AdminPluginGroup form and validation schema.
func GetPluginGroupSchema(c *gin.Context) {
	registry, err := schema.DefaultRegistry()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	definition, ok := registry.Lookup(schema.KindAdminPluginGroup)
	if !ok {
		writePluginGroupDraftError(c, schema.ErrSchemaNotFound)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet([]schema.ObjectSchema{definition}))
}

// GetPluginGroupList returns all published PluginGroups for catalog browsing
// and Listener filter picking.
func GetPluginGroupList(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	groups, err := store.ListPublished(c.Request.Context())
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(groups))
}

// DetailPluginGroup returns the persisted YAML for one published PluginGroup.
func DetailPluginGroup(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	raw, err := store.GetPublishedYAML(c.Request.Context(), strings.TrimSpace(c.Query("name")))
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(raw))
}

// CreatePluginGroup validates and creates a published PluginGroup directly.
func CreatePluginGroup(c *gin.Context) {
	object, _, err := decodePluginGroupDirectRequest(c)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	created, err := store.CreatePublished(c.Request.Context(), object)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(created))
}

// UpdatePluginGroup validates and updates a published PluginGroup directly.
func UpdatePluginGroup(c *gin.Context) {
	object, _, err := decodePluginGroupDirectRequest(c)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	updated, err := store.UpdatePublished(c.Request.Context(), object)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(updated))
}

// DeletePluginGroup removes a published PluginGroup by name.
func DeletePluginGroup(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	if err := store.DeletePublished(c.Request.Context(), strings.TrimSpace(c.Query("name"))); err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet("delete plugin group success!"))
}

// PublishPluginGroup dispatches lifecycle draft publication when a draft ID or
// optimistic revision is provided, and preserves legacy batch release otherwise.
func PublishPluginGroup(c *gin.Context) {
	if strings.TrimSpace(c.Query("id")) != "" ||
		strings.TrimSpace(c.Query("expectedRevision")) != "" ||
		strings.TrimSpace(c.GetHeader("If-Match")) != "" {
		PublishPluginGroupDraft(c)
		return
	}
	BatchReleasePluginGroup(c)
}

func CreatePluginGroupDraft(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	if sourceName := c.Query("sourceName"); sourceName != "" {
		createPluginGroupDraftFromSource(c, store, sourceName)
		return
	}
	object, _, err := decodePluginGroupDraftRequest(c)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	created, err := store.CreateDraft(c.Request.Context(), object)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(created))
}

func createPluginGroupDraftFromSource(c *gin.Context, store pluginGroupDraftService, sourceName string) {
	if c.Request.Body != nil {
		body, readErr := io.ReadAll(io.LimitReader(c.Request.Body, maxRouteBindingRequestBytes+1))
		if readErr != nil {
			writePluginGroupDraftError(c, readErr)
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			writePluginGroupDraftError(c, errors.New("sourceName creation does not accept a request body"))
			return
		}
	}
	created, err := store.CreateFromPublished(c.Request.Context(), sourceName)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(created))
}

func UpdatePluginGroupDraft(c *gin.Context) {
	id := strings.TrimSpace(c.Query("id"))
	object, bodyRevision, err := decodePluginGroupDraftRequest(c)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	revision, err := resolvePluginGroupExpectedRevision(c, bodyRevision)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	updated, err := store.UpdateDraft(c.Request.Context(), id, object, revision)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(updated))
}

func GetPluginGroupDraft(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	draft, err := store.GetDraft(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(draft))
}

func ListPluginGroupDrafts(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	drafts, err := store.ListDrafts(c.Request.Context())
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(drafts))
}

func ValidatePluginGroupDraft(c *gin.Context) {
	compiled, err := compileAndValidatePluginGroupRequest(c)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(pluginGroupValidationResponse{Valid: true, Object: compiled.Source}))
}

func PreviewPluginGroupDraft(c *gin.Context) {
	compiled, err := compileAndValidatePluginGroupRequest(c)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	preview, err := compiled.PreviewYAML()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(pluginGroupPreviewResponse{Object: compiled.Source, YAML: string(preview)}))
}

func compileAndValidatePluginGroupRequest(c *gin.Context) (schema.CompiledPluginGroup, error) {
	object, _, err := decodePluginGroupDraftRequest(c)
	if err != nil {
		return schema.CompiledPluginGroup{}, err
	}
	registry, err := schema.DefaultRegistry()
	if err != nil {
		return schema.CompiledPluginGroup{}, err
	}
	if object.Kind == "" {
		object.Kind = schema.KindAdminPluginGroup
	}
	if object.Kind != schema.KindAdminPluginGroup {
		return schema.CompiledPluginGroup{}, errors.New("kind must be AdminPluginGroup")
	}
	compiled, err := schema.CompileAdminPluginGroup(registry, object)
	if err != nil {
		return schema.CompiledPluginGroup{}, err
	}
	store, err := newPluginGroupDraftService()
	if err != nil {
		return schema.CompiledPluginGroup{}, err
	}
	if err := store.ValidateRuntimeConstraints(c.Request.Context(), strings.TrimSpace(c.Query("id")), compiled); err != nil {
		return schema.CompiledPluginGroup{}, err
	}
	return compiled, nil
}

func GetPluginGroupDraftStatus(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	status, err := store.Status(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(status))
}

func GetPluginGroupDraftDiff(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	diff, err := store.Diff(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(diff))
}

func PublishPluginGroupDraft(c *gin.Context) {
	revision, err := resolvePluginGroupExpectedRevision(c, 0)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	result, err := store.Publish(c.Request.Context(), strings.TrimSpace(c.Query("id")), revision)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(result))
}

func GetPluginGroupHistory(c *gin.Context) {
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	entries, err := store.History(c.Request.Context(), strings.TrimSpace(c.Query("id")))
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(entries))
}

func RollbackPluginGroupDraft(c *gin.Context) {
	historyRevision, err := parsePluginGroupHistoryRevision(c)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	expectedRevision, err := resolvePluginGroupExpectedRevision(c, 0)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	result, err := store.Rollback(c.Request.Context(), strings.TrimSpace(c.Query("id")), historyRevision, expectedRevision)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet(result))
}

func DeletePluginGroupDraft(c *gin.Context) {
	revision, err := resolvePluginGroupExpectedRevision(c, 0)
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	store, err := newPluginGroupDraftService()
	if err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	if err := store.DeleteDraft(c.Request.Context(), strings.TrimSpace(c.Query("id")), revision); err != nil {
		writePluginGroupDraftError(c, err)
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithRet("delete plugin group draft success!"))
}

func parsePluginGroupHistoryRevision(c *gin.Context) (int64, error) {
	value := strings.TrimSpace(c.Query("revision"))
	if value == "" {
		return 0, errPluginGroupHistoryRevisionRequired
	}
	revision, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("history revision %q is invalid", value)
	}
	if revision <= 0 {
		return 0, errPluginGroupHistoryRevisionRequired
	}
	return revision, nil
}

func resolvePluginGroupExpectedRevision(c *gin.Context, bodyRevision int64) (int64, error) {
	revision, err := pluginGroupExpectedRevision(c)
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
		return 0, errPluginGroupExpectedRevisionRequired
	}
	return revision, nil
}

// decodePluginGroupDirectRequest accepts either AdminPluginGroup objects or
// persisted PluginGroup YAML (used by form-encoded YAML editors).
func decodePluginGroupDirectRequest(c *gin.Context) (schema.AdminObject, int64, error) {
	if content, isForm, err := readPluginGroupFormContent(c); isForm {
		if err != nil {
			return schema.AdminObject{}, 0, err
		}
		object, decodeErr := decodeFlexiblePluginGroupYAML([]byte(content))
		return object, 0, decodeErr
	}
	body, err := readBoundedPluginGroupBody(c)
	if err != nil {
		return schema.AdminObject{}, 0, err
	}
	if object, revision, ok, jsonErr := decodePluginGroupDraftJSON(body); ok {
		if jsonErr == nil {
			return object, revision, nil
		}
		if persisted, persistErr := schema.DecodePluginGroupYAML(body); persistErr == nil {
			return persisted, 0, nil
		}
		return schema.AdminObject{}, 0, jsonErr
	}
	object, err := decodeFlexiblePluginGroupYAML(body)
	if err != nil {
		return schema.AdminObject{}, 0, fmt.Errorf("decode plugin group request: %w", err)
	}
	return object, 0, nil
}

func decodeFlexiblePluginGroupYAML(data []byte) (schema.AdminObject, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err == nil {
		if _, hasKind := raw["kind"]; hasKind {
			return decodePluginGroupObjectYAML(data)
		}
		if _, hasSpec := raw["spec"]; hasSpec {
			return decodePluginGroupObjectYAML(data)
		}
	}
	return schema.DecodePluginGroupYAML(data)
}

func decodePluginGroupDraftRequest(c *gin.Context) (schema.AdminObject, int64, error) {
	if content, isForm, err := readPluginGroupFormContent(c); isForm {
		if err != nil {
			return schema.AdminObject{}, 0, err
		}
		object, decodeErr := decodePluginGroupObjectYAML([]byte(content))
		return object, 0, decodeErr
	}
	body, err := readBoundedPluginGroupBody(c)
	if err != nil {
		return schema.AdminObject{}, 0, err
	}
	if object, revision, ok, jsonErr := decodePluginGroupDraftJSON(body); ok {
		return object, revision, jsonErr
	}
	object, err := decodePluginGroupObjectYAML(body)
	if err != nil {
		return schema.AdminObject{}, 0, fmt.Errorf("decode plugin group draft request: %w", err)
	}
	return object, 0, nil
}

func readPluginGroupFormContent(c *gin.Context) (string, bool, error) {
	if c.Request.Body == nil {
		return "", false, nil
	}
	contentType := strings.ToLower(c.ContentType())
	if contentType != "application/x-www-form-urlencoded" && contentType != "multipart/form-data" {
		return "", false, nil
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRouteBindingRequestBytes)
	var err error
	if contentType == "multipart/form-data" {
		err = c.Request.ParseMultipartForm(maxRouteBindingRequestBytes)
	} else {
		err = c.Request.ParseForm()
	}
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return "", true, errPluginGroupRequestTooLarge
		}
		return "", true, fmt.Errorf("parse plugin group form request: %w", err)
	}
	content := c.Request.PostForm.Get("content")
	if strings.TrimSpace(content) == "" {
		return "", true, errPluginGroupRequestEmpty
	}
	return content, true, nil
}

func readBoundedPluginGroupBody(c *gin.Context) ([]byte, error) {
	if c.Request.Body == nil {
		return nil, errPluginGroupRequestEmpty
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRouteBindingRequestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read plugin group request: %w", err)
	}
	if len(body) > maxRouteBindingRequestBytes {
		return nil, errPluginGroupRequestTooLarge
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil, errPluginGroupRequestEmpty
	}
	return body, nil
}

func decodePluginGroupDraftJSON(body []byte) (schema.AdminObject, int64, bool, error) {
	var jsonObject map[string]json.RawMessage
	if err := json.Unmarshal(body, &jsonObject); err != nil {
		return schema.AdminObject{}, 0, false, nil
	}
	if jsonObject == nil {
		return schema.AdminObject{}, 0, true, errors.New("plugin group draft request must be an object")
	}
	if _, wrapped := jsonObject["object"]; wrapped {
		var request pluginGroupDraftRequest
		if err := decodeStrictPluginGroupJSON(body, &request); err != nil {
			return schema.AdminObject{}, 0, true, err
		}
		if request.Object == nil {
			return schema.AdminObject{}, 0, true, errors.New("plugin group draft request object is required")
		}
		if request.ExpectedRevision < 0 {
			return schema.AdminObject{}, 0, true, errors.New("expectedRevision must not be negative")
		}
		return *request.Object, request.ExpectedRevision, true, nil
	}
	var object schema.AdminObject
	if err := decodeStrictPluginGroupJSON(body, &object); err != nil {
		return schema.AdminObject{}, 0, true, err
	}
	return object, 0, true, nil
}

func decodeStrictPluginGroupJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode plugin group draft JSON: %w", err)
	}
	return nil
}

func decodePluginGroupObjectYAML(data []byte) (schema.AdminObject, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var object schema.AdminObject
	if err := decoder.Decode(&object); err != nil {
		return schema.AdminObject{}, fmt.Errorf("decode plugin group draft YAML: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return schema.AdminObject{}, errors.New("plugin group draft YAML must contain one document")
		}
		return schema.AdminObject{}, fmt.Errorf("decode plugin group draft YAML: %w", err)
	}
	return object, nil
}

func pluginGroupExpectedRevision(c *gin.Context) (int64, error) {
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

func writePluginGroupDraftError(c *gin.Context, err error) {
	if errors.Is(err, logic.ErrPluginGroupDraftConflict) ||
		errors.Is(err, logic.ErrPluginGroupPublishConflict) ||
		errors.Is(err, logic.ErrPluginGroupNameConflict) {
		c.JSON(http.StatusOK, adminconfig.RetData{Code: adminconfig.RETRY, Data: err.Error()})
		return
	}
	var issues schema.ValidationErrors
	if errors.As(err, &issues) {
		c.JSON(http.StatusOK, adminconfig.RetData{
			Code: adminconfig.ERR,
			Data: pluginGroupErrorResponse{Message: err.Error(), Issues: []schema.ValidationIssue(issues)},
		})
		return
	}
	if errors.Is(err, logic.ErrPluginGroupNameImmutable) {
		c.JSON(http.StatusOK, adminconfig.RetData{
			Code: adminconfig.ERR,
			Data: pluginGroupErrorResponse{
				Message: err.Error(),
				Issues: []schema.ValidationIssue{{
					Path:    "metadata.name",
					Code:    "immutable",
					Message: err.Error(),
				}},
			},
		})
		return
	}
	c.JSON(http.StatusOK, adminconfig.WithError(err))
}
