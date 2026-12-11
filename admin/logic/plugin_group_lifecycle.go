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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

import (
	"go.etcd.io/etcd/api/v3/mvccpb"

	clientv3 "go.etcd.io/etcd/client/v3"

	"gopkg.in/yaml.v3"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

const (
	pluginGroupHistorySegment    = "history/plugin-groups"
	pluginGroupGenerationSegment = "unpublished/plugin-group-generation"
	pluginGroupNameFieldPath     = "metadata.name"
)

var (
	ErrPluginGroupPublishConflict = errors.New("plugin group publish conflict")
	ErrPluginGroupNameConflict    = errors.New("published plugin group name already exists")
	ErrPluginGroupNameImmutable   = errors.New("published plugin group name cannot be changed")
)

type PluginGroupPublishResult struct {
	ID                string `json:"id"`
	RuntimeName       string `json:"runtimeName"`
	DraftRevision     int64  `json:"draftRevision"`
	PublishedRevision int64  `json:"publishedRevision"`
	HistoryRevision   int64  `json:"historyRevision"`
}

type PluginGroupHistoryEntry struct {
	Revision    int64              `json:"revision"`
	PublishedAt time.Time          `json:"publishedAt"`
	RuntimeName string             `json:"runtimeName"`
	Object      schema.AdminObject `json:"object"`
}

// PublishedPluginGroup represents a persisted PluginGroup entry returned by
// catalog listing. Entries originally written with the legacy Go-plugin schema
// (groupName/plugins/externalLookupName without http_filters) set LegacyFormat
// to true so callers can distinguish them from migrated HTTP filter chains.
type PublishedPluginGroup struct {
	schema.PluginGroup
	LegacyFormat bool `json:"legacyFormat,omitempty"`
}

type pluginGroupConstraintError struct {
	sentinel error
	issues   schema.ValidationErrors
}

func (e pluginGroupConstraintError) Error() string {
	if len(e.issues) > 0 {
		return e.issues.Error()
	}
	return e.sentinel.Error()
}

func (e pluginGroupConstraintError) Unwrap() []error {
	return []error{e.sentinel, e.issues}
}

type pluginGroupRuntimeEntry struct {
	keyName string
	group   PublishedPluginGroup
	kv      *mvccpb.KeyValue
}

func decodePublishedPluginGroup(keyName string, raw []byte) (PublishedPluginGroup, error) {
	var group schema.PluginGroup
	if err := yaml.Unmarshal(raw, &group); err != nil {
		return PublishedPluginGroup{}, fmt.Errorf("decode published plugin group %q: %w", keyName, err)
	}
	var fields map[string]any
	_ = yaml.Unmarshal(raw, &fields)
	legacyFormat := isLegacyPluginGroupDocument(fields)
	if group.Name == "" {
		if legacyName, ok := fields["groupName"].(string); ok && strings.TrimSpace(legacyName) != "" {
			group.Name = strings.TrimSpace(legacyName)
		} else {
			group.Name = keyName
		}
	}
	if group.HTTPFilters == nil {
		group.HTTPFilters = []schema.PluginGroupFilter{}
	}
	return PublishedPluginGroup{PluginGroup: group, LegacyFormat: legacyFormat}, nil
}

func isLegacyPluginGroupDocument(fields map[string]any) bool {
	if len(fields) == 0 {
		return false
	}
	if _, hasHTTPFilters := fields["http_filters"]; hasHTTPFilters {
		return false
	}
	for _, legacyKey := range []string{"groupName", "plugins", "externalLookupName"} {
		if _, exists := fields[legacyKey]; exists {
			return true
		}
	}
	return false
}

func pluginGroupDigest(group schema.PluginGroup) string {
	value, _ := yaml.Marshal(group)
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func (s *PluginGroupDraftStore) lifecycleKey() string {
	return s.root + "/" + pluginGroupGenerationSegment
}

func (s *PluginGroupDraftStore) historyPrefix(runtimeName string) string {
	return s.root + "/" + pluginGroupHistorySegment + "/" + runtimeName + "/"
}

func (s *PluginGroupDraftStore) historyKey(runtimeName string, revision int64) string {
	return s.historyPrefix(runtimeName) + fmt.Sprintf("%020d", revision)
}

func (s *PluginGroupDraftStore) readNumber(ctx context.Context, key string) (int64, int64, error) {
	response, err := s.kv.Get(ctx, key)
	if err != nil {
		return 0, 0, fmt.Errorf("read %q: %w", key, err)
	}
	if len(response.Kvs) == 0 {
		return 0, 0, nil
	}
	value, err := strconv.ParseInt(string(response.Kvs[0].Value), 10, 64)
	if err != nil || value < 0 {
		return 0, 0, fmt.Errorf("invalid counter at %q", key)
	}
	return value, response.Kvs[0].ModRevision, nil
}

func (s *PluginGroupDraftStore) publishedEntries(ctx context.Context) ([]pluginGroupRuntimeEntry, error) {
	prefix := s.runtimePrefix()
	response, err := s.kv.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("list published plugin groups: %w", err)
	}
	entries := make([]pluginGroupRuntimeEntry, 0, len(response.Kvs))
	for _, kv := range response.Kvs {
		keyName := strings.TrimPrefix(string(kv.Key), prefix)
		if keyName == "" || strings.Contains(keyName, "/") {
			continue
		}
		group, err := decodePublishedPluginGroup(keyName, kv.Value)
		if err != nil {
			return nil, err
		}
		entries = append(entries, pluginGroupRuntimeEntry{keyName: keyName, group: group, kv: kv})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].keyName < entries[j].keyName })
	return entries, nil
}

// ValidateRuntimeConstraints enforces name immutability for published-linked
// drafts and name uniqueness across published plugin groups.
func (s *PluginGroupDraftStore) ValidateRuntimeConstraints(ctx context.Context, draftID string, compiled schema.CompiledPluginGroup) error {
	sourceName := ""
	if draftID != "" {
		draft, err := s.GetDraft(ctx, draftID)
		if err != nil {
			return err
		}
		sourceName = draft.SourceName
	}
	if sourceName != "" && compiled.Group.Name != sourceName {
		return schema.ValidationErrors{{
			Path:    pluginGroupNameFieldPath,
			Code:    "immutable",
			Message: fmt.Sprintf("published plugin group %q cannot be renamed", sourceName),
		}}
	}
	entries, err := s.publishedEntries(routeBindingContext(ctx))
	if err != nil {
		return err
	}
	return checkPluginGroupDuplicateName(sourceName, compiled.Group.Name, entries)
}

func checkPluginGroupDuplicateName(sourceName, targetName string, entries []pluginGroupRuntimeEntry) error {
	for _, entry := range entries {
		if sourceName != "" && entry.keyName == sourceName {
			continue
		}
		if entry.keyName == targetName || strings.TrimSpace(entry.group.Name) == targetName {
			return schema.ValidationErrors{{
				Path:    pluginGroupNameFieldPath,
				Code:    "duplicate",
				Message: ErrPluginGroupNameConflict.Error(),
			}}
		}
	}
	return nil
}

func (s *PluginGroupDraftStore) Publish(ctx context.Context, id string, expectedRevision int64) (PluginGroupPublishResult, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	return s.publish(ctx, draft, draft.Object, expectedRevision, false)
}

func (s *PluginGroupDraftStore) publish(ctx context.Context, draft PluginGroupDraft, object schema.AdminObject, expectedRevision int64, restoreMissing bool) (PluginGroupPublishResult, error) {
	if expectedRevision <= 0 {
		return PluginGroupPublishResult{}, errors.New("positive expectedRevision is required")
	}
	if draft.Revision != expectedRevision {
		return PluginGroupPublishResult{}, fmt.Errorf("%w: draft revision changed", ErrPluginGroupPublishConflict)
	}
	registry, err := schema.NewBuiltinRegistry()
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	compiled, err := schema.CompileAdminPluginGroup(registry, object)
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	ctx = routeBindingContext(ctx)
	generation, generationRevision, err := s.readNumber(ctx, s.lifecycleKey())
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	entries, err := s.publishedEntries(ctx)
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	source, err := checkPluginGroupPublishGuards(draft, compiled.Group, entries, restoreMissing)
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	return s.commitPublish(ctx, draft, compiled, source, generation, generationRevision, expectedRevision)
}

func checkPluginGroupPublishGuards(draft PluginGroupDraft, target schema.PluginGroup, entries []pluginGroupRuntimeEntry, restoreMissing bool) (*pluginGroupRuntimeEntry, error) {
	if draft.SourceName != "" && target.Name != draft.SourceName {
		return nil, pluginGroupConstraintError{
			sentinel: ErrPluginGroupNameImmutable,
			issues: schema.ValidationErrors{{
				Path:    pluginGroupNameFieldPath,
				Code:    "immutable",
				Message: fmt.Sprintf("published plugin group %q cannot be renamed", draft.SourceName),
			}},
		}
	}
	var source *pluginGroupRuntimeEntry
	for i := range entries {
		entry := &entries[i]
		if draft.SourceName != "" && entry.keyName == draft.SourceName {
			source = entry
			continue
		}
		if entry.keyName == target.Name || strings.TrimSpace(entry.group.Name) == target.Name {
			return nil, fmt.Errorf("%w: %q", ErrPluginGroupNameConflict, target.Name)
		}
	}
	if err := checkPluginGroupSourceState(draft, source, restoreMissing); err != nil {
		return nil, err
	}
	return source, nil
}

func checkPluginGroupSourceState(draft PluginGroupDraft, source *pluginGroupRuntimeEntry, restoreMissing bool) error {
	if draft.SourceName == "" {
		return nil
	}
	if source == nil && !restoreMissing {
		return fmt.Errorf("%w: source plugin group %q was removed", ErrPluginGroupPublishConflict, draft.SourceName)
	}
	if source != nil && draft.sourceDigest != "" && pluginGroupDigest(source.group.PluginGroup) != draft.sourceDigest {
		return fmt.Errorf("%w: source plugin group %q changed", ErrPluginGroupPublishConflict, draft.SourceName)
	}
	return nil
}

func (s *PluginGroupDraftStore) commitPublish(ctx context.Context, draft PluginGroupDraft, compiled schema.CompiledPluginGroup, source *pluginGroupRuntimeEntry, generation, generationRevision, expectedRevision int64) (PluginGroupPublishResult, error) {
	runtimeName := compiled.Group.Name
	runtimeYAML, err := yaml.Marshal(compiled.Group)
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	historyRevision := generation + 1
	historyEntry := PluginGroupHistoryEntry{
		Revision:    historyRevision,
		PublishedAt: time.Now().UTC(),
		RuntimeName: runtimeName,
		Object:      compiled.Source,
	}
	historyValue, err := json.Marshal(historyEntry)
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	draftValue, err := json.Marshal(pluginGroupDraftRecord{
		Object:       compiled.Source,
		SourceName:   runtimeName,
		SourceDigest: pluginGroupDigest(compiled.Group),
	})
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	sourceModRevision := int64(0)
	if source != nil {
		sourceModRevision = source.kv.ModRevision
	}
	comparisons := []clientv3.Cmp{
		compareRevision(s.lifecycleKey(), generationRevision),
		compareRevision(s.draftKey(draft.ID), expectedRevision),
		compareRevision(s.runtimeKey(runtimeName), sourceModRevision),
	}
	operations := []clientv3.Op{
		clientv3.OpPut(s.runtimeKey(runtimeName), string(runtimeYAML)),
		clientv3.OpPut(s.draftKey(draft.ID), string(draftValue)),
		clientv3.OpPut(s.historyKey(runtimeName, historyRevision), string(historyValue)),
		clientv3.OpPut(s.lifecycleKey(), strconv.FormatInt(historyRevision, 10)),
	}
	response, err := s.kv.Txn(ctx).If(comparisons...).Then(operations...).Commit()
	if err != nil {
		return PluginGroupPublishResult{}, fmt.Errorf("publish plugin group: %w", err)
	}
	if !response.Succeeded {
		return PluginGroupPublishResult{}, fmt.Errorf("%w: draft or published plugin group changed", ErrPluginGroupPublishConflict)
	}
	return PluginGroupPublishResult{
		ID:                draft.ID,
		RuntimeName:       runtimeName,
		DraftRevision:     response.Header.Revision,
		PublishedRevision: response.Header.Revision,
		HistoryRevision:   historyRevision,
	}, nil
}

func (s *PluginGroupDraftStore) History(ctx context.Context, id string) ([]PluginGroupHistoryEntry, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return nil, err
	}
	if draft.SourceName == "" {
		return []PluginGroupHistoryEntry{}, nil
	}
	response, err := s.kv.Get(routeBindingContext(ctx), s.historyPrefix(draft.SourceName), clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("list plugin group history: %w", err)
	}
	entries := make([]PluginGroupHistoryEntry, 0, len(response.Kvs))
	for _, kv := range response.Kvs {
		var entry PluginGroupHistoryEntry
		if err := json.Unmarshal(kv.Value, &entry); err != nil {
			return nil, fmt.Errorf("decode plugin group history: %w", err)
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Revision < entries[j].Revision })
	return entries, nil
}

func (s *PluginGroupDraftStore) Rollback(ctx context.Context, id string, historyRevision, expectedDraftRevision int64) (PluginGroupPublishResult, error) {
	if historyRevision <= 0 {
		return PluginGroupPublishResult{}, errors.New("positive history revision is required")
	}
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return PluginGroupPublishResult{}, err
	}
	if draft.SourceName == "" {
		return PluginGroupPublishResult{}, errors.New("plugin group history revision not found")
	}
	response, err := s.kv.Get(routeBindingContext(ctx), s.historyKey(draft.SourceName, historyRevision))
	if err != nil {
		return PluginGroupPublishResult{}, fmt.Errorf("get plugin group history: %w", err)
	}
	if len(response.Kvs) == 0 {
		return PluginGroupPublishResult{}, errors.New("plugin group history revision not found")
	}
	var entry PluginGroupHistoryEntry
	if err := json.Unmarshal(response.Kvs[0].Value, &entry); err != nil {
		return PluginGroupPublishResult{}, fmt.Errorf("decode plugin group history: %w", err)
	}
	if entry.Revision != historyRevision || entry.RuntimeName != draft.SourceName {
		return PluginGroupPublishResult{}, fmt.Errorf("%w: history does not match draft source", ErrPluginGroupPublishConflict)
	}
	return s.publish(ctx, draft, entry.Object, expectedDraftRevision, true)
}

func (s *PluginGroupDraftStore) DeleteDraft(ctx context.Context, id string, expectedRevision int64) error {
	if !validPluginGroupDraftID(id) || expectedRevision <= 0 {
		return errors.New("valid draft id and positive expectedRevision are required")
	}
	response, err := s.kv.Txn(routeBindingContext(ctx)).
		If(compareRevision(s.draftKey(id), expectedRevision)).
		Then(clientv3.OpDelete(s.draftKey(id))).
		Commit()
	if err != nil {
		return fmt.Errorf("delete plugin group draft: %w", err)
	}
	if !response.Succeeded {
		return fmt.Errorf("%w: draft revision changed", ErrPluginGroupDraftConflict)
	}
	return nil
}

// ListPublished returns all published plugin groups sorted by name so the
// Listener editor can pick individual filters or full groups.
func (s *PluginGroupDraftStore) ListPublished(ctx context.Context) ([]PublishedPluginGroup, error) {
	entries, err := s.publishedEntries(routeBindingContext(ctx))
	if err != nil {
		return nil, err
	}
	groups := make([]PublishedPluginGroup, 0, len(entries))
	for _, entry := range entries {
		groups = append(groups, entry.group)
	}
	return groups, nil
}

// GetPublishedYAML returns the persisted YAML for one published PluginGroup.
func (s *PluginGroupDraftStore) GetPublishedYAML(ctx context.Context, name string) (string, error) {
	if !validPluginGroupName(name) {
		return "", errors.New("valid plugin group name is required")
	}
	response, err := s.kv.Get(routeBindingContext(ctx), s.runtimeKey(name))
	if err != nil {
		return "", fmt.Errorf("get published plugin group %q: %w", name, err)
	}
	if len(response.Kvs) == 0 {
		return "", fmt.Errorf("%w: %s", ErrPluginGroupRuntimeNotFound, name)
	}
	return string(response.Kvs[0].Value), nil
}

// CreatePublished validates and writes a new published PluginGroup directly,
// advancing the generation marker so drafts detect concurrent changes.
func (s *PluginGroupDraftStore) CreatePublished(ctx context.Context, object schema.AdminObject) (schema.PluginGroup, error) {
	return s.writePublished(ctx, object, true)
}

// UpdatePublished validates and replaces an existing published PluginGroup,
// advancing the generation marker so linked drafts detect stale state.
func (s *PluginGroupDraftStore) UpdatePublished(ctx context.Context, object schema.AdminObject) (schema.PluginGroup, error) {
	return s.writePublished(ctx, object, false)
}

func (s *PluginGroupDraftStore) writePublished(ctx context.Context, object schema.AdminObject, create bool) (schema.PluginGroup, error) {
	object, err := pluginGroupDraftObject(object)
	if err != nil {
		return schema.PluginGroup{}, err
	}
	registry, err := schema.NewBuiltinRegistry()
	if err != nil {
		return schema.PluginGroup{}, err
	}
	compiled, err := schema.CompileAdminPluginGroup(registry, object)
	if err != nil {
		return schema.PluginGroup{}, err
	}
	ctx = routeBindingContext(ctx)
	generation, generationRevision, err := s.readNumber(ctx, s.lifecycleKey())
	if err != nil {
		return schema.PluginGroup{}, err
	}
	entries, err := s.publishedEntries(ctx)
	if err != nil {
		return schema.PluginGroup{}, err
	}
	existingRevision, err := resolvePluginGroupDirectTarget(create, compiled.Group.Name, entries)
	if err != nil {
		return schema.PluginGroup{}, err
	}
	runtimeYAML, err := yaml.Marshal(compiled.Group)
	if err != nil {
		return schema.PluginGroup{}, err
	}
	response, err := s.kv.Txn(ctx).If(
		compareRevision(s.lifecycleKey(), generationRevision),
		compareRevision(s.runtimeKey(compiled.Group.Name), existingRevision),
	).Then(
		clientv3.OpPut(s.runtimeKey(compiled.Group.Name), string(runtimeYAML)),
		clientv3.OpPut(s.lifecycleKey(), strconv.FormatInt(generation+1, 10)),
	).Commit()
	if err != nil {
		return schema.PluginGroup{}, fmt.Errorf("write published plugin group %q: %w", compiled.Group.Name, err)
	}
	if !response.Succeeded {
		return schema.PluginGroup{}, ErrPluginGroupPublishConflict
	}
	return compiled.Group, nil
}

func resolvePluginGroupDirectTarget(create bool, targetName string, entries []pluginGroupRuntimeEntry) (int64, error) {
	existing, err := findPluginGroupTargetAndCheckConflicts(targetName, entries)
	if err != nil {
		return 0, err
	}
	if err := checkPluginGroupDirectMode(create, existing != nil, targetName); err != nil {
		return 0, err
	}
	if existing == nil {
		return 0, nil
	}
	return existing.kv.ModRevision, nil
}

func findPluginGroupTargetAndCheckConflicts(targetName string, entries []pluginGroupRuntimeEntry) (*pluginGroupRuntimeEntry, error) {
	var existing *pluginGroupRuntimeEntry
	for i := range entries {
		entry := &entries[i]
		if entry.keyName == targetName {
			existing = entry
			continue
		}
		if strings.TrimSpace(entry.group.Name) == targetName {
			return nil, fmt.Errorf("%w: %q", ErrPluginGroupNameConflict, targetName)
		}
	}
	return existing, nil
}

// PublishLegacyStaged validates the first staged document under
// <root>/unpublished/pluginGroup/ and publishes it through the same
// catalog-wide uniqueness check and generation-guarded etcd transaction used by
// draft publication and direct CRUD.
func (s *PluginGroupDraftStore) PublishLegacyStaged(ctx context.Context) error {
	ctx = routeBindingContext(ctx)
	stagedKey, stagedKV, err := s.firstLegacyStaged(ctx)
	if err != nil {
		return err
	}
	compiled, err := s.compileLegacyStaged(stagedKey, stagedKV.Value)
	if err != nil {
		return err
	}
	generation, generationRevision, err := s.readNumber(ctx, s.lifecycleKey())
	if err != nil {
		return err
	}
	entries, err := s.publishedEntries(ctx)
	if err != nil {
		return err
	}
	existing, err := findPluginGroupTargetAndCheckConflicts(compiled.Group.Name, entries)
	if err != nil {
		return err
	}
	existingRevision := int64(0)
	if existing != nil {
		existingRevision = existing.kv.ModRevision
	}
	runtimeYAML, err := yaml.Marshal(compiled.Group)
	if err != nil {
		return err
	}
	response, err := s.kv.Txn(ctx).If(
		compareRevision(s.lifecycleKey(), generationRevision),
		compareRevision(s.runtimeKey(compiled.Group.Name), existingRevision),
		compareRevision(stagedKey, stagedKV.ModRevision),
	).Then(
		clientv3.OpPut(s.runtimeKey(compiled.Group.Name), string(runtimeYAML)),
		clientv3.OpPut(s.lifecycleKey(), strconv.FormatInt(generation+1, 10)),
	).Commit()
	if err != nil {
		return fmt.Errorf("publish staged plugin group %q: %w", compiled.Group.Name, err)
	}
	if !response.Succeeded {
		return ErrPluginGroupPublishConflict
	}
	return nil
}

func (s *PluginGroupDraftStore) compileLegacyStaged(stagedKey string, raw []byte) (schema.CompiledPluginGroup, error) {
	object, err := schema.DecodePluginGroupYAML(raw)
	if err != nil {
		return schema.CompiledPluginGroup{}, err
	}
	if strings.TrimSpace(object.Metadata.Name) == "" {
		object.Metadata.Name = strings.TrimPrefix(stagedKey, s.legacyStagedPrefix())
	}
	registry, err := schema.NewBuiltinRegistry()
	if err != nil {
		return schema.CompiledPluginGroup{}, err
	}
	return schema.CompileAdminPluginGroup(registry, object)
}

func (s *PluginGroupDraftStore) firstLegacyStaged(ctx context.Context) (string, *mvccpb.KeyValue, error) {
	prefix := s.legacyStagedPrefix()
	response, err := s.kv.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return "", nil, fmt.Errorf("get unpublished PluginGroup config: %w", err)
	}
	var candidates []*mvccpb.KeyValue
	for _, kv := range response.Kvs {
		name := strings.TrimPrefix(string(kv.Key), prefix)
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		candidates = append(candidates, kv)
	}
	if len(candidates) == 0 {
		return "", nil, errors.New("unpublished PluginGroup config is empty or invalid")
	}
	sort.Slice(candidates, func(i, j int) bool { return string(candidates[i].Key) < string(candidates[j].Key) })
	return string(candidates[0].Key), candidates[0], nil
}

func checkPluginGroupDirectMode(create, exists bool, name string) error {
	if create && exists {
		return fmt.Errorf("%w: %q", ErrPluginGroupNameConflict, name)
	}
	if !create && !exists {
		return fmt.Errorf("%w: %s", ErrPluginGroupRuntimeNotFound, name)
	}
	return nil
}

// DeletePublished removes a published PluginGroup while advancing the shared
// generation marker.
func (s *PluginGroupDraftStore) DeletePublished(ctx context.Context, name string) error {
	if !validPluginGroupName(name) {
		return errors.New("valid plugin group name is required")
	}
	ctx = routeBindingContext(ctx)
	generation, generationRevision, err := s.readNumber(ctx, s.lifecycleKey())
	if err != nil {
		return err
	}
	_, revision, exists, err := s.getPublished(ctx, name)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: %s", ErrPluginGroupRuntimeNotFound, name)
	}
	response, err := s.kv.Txn(ctx).If(
		compareRevision(s.lifecycleKey(), generationRevision),
		compareRevision(s.runtimeKey(name), revision),
	).Then(
		clientv3.OpDelete(s.runtimeKey(name)),
		clientv3.OpPut(s.lifecycleKey(), strconv.FormatInt(generation+1, 10)),
	).Commit()
	if err != nil {
		return fmt.Errorf("delete published plugin group %q: %w", name, err)
	}
	if !response.Succeeded {
		return ErrPluginGroupPublishConflict
	}
	return nil
}
