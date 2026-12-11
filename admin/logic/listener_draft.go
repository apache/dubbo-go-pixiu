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

	"gopkg.in/yaml.v3"
)

import (
	adminconfig "github.com/apache/dubbo-go-pixiu/admin/config"
	legacyconfig "github.com/apache/dubbo-go-pixiu/pkg/config"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

const listenerDraftSegment = "unpublished/listener-drafts"

var (
	ErrListenerDraftNotFound   = errors.New("listener draft not found")
	ErrListenerDraftConflict   = errors.New("listener draft was modified concurrently")
	ErrListenerRuntimeNotFound = errors.New("runtime listener not found")
	listenerDraftIDPattern     = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type listenerDraftKV interface {
	Get(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error)
	Txn(context.Context) clientv3.Txn
}

type listenerDraftRecord struct {
	Object schema.AdminObject `json:"object"`
	// SourceName is assigned only when a draft is created from or published to
	// a runtime Listener key (<root>/listeners/<name>).
	SourceName   string `json:"sourceName,omitempty"`
	SourceDigest string `json:"sourceDigest,omitempty"`
}

type ListenerDraft struct {
	ID           string             `json:"id"`
	Object       schema.AdminObject `json:"object"`
	SourceName   string             `json:"sourceName,omitempty"`
	Revision     int64              `json:"revision"`
	sourceDigest string
}

type ListenerDraftStatus struct {
	ID                string `json:"id"`
	SourceName        string `json:"sourceName,omitempty"`
	DraftRevision     int64  `json:"draftRevision"`
	PublishedRevision int64  `json:"publishedRevision"`
	DraftExists       bool   `json:"draftExists"`
	PublishedExists   bool   `json:"publishedExists"`
	Dirty             bool   `json:"dirty"`
}

type ListenerDiffChange struct {
	Path   string `json:"path"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

type ListenerDraftDiff struct {
	ID        string               `json:"id"`
	Draft     ListenerDraft        `json:"draft"`
	Published *schema.AdminObject  `json:"published,omitempty"`
	Changes   []ListenerDiffChange `json:"changes"`
}

type ListenerDraftStore struct {
	kv    listenerDraftKV
	root  string
	newID func() (string, error)
}

func NewListenerDraftStore(kv listenerDraftKV, root string) (*ListenerDraftStore, error) {
	if kv == nil {
		return nil, errors.New("listener draft etcd client is nil")
	}
	root = strings.TrimRight(strings.TrimSpace(root), "/")
	if root == "" {
		return nil, errors.New("listener draft etcd root path is empty")
	}
	return &ListenerDraftStore{kv: kv, root: root, newID: randomListenerDraftID}, nil
}

func NewAdminListenerDraftStore() (*ListenerDraftStore, error) {
	if adminconfig.Client == nil || adminconfig.Bootstrap == nil || adminconfig.Client.GetRawClient() == nil {
		return nil, errors.New("admin listener draft etcd client is not initialized")
	}
	return NewListenerDraftStore(adminconfig.Client.GetRawClient(), adminconfig.Bootstrap.GetPath())
}

func randomListenerDraftID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate listener draft id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func listenerDraftObject(object schema.AdminObject) (schema.AdminObject, error) {
	if object.Kind == "" {
		object.Kind = schema.KindAdminListener
	}
	if object.Kind != schema.KindAdminListener {
		return schema.AdminObject{}, fmt.Errorf("listener draft kind must be %q", schema.KindAdminListener)
	}
	return object, nil
}

func validListenerDraftID(id string) bool { return listenerDraftIDPattern.MatchString(id) }

func validListenerRuntimeName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return trimmed != "" && trimmed == name && !strings.Contains(name, "/")
}

func (s *ListenerDraftStore) draftKey(id string) string {
	return s.root + "/" + listenerDraftSegment + "/" + id
}

func (s *ListenerDraftStore) draftPrefix() string {
	return s.root + "/" + listenerDraftSegment + "/"
}

func (s *ListenerDraftStore) runtimeKey(name string) string {
	return s.root + "/" + Listeners + "/" + name
}

// CreateDraft stores an object without business validation. An empty name and
// incomplete spec are valid drafts; Validate/Preview/Publish apply strict rules.
func (s *ListenerDraftStore) CreateDraft(ctx context.Context, object schema.AdminObject) (ListenerDraft, error) {
	object, err := listenerDraftObject(object)
	if err != nil {
		return ListenerDraft{}, err
	}
	return s.create(ctx, listenerDraftRecord{Object: object})
}

// CreateFromPublished seeds a draft from an existing runtime Listener key.
func (s *ListenerDraftStore) CreateFromPublished(ctx context.Context, sourceName string) (ListenerDraft, error) {
	if !validListenerRuntimeName(sourceName) {
		return ListenerDraft{}, errors.New("valid sourceName is required")
	}
	published, _, exists, err := s.getPublished(ctx, sourceName)
	if err != nil {
		return ListenerDraft{}, err
	}
	if !exists {
		return ListenerDraft{}, fmt.Errorf("%w: %s", ErrListenerRuntimeNotFound, sourceName)
	}
	return s.create(ctx, listenerDraftRecord{
		Object:       schema.AdminListenerFromLegacy(published),
		SourceName:   sourceName,
		SourceDigest: listenerRuntimeDigest(published),
	})
}

func (s *ListenerDraftStore) create(ctx context.Context, record listenerDraftRecord) (ListenerDraft, error) {
	value, err := json.Marshal(record)
	if err != nil {
		return ListenerDraft{}, fmt.Errorf("encode listener draft: %w", err)
	}
	ctx = routeBindingContext(ctx)
	for attempt := 0; attempt < 8; attempt++ {
		id, err := s.newID()
		if err != nil {
			return ListenerDraft{}, err
		}
		if !validListenerDraftID(id) {
			return ListenerDraft{}, errors.New("generated listener draft id is invalid")
		}
		key := s.draftKey(id)
		response, err := s.kv.Txn(ctx).If(clientv3.Compare(clientv3.CreateRevision(key), "=", 0)).Then(clientv3.OpPut(key, string(value))).Commit()
		if err != nil {
			return ListenerDraft{}, fmt.Errorf("create listener draft: %w", err)
		}
		if response.Succeeded {
			return ListenerDraft{
				ID:           id,
				Object:       record.Object,
				SourceName:   record.SourceName,
				Revision:     response.Header.Revision,
				sourceDigest: record.SourceDigest,
			}, nil
		}
	}
	return ListenerDraft{}, fmt.Errorf("%w: draft id allocation retries exhausted", ErrListenerDraftConflict)
}

// UpdateDraft requires the revision returned by the last read or write.
func (s *ListenerDraftStore) UpdateDraft(ctx context.Context, id string, object schema.AdminObject, expectedRevision int64) (ListenerDraft, error) {
	if !validListenerDraftID(id) {
		return ListenerDraft{}, errors.New("listener draft id is invalid")
	}
	if expectedRevision <= 0 {
		return ListenerDraft{}, errors.New("positive expectedRevision is required")
	}
	object, err := listenerDraftObject(object)
	if err != nil {
		return ListenerDraft{}, err
	}
	current, err := s.GetDraft(ctx, id)
	if err != nil {
		return ListenerDraft{}, err
	}
	if current.Revision != expectedRevision {
		return ListenerDraft{}, fmt.Errorf("%w: %s", ErrListenerDraftConflict, id)
	}
	record := listenerDraftRecord{
		Object:       object,
		SourceName:   current.SourceName,
		SourceDigest: current.sourceDigest,
	}
	value, err := json.Marshal(record)
	if err != nil {
		return ListenerDraft{}, fmt.Errorf("encode listener draft: %w", err)
	}
	response, err := s.kv.Txn(routeBindingContext(ctx)).
		If(clientv3.Compare(clientv3.ModRevision(s.draftKey(id)), "=", expectedRevision)).
		Then(clientv3.OpPut(s.draftKey(id), string(value))).
		Commit()
	if err != nil {
		return ListenerDraft{}, fmt.Errorf("update listener draft %q: %w", id, err)
	}
	if !response.Succeeded {
		return ListenerDraft{}, fmt.Errorf("%w: %s", ErrListenerDraftConflict, id)
	}
	return ListenerDraft{
		ID:           id,
		Object:       object,
		SourceName:   current.SourceName,
		Revision:     response.Header.Revision,
		sourceDigest: current.sourceDigest,
	}, nil
}

func (s *ListenerDraftStore) GetDraft(ctx context.Context, id string) (ListenerDraft, error) {
	if !validListenerDraftID(id) {
		return ListenerDraft{}, errors.New("listener draft id is invalid")
	}
	response, err := s.kv.Get(routeBindingContext(ctx), s.draftKey(id))
	if err != nil {
		return ListenerDraft{}, fmt.Errorf("get listener draft %q: %w", id, err)
	}
	if len(response.Kvs) == 0 {
		return ListenerDraft{}, fmt.Errorf("%w: %s", ErrListenerDraftNotFound, id)
	}
	var record listenerDraftRecord
	if err := json.Unmarshal(response.Kvs[0].Value, &record); err != nil {
		return ListenerDraft{}, fmt.Errorf("decode listener draft %q: %w", id, err)
	}
	return ListenerDraft{
		ID:           id,
		Object:       record.Object,
		SourceName:   record.SourceName,
		Revision:     response.Kvs[0].ModRevision,
		sourceDigest: record.SourceDigest,
	}, nil
}

func (s *ListenerDraftStore) ListDrafts(ctx context.Context) ([]ListenerDraft, error) {
	response, err := s.kv.Get(routeBindingContext(ctx), s.draftPrefix(), clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("list listener drafts: %w", err)
	}
	result := make([]ListenerDraft, 0, len(response.Kvs))
	for _, kv := range response.Kvs {
		id := strings.TrimPrefix(string(kv.Key), s.draftPrefix())
		if !validListenerDraftID(id) {
			continue
		}
		var record listenerDraftRecord
		if err := json.Unmarshal(kv.Value, &record); err != nil {
			return nil, fmt.Errorf("decode listener draft %q: %w", id, err)
		}
		result = append(result, ListenerDraft{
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

func (s *ListenerDraftStore) getPublished(ctx context.Context, sourceName string) (legacyconfig.Listener, int64, bool, error) {
	response, err := s.kv.Get(routeBindingContext(ctx), s.runtimeKey(sourceName))
	if err != nil {
		return legacyconfig.Listener{}, 0, false, fmt.Errorf("get runtime listener %q: %w", sourceName, err)
	}
	if len(response.Kvs) == 0 {
		return legacyconfig.Listener{}, 0, false, nil
	}
	var listener legacyconfig.Listener
	if err := yaml.Unmarshal(response.Kvs[0].Value, &listener); err != nil {
		return legacyconfig.Listener{}, 0, false, fmt.Errorf("decode runtime listener %q: %w", sourceName, err)
	}
	return listener, response.Kvs[0].ModRevision, true, nil
}

func (s *ListenerDraftStore) Status(ctx context.Context, id string) (ListenerDraftStatus, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return ListenerDraftStatus{}, err
	}
	status := ListenerDraftStatus{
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
		return ListenerDraftStatus{}, err
	}
	status.PublishedExists = exists
	status.PublishedRevision = revision
	if exists {
		status.Dirty = !listenerObjectsEqual(schema.AdminListenerFromLegacy(published), draft.Object)
	}
	return status, nil
}

func (s *ListenerDraftStore) Diff(ctx context.Context, id string) (ListenerDraftDiff, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return ListenerDraftDiff{}, err
	}
	var published *schema.AdminObject
	if draft.SourceName != "" {
		listener, _, exists, err := s.getPublished(ctx, draft.SourceName)
		if err != nil {
			return ListenerDraftDiff{}, err
		}
		if exists {
			object := schema.AdminListenerFromLegacy(listener)
			published = &object
		}
	}
	changes, err := diffListenerObjects(published, draft.Object)
	if err != nil {
		return ListenerDraftDiff{}, err
	}
	return ListenerDraftDiff{ID: id, Draft: draft, Published: published, Changes: changes}, nil
}

func listenerObjectsEqual(before, after schema.AdminObject) bool {
	left, leftErr := json.Marshal(before)
	right, rightErr := json.Marshal(after)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

func diffListenerObjects(before *schema.AdminObject, after schema.AdminObject) ([]ListenerDiffChange, error) {
	beforeValues := make(map[string]any)
	if before != nil {
		if err := flattenListenerObject(*before, beforeValues); err != nil {
			return nil, err
		}
	}
	afterValues := make(map[string]any)
	if err := flattenListenerObject(after, afterValues); err != nil {
		return nil, err
	}
	paths := mergedSortedPaths(beforeValues, afterValues)
	changes := make([]ListenerDiffChange, 0)
	for _, path := range paths {
		beforeValue, beforeExists := beforeValues[path]
		afterValue, afterExists := afterValues[path]
		if beforeExists && afterExists && reflect.DeepEqual(beforeValue, afterValue) {
			continue
		}
		changes = append(changes, ListenerDiffChange{
			Path:   path,
			Before: valueOrNil(beforeValue, beforeExists),
			After:  valueOrNil(afterValue, afterExists),
		})
	}
	return changes, nil
}

func mergedSortedPaths(beforeValues, afterValues map[string]any) []string {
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

func flattenListenerObject(object schema.AdminObject, values map[string]any) error {
	encoded, err := json.Marshal(object)
	if err != nil {
		return fmt.Errorf("encode listener diff object: %w", err)
	}
	var canonical map[string]any
	if err := json.Unmarshal(encoded, &canonical); err != nil {
		return fmt.Errorf("decode listener diff object: %w", err)
	}
	flattenListenerValue("", canonical, values)
	return nil
}

func flattenListenerValue(path string, value any, result map[string]any) {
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
			flattenListenerValue(joinListenerDiffPath(path, key), typed[key], result)
		}
	case []any:
		if len(typed) == 0 {
			result[path] = typed
			return
		}
		for index, item := range typed {
			flattenListenerValue(fmt.Sprintf("%s[%d]", path, index), item, result)
		}
	default:
		result[path] = typed
	}
}

func joinListenerDiffPath(parent, key string) string {
	if strings.ContainsAny(key, ".[]\"\\") {
		return parent + "[" + strconv.Quote(key) + "]"
	}
	if parent == "" {
		return key
	}
	return parent + "." + key
}
