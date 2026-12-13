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

package schema

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

import (
	"google.golang.org/protobuf/types/known/structpb"

	"gopkg.in/yaml.v3"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/common/copyutil"
)

// PluginGroupFilter represents one HTTP filter entry in a reusable PluginGroup
// that can be picked directly into a Listener's httpFilters chain.
type PluginGroupFilter struct {
	Name   string `yaml:"name" json:"name"`
	Config any    `yaml:"config,omitempty" json:"config,omitempty"`
}

// PluginGroup is the canonical persisted representation of an AdminPluginGroup.
type PluginGroup struct {
	Name        string              `yaml:"name" json:"name"`
	Description string              `yaml:"description,omitempty" json:"description,omitempty"`
	HTTPFilters []PluginGroupFilter `yaml:"http_filters" json:"http_filters"`
}

// BuiltinHTTPFilterOption describes one built-in HTTP filter offered as an
// Admin UI suggestion, including any optional Go build tag required by the
// target Pixiu gateway binary to register the filter.
type BuiltinHTTPFilterOption struct {
	Name             string `yaml:"name" json:"name"`
	RequiresBuildTag string `yaml:"requiresBuildTag,omitempty" json:"requiresBuildTag,omitempty"`
}

// builtinHTTPFilterCatalog mirrors the HTTP filters that implement and register
// filter.HttpFilterPlugin under pkg/filter/ so Admin UI suggestions never
// advertise unimplemented constants. Keeping this list explicit avoids linking
// the full data-plane filter runtime (and build-tagged wasm packages) into
// cmd/admin and pkg/config/schema.
var builtinHTTPFilterCatalog = []BuiltinHTTPFilterOption{
	{Name: constant.HTTPProxyFilter},
	{Name: constant.HTTPDubboProxyFilter},
	{Name: constant.HTTPDirectDubboProxyFilter},
	{Name: constant.HTTPApiConfigFilter},
	{Name: constant.HTTPGrpcProxyFilter},
	{Name: constant.HTTPOpenAPIFilter},
	{Name: constant.HTTPCorsFilter},
	{Name: constant.HTTPRateLimitFilter},
	{Name: constant.HTTPCircuitBreakerFilter},
	{Name: constant.HTTPAuthOPAFilter},
	{Name: constant.HTTPAuthJwtFilter},
	{Name: constant.HTTPAuthSamlFilter},
	{Name: constant.HTTPMCPAuthFilter},
	{Name: constant.HTTPAuthorityFilter},
	{Name: constant.HTTPCsrfFilter},
	{Name: constant.HTTPHeaderFilter},
	{Name: constant.HTTPHostFilter},
	{Name: constant.HTTPProxyRewriteFilter},
	{Name: constant.HTTPLoadBalanceFilter},
	{Name: constant.HTTPTrafficFilter},
	{Name: constant.HTTPFailInjectFilter},
	{Name: constant.HTTPEventFilter},
	{Name: constant.HTTPAccessLogFilter},
	{Name: constant.HTTPMetricFilter},
	{Name: constant.HTTPPrometheusMetricFilter},
	{Name: constant.TracingFilter},
	// Registered via pkg/pluginregistry/proxywasm_register.go (//go:build wasm).
	{Name: constant.HTTPWasmFilter, RequiresBuildTag: "wasm"},
	{Name: constant.LLMProxyFilter},
	{Name: constant.LLMTokenizerFilter},
	{Name: constant.AIKVCacheFilter},
	{Name: constant.MCPServerFilter},
}

// BuiltinHTTPFilterCatalog returns a defensive copy of Pixiu's built-in HTTP
// filter catalog including optional gateway build tag requirements.
func BuiltinHTTPFilterCatalog() []BuiltinHTTPFilterOption {
	result := make([]BuiltinHTTPFilterOption, len(builtinHTTPFilterCatalog))
	copy(result, builtinHTTPFilterCatalog)
	return result
}

// BuiltinHTTPFilterNames returns a defensive copy of Pixiu's built-in HTTP
// filter names offered as UI suggestions for PluginGroup and Listener editors.
func BuiltinHTTPFilterNames() []string {
	result := make([]string, len(builtinHTTPFilterCatalog))
	for i, entry := range builtinHTTPFilterCatalog {
		result[i] = entry.Name
	}
	return result
}

func builtinHTTPFilterSuggestions() []any {
	suggestions := make([]any, len(builtinHTTPFilterCatalog))
	for i, entry := range builtinHTTPFilterCatalog {
		suggestions[i] = entry.Name
	}
	return suggestions
}

func builtinHTTPFilterBuildTags() map[string]any {
	tags := make(map[string]any)
	for _, entry := range builtinHTTPFilterCatalog {
		if entry.RequiresBuildTag != "" {
			tags[entry.Name] = entry.RequiresBuildTag
		}
	}
	return tags
}

func adminPluginGroupSchema() ObjectSchema {
	return ObjectSchema{
		Kind:        KindAdminPluginGroup,
		Description: "Reusable HTTP filter catalog group whose plugins can be picked into gateway Listeners",
		Fields: map[string]*FieldSchema{
			"description": {
				Type:        FieldTypeString,
				Description: "Optional summary of when to pick this plugin group",
				UI:          UIHints{Component: "text", Group: "identity", Order: 10, Placeholder: "CORS, rate limiting, and OPA authorization chain"},
			},
			"httpFilters": {
				Type:        FieldTypeArray,
				Required:    true,
				Default:     []any{},
				Description: "Ordered HTTP filters that Listeners can pick individually or as a whole group",
				Items: &FieldSchema{
					Type: FieldTypeObject,
					Properties: map[string]*FieldSchema{
						"name": {
							Type:        FieldTypeString,
							Required:    true,
							Description: "HTTP filter plugin name (built-in or custom; filters listed in ui.options.requiresBuildTags require matching gateway build tags)",
							UI: UIHints{
								Component:   "text",
								Order:       10,
								Placeholder: constant.HTTPCorsFilter,
								Options: map[string]any{
									"suggestions":       builtinHTTPFilterSuggestions(),
									"requiresBuildTags": builtinHTTPFilterBuildTags(),
								},
							},
						},
						"config": {
							Type:         FieldTypeObject,
							AllowUnknown: true,
							UI:           UIHints{Component: "yaml", Order: 20, Advanced: true},
						},
					},
				},
				UI: UIHints{Group: "httpFilters", Order: 20},
			},
		},
	}
}

func validateAdminPluginGroup(object AdminObject) []ValidationIssue {
	var issues []ValidationIssue
	issues = append(issues, validateAdminPluginGroupName(object.Metadata.Name)...)
	issues = append(issues, validateAdminPluginGroupFilters(object.Spec["httpFilters"])...)
	return issues
}

func validateAdminPluginGroupName(name string) []ValidationIssue {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil // validateEnvelope already reports missing metadata.name.
	}
	if strings.Contains(name, "/") {
		return []ValidationIssue{issue("metadata.name", "invalid", "plugin group name must not contain '/'")}
	}
	if trimmed != name {
		return []ValidationIssue{issue("metadata.name", "invalid", "plugin group name must not have leading or trailing whitespace")}
	}
	return nil
}

func validateAdminPluginGroupFilters(raw any) []ValidationIssue {
	filters, ok := raw.([]any)
	if !ok {
		return nil
	}
	if len(filters) == 0 {
		return []ValidationIssue{issue("spec.httpFilters", "min_items", "at least one http filter is required")}
	}
	var issues []ValidationIssue
	for index, item := range filters {
		issues = append(issues, validateAdminPluginGroupFilter(index, item)...)
	}
	return issues
}

func validateAdminPluginGroupFilter(index int, item any) []ValidationIssue {
	filterItem, ok := item.(map[string]any)
	if !ok {
		return nil
	}
	var issues []ValidationIssue
	if name, ok := filterItem["name"].(string); ok && strings.TrimSpace(name) == "" {
		path := fmt.Sprintf("spec.httpFilters[%d].name", index)
		issues = append(issues, issue(path, "required", "filter name is required"))
	}
	cfg, exists := filterItem["config"]
	if !exists || cfg == nil {
		return issues
	}
	cfgMap, ok := cfg.(map[string]any)
	if !ok {
		return issues // schema type validation already reports non-object configs.
	}
	if _, err := structpb.NewStruct(cfgMap); err != nil {
		path := fmt.Sprintf("spec.httpFilters[%d].config", index)
		issues = append(issues, issue(path, "invalid", fmt.Sprintf("filter config is not xDS struct compatible: %v", err)))
	}
	return issues
}

// AdminPluginGroupFromPersisted converts a stored PluginGroup into the
// schema-backed AdminObject shape. Invalid stored values remain representable
// as drafts; compilation validates them.
func AdminPluginGroupFromPersisted(group PluginGroup) AdminObject {
	httpFilters := make([]any, 0, len(group.HTTPFilters))
	for _, filter := range group.HTTPFilters {
		filterMap := map[string]any{
			"name": filter.Name,
		}
		if filter.Config != nil {
			filterMap["config"] = copyutil.CloneJSONLike(filter.Config)
		}
		httpFilters = append(httpFilters, filterMap)
	}
	spec := map[string]any{
		"httpFilters": httpFilters,
	}
	if group.Description != "" {
		spec["description"] = group.Description
	}
	return AdminObject{
		Kind:     KindAdminPluginGroup,
		Metadata: ObjectMetadata{Name: group.Name},
		Spec:     spec,
	}
}

// DecodePluginGroupYAML decodes a single persisted PluginGroup YAML document
// into AdminPluginGroup form data. Unknown fields fail instead of being dropped.
func DecodePluginGroupYAML(data []byte) (AdminObject, error) {
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	var group PluginGroup
	if err := decoder.Decode(&group); err != nil {
		return AdminObject{}, fmt.Errorf("decode PluginGroup YAML: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return AdminObject{}, errors.New("PluginGroup YAML must contain one document")
		}
		return AdminObject{}, fmt.Errorf("decode PluginGroup YAML: %w", err)
	}
	return AdminPluginGroupFromPersisted(group), nil
}

// CompiledPluginGroup is a validated AdminPluginGroup object and its persisted
// PluginGroup YAML representation.
type CompiledPluginGroup struct {
	Source AdminObject
	Group  PluginGroup
}

func CompileAdminPluginGroup(registry *Registry, object AdminObject) (CompiledPluginGroup, error) {
	if registry == nil {
		return CompiledPluginGroup{}, errors.New("admin object schema registry is nil")
	}
	normalized, err := registry.Normalize(object)
	if err != nil {
		return CompiledPluginGroup{}, err
	}
	if normalized.Kind != KindAdminPluginGroup {
		return CompiledPluginGroup{}, fmt.Errorf("cannot compile kind %q", normalized.Kind)
	}

	group := buildPersistedPluginGroup(normalized)
	return CompiledPluginGroup{
		Source: AdminPluginGroupFromPersisted(group),
		Group:  group,
	}, nil
}

func buildPersistedPluginGroup(normalized AdminObject) PluginGroup {
	group := PluginGroup{
		Name: strings.TrimSpace(normalized.Metadata.Name),
	}
	if desc, ok := normalized.Spec["description"].(string); ok {
		group.Description = strings.TrimSpace(desc)
	}
	rawFilters := normalized.Spec["httpFilters"].([]any)
	group.HTTPFilters = make([]PluginGroupFilter, 0, len(rawFilters))
	for _, item := range rawFilters {
		entry := item.(map[string]any)
		filter := PluginGroupFilter{
			Name: strings.TrimSpace(entry["name"].(string)),
		}
		if cfg, exists := entry["config"]; exists && cfg != nil {
			filter.Config = copyutil.CloneJSONLike(cfg)
		}
		group.HTTPFilters = append(group.HTTPFilters, filter)
	}
	return group
}

// PreviewYAML renders the persisted PluginGroup YAML stored in etcd.
func (c CompiledPluginGroup) PreviewYAML() ([]byte, error) {
	return yaml.Marshal(c.Group)
}
