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
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

import (
	clientv3 "go.etcd.io/etcd/client/v3"
)

import (
	adminconfig "github.com/apache/dubbo-go-pixiu/admin/config"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

const pluginGroupDraftSegment = "unpublished/plugin-group-drafts"

var (
	ErrPluginGroupDraftNotFound   = errors.New("plugin group draft not found")
	ErrPluginGroupDraftConflict   = errors.New("plugin group draft was modified concurrently")
	ErrPluginGroupRuntimeNotFound = errors.New("published plugin group not found")
	pluginGroupDraftIDPattern     = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type pluginGroupDraftKV interface {
	Get(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error)
	Txn(context.Context) clientv3.Txn
}

type pluginGroupDraftRecord struct {
	Object       schema.AdminObject `json:"object"`
	SourceName   string             `json:"sourceName,omitempty"`
	SourceDigest string             `json:"sourceDigest,omitempty"`
}

type PluginGroupDraft struct {
	ID           string             `json:"id"`
	Object       schema.AdminObject `json:"object"`
	SourceName   string             `json:"sourceName,omitempty"`
	Revision     int64              `json:"revision"`
	sourceDigest string
}

type PluginGroupDraftStatus struct {
	ID                string `json:"id"`
	SourceName        string `json:"sourceName,omitempty"`
	DraftRevision     int64  `json:"draftRevision"`
	PublishedRevision int64  `json:"publishedRevision"`
	DraftExists       bool   `json:"draftExists"`
	PublishedExists   bool   `json:"publishedExists"`
	Dirty             bool   `json:"dirty"`
}

type PluginGroupDiffChange struct {
	Path   string `json:"path"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

type PluginGroupDraftDiff struct {
	ID        string                  `json:"id"`
	Draft     PluginGroupDraft        `json:"draft"`
	Published *schema.AdminObject     `json:"published,omitempty"`
	Changes   []PluginGroupDiffChange `json:"changes"`
}

type PluginGroupDraftStore struct {
	kv    pluginGroupDraftKV
	root  string
	newID func() (string, error)
}

func NewPluginGroupDraftStore(kv pluginGroupDraftKV, root string) (*PluginGroupDraftStore, error) {
	if kv == nil {
		return nil, errors.New("plugin group draft etcd client is nil")
	}
	root = strings.TrimRight(strings.TrimSpace(root), "/")
	if root == "" {
		return nil, errors.New("plugin group draft etcd root path is empty")
	}
	return &PluginGroupDraftStore{kv: kv, root: root, newID: randomPluginGroupDraftID}, nil
}

func NewAdminPluginGroupDraftStore() (*PluginGroupDraftStore, error) {
	if adminconfig.Client == nil || adminconfig.Bootstrap == nil || adminconfig.Client.GetRawClient() == nil {
		return nil, errors.New("admin plugin group draft etcd client is not initialized")
	}
	return NewPluginGroupDraftStore(adminconfig.Client.GetRawClient(), adminconfig.Bootstrap.GetPath())
}

func randomPluginGroupDraftID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate plugin group draft id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func pluginGroupDraftObject(object schema.AdminObject) (schema.AdminObject, error) {
	if object.Kind == "" {
		object.Kind = schema.KindAdminPluginGroup
	}
	if object.Kind != schema.KindAdminPluginGroup {
		return schema.AdminObject{}, fmt.Errorf("plugin group draft kind must be %q", schema.KindAdminPluginGroup)
	}
	return object, nil
}

func validPluginGroupDraftID(id string) bool { return pluginGroupDraftIDPattern.MatchString(id) }

func validPluginGroupName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return trimmed != "" && trimmed == name && !strings.Contains(name, "/")
}

func (s *PluginGroupDraftStore) draftKey(id string) string {
	return s.root + "/" + pluginGroupDraftSegment + "/" + id
}

func (s *PluginGroupDraftStore) draftPrefix() string {
	return s.root + "/" + pluginGroupDraftSegment + "/"
}

func (s *PluginGroupDraftStore) runtimeKey(name string) string {
	return s.root + "/" + PluginGroup + "/" + name
}

func (s *PluginGroupDraftStore) runtimePrefix() string {
	return s.root + "/" + PluginGroup + "/"
}

func (s *PluginGroupDraftStore) legacyStagedPrefix() string {
	return s.root + "/unpublished/" + PluginGroup + "/"
}

// CreateDraft stores an object without business validation. Incomplete drafts
// are allowed in storage; Validate/Preview/Publish enforce full schema rules.
func (s *PluginGroupDraftStore) CreateDraft(ctx context.Context, object schema.AdminObject) (PluginGroupDraft, error) {
	object, err := pluginGroupDraftObject(object)
	if err != nil {
		return PluginGroupDraft{}, err
	}
	return s.create(ctx, pluginGroupDraftRecord{Object: object})
}

// CreateFromPublished seeds a draft from an existing published PluginGroup.
func (s *PluginGroupDraftStore) CreateFromPublished(ctx context.Context, sourceName string) (PluginGroupDraft, error) {
	if !validPluginGroupName(sourceName) {
		return PluginGroupDraft{}, errors.New("valid sourceName is required")
	}
	published, _, exists, err := s.getPublished(ctx, sourceName)
	if err != nil {
		return PluginGroupDraft{}, err
	}
	if !exists {
		return PluginGroupDraft{}, fmt.Errorf("%w: %s", ErrPluginGroupRuntimeNotFound, sourceName)
	}
	return s.create(ctx, pluginGroupDraftRecord{
		Object:       schema.AdminPluginGroupFromPersisted(published.PluginGroup),
		SourceName:   sourceName,
		SourceDigest: pluginGroupDigest(published.PluginGroup),
	})
}

func (s *PluginGroupDraftStore) create(ctx context.Context, record pluginGroupDraftRecord) (PluginGroupDraft, error) {
	value, err := json.Marshal(record)
	if err != nil {
		return PluginGroupDraft{}, fmt.Errorf("encode plugin group draft: %w", err)
	}
	ctx = routeBindingContext(ctx)
	for attempt := 0; attempt < 8; attempt++ {
		id, err := s.newID()
		if err != nil {
			return PluginGroupDraft{}, err
		}
		if !validPluginGroupDraftID(id) {
			return PluginGroupDraft{}, errors.New("generated plugin group draft id is invalid")
		}
		key := s.draftKey(id)
		response, err := s.kv.Txn(ctx).If(clientv3.Compare(clientv3.CreateRevision(key), "=", 0)).Then(clientv3.OpPut(key, string(value))).Commit()
		if err != nil {
			return PluginGroupDraft{}, fmt.Errorf("create plugin group draft: %w", err)
		}
		if response.Succeeded {
			return PluginGroupDraft{
				ID:           id,
				Object:       record.Object,
				SourceName:   record.SourceName,
				Revision:     response.Header.Revision,
				sourceDigest: record.SourceDigest,
			}, nil
		}
	}
	return PluginGroupDraft{}, fmt.Errorf("%w: draft id allocation retries exhausted", ErrPluginGroupDraftConflict)
}

func (s *PluginGroupDraftStore) UpdateDraft(ctx context.Context, id string, object schema.AdminObject, expectedRevision int64) (PluginGroupDraft, error) {
	if !validPluginGroupDraftID(id) {
		return PluginGroupDraft{}, errors.New("plugin group draft id is invalid")
	}
	if expectedRevision <= 0 {
		return PluginGroupDraft{}, errors.New("positive expectedRevision is required")
	}
	object, err := pluginGroupDraftObject(object)
	if err != nil {
		return PluginGroupDraft{}, err
	}
	current, err := s.GetDraft(ctx, id)
	if err != nil {
		return PluginGroupDraft{}, err
	}
	if current.Revision != expectedRevision {
		return PluginGroupDraft{}, fmt.Errorf("%w: %s", ErrPluginGroupDraftConflict, id)
	}
	record := pluginGroupDraftRecord{
		Object:       object,
		SourceName:   current.SourceName,
		SourceDigest: current.sourceDigest,
	}
	value, err := json.Marshal(record)
	if err != nil {
		return PluginGroupDraft{}, fmt.Errorf("encode plugin group draft: %w", err)
	}
	response, err := s.kv.Txn(routeBindingContext(ctx)).
		If(clientv3.Compare(clientv3.ModRevision(s.draftKey(id)), "=", expectedRevision)).
		Then(clientv3.OpPut(s.draftKey(id), string(value))).
		Commit()
	if err != nil {
		return PluginGroupDraft{}, fmt.Errorf("update plugin group draft %q: %w", id, err)
	}
	if !response.Succeeded {
		return PluginGroupDraft{}, fmt.Errorf("%w: %s", ErrPluginGroupDraftConflict, id)
	}
	return PluginGroupDraft{
		ID:           id,
		Object:       object,
		SourceName:   current.SourceName,
		Revision:     response.Header.Revision,
		sourceDigest: current.sourceDigest,
	}, nil
}

func (s *PluginGroupDraftStore) GetDraft(ctx context.Context, id string) (PluginGroupDraft, error) {
	if !validPluginGroupDraftID(id) {
		return PluginGroupDraft{}, errors.New("plugin group draft id is invalid")
	}
	response, err := s.kv.Get(routeBindingContext(ctx), s.draftKey(id))
	if err != nil {
		return PluginGroupDraft{}, fmt.Errorf("get plugin group draft %q: %w", id, err)
	}
	if len(response.Kvs) == 0 {
		return PluginGroupDraft{}, fmt.Errorf("%w: %s", ErrPluginGroupDraftNotFound, id)
	}
	var record pluginGroupDraftRecord
	if err := json.Unmarshal(response.Kvs[0].Value, &record); err != nil {
		return PluginGroupDraft{}, fmt.Errorf("decode plugin group draft %q: %w", id, err)
	}
	return PluginGroupDraft{
		ID:           id,
		Object:       record.Object,
		SourceName:   record.SourceName,
		Revision:     response.Kvs[0].ModRevision,
		sourceDigest: record.SourceDigest,
	}, nil
}

func (s *PluginGroupDraftStore) ListDrafts(ctx context.Context) ([]PluginGroupDraft, error) {
	response, err := s.kv.Get(routeBindingContext(ctx), s.draftPrefix(), clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("list plugin group drafts: %w", err)
	}
	result := make([]PluginGroupDraft, 0, len(response.Kvs))
	for _, kv := range response.Kvs {
		id := strings.TrimPrefix(string(kv.Key), s.draftPrefix())
		if !validPluginGroupDraftID(id) {
			continue
		}
		var record pluginGroupDraftRecord
		if err := json.Unmarshal(kv.Value, &record); err != nil {
			return nil, fmt.Errorf("decode plugin group draft %q: %w", id, err)
		}
		result = append(result, PluginGroupDraft{
			ID:           id,
			Object:       record.Object,
			SourceName:   record.SourceName,
			Revision:     kv.ModRevision,
			sourceDigest: record.SourceDigest,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func (s *PluginGroupDraftStore) getPublished(ctx context.Context, sourceName string) (PublishedPluginGroup, int64, bool, error) {
	response, err := s.kv.Get(routeBindingContext(ctx), s.runtimeKey(sourceName))
	if err != nil {
		return PublishedPluginGroup{}, 0, false, fmt.Errorf("get published plugin group %q: %w", sourceName, err)
	}
	if len(response.Kvs) == 0 {
		return PublishedPluginGroup{}, 0, false, nil
	}
	group, err := decodePublishedPluginGroup(sourceName, response.Kvs[0].Value)
	if err != nil {
		return PublishedPluginGroup{}, 0, false, err
	}
	return group, response.Kvs[0].ModRevision, true, nil
}

func (s *PluginGroupDraftStore) Status(ctx context.Context, id string) (PluginGroupDraftStatus, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return PluginGroupDraftStatus{}, err
	}
	status := PluginGroupDraftStatus{
		ID:            id,
		SourceName:    draft.SourceName,
		DraftRevision: draft.Revision,
		DraftExists:   true,
		Dirty:         true,
	}
	if draft.SourceName == "" {
		return status, nil
	}
	published, revision, exists, err := s.getPublished(ctx, draft.SourceName)
	if err != nil {
		return PluginGroupDraftStatus{}, err
	}
	status.PublishedExists = exists
	status.PublishedRevision = revision
	if exists {
		status.Dirty = !pluginGroupObjectsEqual(schema.AdminPluginGroupFromPersisted(published.PluginGroup), draft.Object)
	}
	return status, nil
}

func (s *PluginGroupDraftStore) Diff(ctx context.Context, id string) (PluginGroupDraftDiff, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return PluginGroupDraftDiff{}, err
	}
	var published *schema.AdminObject
	if draft.SourceName != "" {
		group, _, exists, err := s.getPublished(ctx, draft.SourceName)
		if err != nil {
			return PluginGroupDraftDiff{}, err
		}
		if exists {
			object := schema.AdminPluginGroupFromPersisted(group.PluginGroup)
			published = &object
		}
	}
	changes, err := diffPluginGroupObjects(published, draft.Object)
	if err != nil {
		return PluginGroupDraftDiff{}, err
	}
	return PluginGroupDraftDiff{ID: id, Draft: draft, Published: published, Changes: changes}, nil
}

func pluginGroupObjectsEqual(before, after schema.AdminObject) bool {
	left, leftErr := json.Marshal(before)
	right, rightErr := json.Marshal(after)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

func diffPluginGroupObjects(before *schema.AdminObject, after schema.AdminObject) ([]PluginGroupDiffChange, error) {
	beforeValues := make(map[string]any)
	if before != nil {
		if err := flattenPluginGroupObject(*before, beforeValues); err != nil {
			return nil, err
		}
	}
	afterValues := make(map[string]any)
	if err := flattenPluginGroupObject(after, afterValues); err != nil {
		return nil, err
	}
	paths := mergedPluginGroupPaths(beforeValues, afterValues)
	changes := make([]PluginGroupDiffChange, 0)
	for _, path := range paths {
		beforeValue, beforeExists := beforeValues[path]
		afterValue, afterExists := afterValues[path]
		if beforeExists && afterExists && reflect.DeepEqual(beforeValue, afterValue) {
			continue
		}
		changes = append(changes, PluginGroupDiffChange{
			Path:   path,
			Before: valueOrNil(beforeValue, beforeExists),
			After:  valueOrNil(afterValue, afterExists),
		})
	}
	return changes, nil
}

func mergedPluginGroupPaths(beforeValues, afterValues map[string]any) []string {
	paths := make([]string, 0, len(beforeValues)+len(afterValues))
	for path := range beforeValues {
		paths = append(paths, path)
	}
	for path := range afterValues {
		if _, exists := beforeValues[path]; !exists {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return paths
}

func flattenPluginGroupObject(object schema.AdminObject, values map[string]any) error {
	encoded, err := json.Marshal(object)
	if err != nil {
		return fmt.Errorf("encode plugin group diff object: %w", err)
	}
	var canonical map[string]any
	if err := json.Unmarshal(encoded, &canonical); err != nil {
		return fmt.Errorf("decode plugin group diff object: %w", err)
	}
	flattenPluginGroupValue("", canonical, values)
	return nil
}

func flattenPluginGroupValue(path string, value any, result map[string]any) {
	switch typed := value.(type) {
	case map[string]any:
		if len(typed) == 0 {
			result[path] = typed
			return
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			flattenPluginGroupValue(joinPluginGroupDiffPath(path, key), typed[key], result)
		}
	case []any:
		if len(typed) == 0 {
			result[path] = typed
			return
		}
		for index, item := range typed {
			flattenPluginGroupValue(fmt.Sprintf("%s[%d]", path, index), item, result)
		}
	default:
		result[path] = typed
	}
}

func joinPluginGroupDiffPath(parent, key string) string {
	if key == "" || strings.ContainsAny(key, ".[]\"\\") {
		return parent + "[" + strconv.Quote(key) + "]"
	}
	if parent == "" {
		return key
	}
	return parent + "." + key
}
