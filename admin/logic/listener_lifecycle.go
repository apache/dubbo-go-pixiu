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
	legacyconfig "github.com/apache/dubbo-go-pixiu/pkg/config"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

const (
	listenerHistorySegment     = "history/listeners"
	lifecycleGenerationSegment = "unpublished/cluster-generation"
)

var (
	ErrListenerPublishConflict = errors.New("listener publish conflict")
	ErrListenerNameConflict    = errors.New("runtime listener name already exists")
	ErrListenerNameImmutable   = errors.New("published listener name cannot be changed")
	ErrListenerAddressConflict = errors.New("runtime listener socket address already exists")
	ErrListenerClusterNotFound = errors.New("referenced runtime cluster not found")
)

type ListenerPublishResult struct {
	ID                string `json:"id"`
	RuntimeName       string `json:"runtimeName"`
	DraftRevision     int64  `json:"draftRevision"`
	PublishedRevision int64  `json:"publishedRevision"`
	HistoryRevision   int64  `json:"historyRevision"`
}

type ListenerHistoryEntry struct {
	Revision    int64              `json:"revision"`
	PublishedAt time.Time          `json:"publishedAt"`
	RuntimeName string             `json:"runtimeName"`
	Object      schema.AdminObject `json:"object"`
}

type listenerRuntimeEntry struct {
	keyName  string
	listener legacyconfig.Listener
	kv       *mvccpb.KeyValue
}

func listenerRuntimeDigest(listener legacyconfig.Listener) string {
	value, _ := yaml.Marshal(listener)
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func listenerSocketKey(listener legacyconfig.Listener) string {
	address := strings.TrimSpace(listener.Address.SocketAddress.Address)
	port := listener.Address.SocketAddress.Port
	if address == "" || port <= 0 {
		return ""
	}
	return address + ":" + strconv.Itoa(port)
}

// ListenerDraftStore shares the same generation key as ClusterDraftStore so
// cross-resource checks (Cluster deletion vs Listener route references, and
// Listener address/name uniqueness) serialize atomically within bounded txn ops.
func (s *ListenerDraftStore) lifecycleKey() string {
	return s.root + "/" + lifecycleGenerationSegment
}

func (s *ListenerDraftStore) historyPrefix(runtimeName string) string {
	return s.root + "/" + listenerHistorySegment + "/" + runtimeName + "/"
}

func (s *ListenerDraftStore) historyKey(runtimeName string, revision int64) string {
	return s.historyPrefix(runtimeName) + fmt.Sprintf("%020d", revision)
}

func (s *ListenerDraftStore) readNumber(ctx context.Context, key string) (int64, int64, error) {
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

func (s *ListenerDraftStore) runtimeListeners(ctx context.Context) ([]listenerRuntimeEntry, error) {
	prefix := s.root + "/" + Listeners + "/"
	response, err := s.kv.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("list runtime listeners: %w", err)
	}
	entries := make([]listenerRuntimeEntry, 0, len(response.Kvs))
	for _, kv := range response.Kvs {
		keyName := strings.TrimPrefix(string(kv.Key), prefix)
		if keyName == "" || strings.Contains(keyName, "/") {
			continue
		}
		var listener legacyconfig.Listener
		if err := yaml.Unmarshal(kv.Value, &listener); err != nil {
			return nil, fmt.Errorf("decode runtime listener %q: %w", keyName, err)
		}
		entries = append(entries, listenerRuntimeEntry{keyName: keyName, listener: listener, kv: kv})
	}
	return entries, nil
}

func (s *ListenerDraftStore) runtimeClusterNames(ctx context.Context) (map[string]struct{}, error) {
	prefix := s.root + "/" + Clusters + "/"
	response, err := s.kv.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("list runtime clusters: %w", err)
	}
	names := make(map[string]struct{}, len(response.Kvs))
	for _, kv := range response.Kvs {
		idPart := strings.TrimPrefix(string(kv.Key), prefix)
		id, parseErr := strconv.Atoi(idPart)
		if parseErr != nil || id <= 0 {
			continue
		}
		var cluster legacyconfig.Cluster
		if err := yaml.Unmarshal(kv.Value, &cluster); err != nil {
			return nil, fmt.Errorf("decode runtime cluster %d: %w", id, err)
		}
		if name := strings.TrimSpace(cluster.Name); name != "" {
			names[name] = struct{}{}
		}
	}
	return names, nil
}

// ValidateRuntimeConstraints checks name immutability, name uniqueness,
// socket address uniqueness, and strict published Cluster references before
// preview or validation completes.
func (s *ListenerDraftStore) ValidateRuntimeConstraints(ctx context.Context, draftID string, compiled schema.CompiledListener) error {
	sourceName := ""
	if draftID != "" {
		draft, err := s.GetDraft(ctx, draftID)
		if err != nil {
			return err
		}
		sourceName = draft.SourceName
	}
	ctx = routeBindingContext(ctx)
	listeners, err := s.runtimeListeners(ctx)
	if err != nil {
		return err
	}
	clusterNames, err := s.runtimeClusterNames(ctx)
	if err != nil {
		return err
	}
	issues := collectListenerRuntimeIssues(sourceName, compiled.Listener, listeners, clusterNames)
	if len(issues) > 0 {
		return schema.ValidationErrors(issues)
	}
	return nil
}

func collectListenerRuntimeIssues(sourceName string, target legacyconfig.Listener, listeners []listenerRuntimeEntry, clusterNames map[string]struct{}) []schema.ValidationIssue {
	var issues []schema.ValidationIssue
	if sourceName != "" && target.Name != sourceName {
		issues = append(issues, schema.ValidationIssue{
			Path:    "metadata.name",
			Code:    "immutable",
			Message: fmt.Sprintf("published listener %q cannot be renamed", sourceName),
		})
	}
	issues = append(issues, checkListenerPeerIssues(sourceName, target, listeners)...)
	issues = append(issues, checkListenerClusterIssues(target, clusterNames)...)
	return issues
}

func checkListenerPeerIssues(sourceName string, target legacyconfig.Listener, listeners []listenerRuntimeEntry) []schema.ValidationIssue {
	var issues []schema.ValidationIssue
	targetName := strings.TrimSpace(target.Name)
	targetAddr := listenerSocketKey(target)
	nameDuplicated := false
	addrDuplicated := false
	for _, entry := range listeners {
		if sourceName != "" && entry.keyName == sourceName {
			continue
		}
		if !nameDuplicated && (entry.keyName == targetName || strings.TrimSpace(entry.listener.Name) == targetName) {
			nameDuplicated = true
			issues = append(issues, schema.ValidationIssue{
				Path:    "metadata.name",
				Code:    "duplicate",
				Message: "runtime listener name already exists",
			})
		}
		if !addrDuplicated && targetAddr != "" && listenerSocketKey(entry.listener) == targetAddr {
			addrDuplicated = true
			issues = append(issues, schema.ValidationIssue{
				Path:    "spec.address",
				Code:    "duplicate",
				Message: fmt.Sprintf("runtime listener socket address %q is already in use by listener %q", targetAddr, entry.keyName),
			})
		}
	}
	return issues
}

func checkListenerClusterIssues(target legacyconfig.Listener, clusterNames map[string]struct{}) []schema.ValidationIssue {
	var issues []schema.ValidationIssue
	for index, route := range target.RouteConfig.Routes {
		clusterName := strings.TrimSpace(route.Route.Cluster)
		if _, exists := clusterNames[clusterName]; !exists {
			issues = append(issues, schema.ValidationIssue{
				Path:    fmt.Sprintf("spec.routes[%d].route.cluster", index),
				Code:    "not_found",
				Message: fmt.Sprintf("referenced runtime cluster %q is not published", clusterName),
			})
		}
	}
	return issues
}

func (s *ListenerDraftStore) Publish(ctx context.Context, id string, expectedRevision int64) (ListenerPublishResult, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	return s.publish(ctx, draft, draft.Object, expectedRevision, false)
}

func (s *ListenerDraftStore) publish(ctx context.Context, draft ListenerDraft, object schema.AdminObject, expectedRevision int64, restoreMissing bool) (ListenerPublishResult, error) {
	if expectedRevision <= 0 {
		return ListenerPublishResult{}, errors.New("positive expectedRevision is required")
	}
	if draft.Revision != expectedRevision {
		return ListenerPublishResult{}, fmt.Errorf("%w: draft revision changed", ErrListenerPublishConflict)
	}
	registry, err := schema.NewBuiltinRegistry()
	if err != nil {
		return ListenerPublishResult{}, err
	}
	compiled, err := schema.CompileAdminListener(registry, object)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	ctx = routeBindingContext(ctx)
	generation, generationRevision, err := s.readNumber(ctx, s.lifecycleKey())
	if err != nil {
		return ListenerPublishResult{}, err
	}
	listeners, err := s.runtimeListeners(ctx)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	clusterNames, err := s.runtimeClusterNames(ctx)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	source, err := checkListenerPublishGuards(draft, compiled.Listener, listeners, clusterNames, restoreMissing)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	return s.commitPublish(ctx, draft, compiled, source, generation, generationRevision, expectedRevision)
}

func checkListenerPublishGuards(draft ListenerDraft, target legacyconfig.Listener, listeners []listenerRuntimeEntry, clusterNames map[string]struct{}, restoreMissing bool) (*listenerRuntimeEntry, error) {
	if draft.SourceName != "" && target.Name != draft.SourceName {
		return nil, fmt.Errorf("%w: %q -> %q", ErrListenerNameImmutable, draft.SourceName, target.Name)
	}
	source, err := checkListenerPeerConflicts(draft.SourceName, target, listeners)
	if err != nil {
		return nil, err
	}
	if err := checkListenerSourceState(draft, source, restoreMissing); err != nil {
		return nil, err
	}
	if err := checkListenerClusterRefs(target, clusterNames); err != nil {
		return nil, err
	}
	return source, nil
}

func checkListenerPeerConflicts(sourceName string, target legacyconfig.Listener, listeners []listenerRuntimeEntry) (*listenerRuntimeEntry, error) {
	var source *listenerRuntimeEntry
	targetName := strings.TrimSpace(target.Name)
	targetAddr := listenerSocketKey(target)
	for i := range listeners {
		entry := &listeners[i]
		if sourceName != "" && entry.keyName == sourceName {
			source = entry
			continue
		}
		if entry.keyName == targetName || strings.TrimSpace(entry.listener.Name) == targetName {
			return nil, fmt.Errorf("%w: %q", ErrListenerNameConflict, targetName)
		}
		if targetAddr != "" && listenerSocketKey(entry.listener) == targetAddr {
			return nil, fmt.Errorf("%w: %q", ErrListenerAddressConflict, targetAddr)
		}
	}
	return source, nil
}

func checkListenerSourceState(draft ListenerDraft, source *listenerRuntimeEntry, restoreMissing bool) error {
	if draft.SourceName == "" {
		return nil
	}
	if source == nil && !restoreMissing {
		return fmt.Errorf("%w: source listener %q was removed", ErrListenerPublishConflict, draft.SourceName)
	}
	if source != nil && draft.sourceDigest != "" && listenerRuntimeDigest(source.listener) != draft.sourceDigest {
		return fmt.Errorf("%w: source listener %q changed", ErrListenerPublishConflict, draft.SourceName)
	}
	return nil
}

func checkListenerClusterRefs(target legacyconfig.Listener, clusterNames map[string]struct{}) error {
	for _, route := range target.RouteConfig.Routes {
		clusterName := strings.TrimSpace(route.Route.Cluster)
		if _, exists := clusterNames[clusterName]; !exists {
			return fmt.Errorf("%w: %q", ErrListenerClusterNotFound, clusterName)
		}
	}
	return nil
}

func (s *ListenerDraftStore) commitPublish(ctx context.Context, draft ListenerDraft, compiled schema.CompiledListener, source *listenerRuntimeEntry, generation, generationRevision, expectedRevision int64) (ListenerPublishResult, error) {
	runtimeName := compiled.Listener.Name
	runtimeYAML, err := yaml.Marshal(compiled.Listener)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	historyRevision := generation + 1
	historyEntry := ListenerHistoryEntry{
		Revision:    historyRevision,
		PublishedAt: time.Now().UTC(),
		RuntimeName: runtimeName,
		Object:      compiled.Source,
	}
	historyValue, err := json.Marshal(historyEntry)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	draftRecord := listenerDraftRecord{
		Object:       compiled.Source,
		SourceName:   runtimeName,
		SourceDigest: listenerRuntimeDigest(compiled.Listener),
	}
	draftValue, err := json.Marshal(draftRecord)
	if err != nil {
		return ListenerPublishResult{}, err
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
		return ListenerPublishResult{}, fmt.Errorf("publish listener: %w", err)
	}
	if !response.Succeeded {
		return ListenerPublishResult{}, fmt.Errorf("%w: draft, runtime listener, or cluster changed", ErrListenerPublishConflict)
	}
	return ListenerPublishResult{
		ID:                draft.ID,
		RuntimeName:       runtimeName,
		DraftRevision:     response.Header.Revision,
		PublishedRevision: response.Header.Revision,
		HistoryRevision:   historyRevision,
	}, nil
}

func (s *ListenerDraftStore) History(ctx context.Context, id string) ([]ListenerHistoryEntry, error) {
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return nil, err
	}
	if draft.SourceName == "" {
		return []ListenerHistoryEntry{}, nil
	}
	response, err := s.kv.Get(routeBindingContext(ctx), s.historyPrefix(draft.SourceName), clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("list listener history: %w", err)
	}
	entries := make([]ListenerHistoryEntry, 0, len(response.Kvs))
	for _, kv := range response.Kvs {
		var entry ListenerHistoryEntry
		if err := json.Unmarshal(kv.Value, &entry); err != nil {
			return nil, fmt.Errorf("decode listener history: %w", err)
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Revision < entries[j].Revision })
	return entries, nil
}

func (s *ListenerDraftStore) Rollback(ctx context.Context, id string, historyRevision, expectedDraftRevision int64) (ListenerPublishResult, error) {
	if historyRevision <= 0 {
		return ListenerPublishResult{}, errors.New("positive history revision is required")
	}
	draft, err := s.GetDraft(ctx, id)
	if err != nil {
		return ListenerPublishResult{}, err
	}
	if draft.SourceName == "" {
		return ListenerPublishResult{}, errors.New("listener history revision not found")
	}
	response, err := s.kv.Get(routeBindingContext(ctx), s.historyKey(draft.SourceName, historyRevision))
	if err != nil {
		return ListenerPublishResult{}, fmt.Errorf("get listener history: %w", err)
	}
	if len(response.Kvs) == 0 {
		return ListenerPublishResult{}, errors.New("listener history revision not found")
	}
	var entry ListenerHistoryEntry
	if err := json.Unmarshal(response.Kvs[0].Value, &entry); err != nil {
		return ListenerPublishResult{}, fmt.Errorf("decode listener history: %w", err)
	}
	if entry.Revision != historyRevision || entry.RuntimeName != draft.SourceName {
		return ListenerPublishResult{}, fmt.Errorf("%w: history does not match draft source", ErrListenerPublishConflict)
	}
	return s.publish(ctx, draft, entry.Object, expectedDraftRevision, true)
}

func (s *ListenerDraftStore) DeleteDraft(ctx context.Context, id string, expectedRevision int64) error {
	if !validListenerDraftID(id) || expectedRevision <= 0 {
		return errors.New("valid draft id and positive expectedRevision are required")
	}
	response, err := s.kv.Txn(routeBindingContext(ctx)).
		If(compareRevision(s.draftKey(id), expectedRevision)).
		Then(clientv3.OpDelete(s.draftKey(id))).
		Commit()
	if err != nil {
		return fmt.Errorf("delete listener draft: %w", err)
	}
	if !response.Succeeded {
		return fmt.Errorf("%w: draft revision changed", ErrListenerDraftConflict)
	}
	return nil
}
