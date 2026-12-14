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

// BuiltinHTTPFilterOption describes one built-in HTTP filter offered as an
// Admin UI suggestion, including any optional Go build tag required by the
// target Pixiu gateway binary to register the filter.
type BuiltinHTTPFilterOption struct {
	Name             string `yaml:"name" json:"name"`
	RequiresBuildTag string `yaml:"requiresBuildTag,omitempty" json:"requiresBuildTag,omitempty"`
}

// builtinHTTPFilterCatalog mirrors the HTTP filters registered by
// pkg/pluginregistry/ (guarded by pkg/pluginregistry/builtin_catalog_test.go)
// so Admin UI suggestions only advertise filters actually linked into cmd/pixiu.
// Keeping this list explicit avoids linking the full data-plane filter runtime
// (and build-tagged wasm packages) into cmd/admin and pkg/config/schema.
var builtinHTTPFilterCatalog = []BuiltinHTTPFilterOption{
	{Name: constant.HTTPProxyFilter},
	{Name: constant.HTTPDubboProxyFilter},
	{Name: constant.HTTPDirectDubboProxyFilter},
	{Name: constant.HTTPApiConfigFilter},
	{Name: constant.HTTPGrpcProxyFilter},
	{Name: constant.HTTPOpenAPIFilter},
	{Name: constant.HTTPCorsFilter},
	{Name: constant.HTTPRateLimitFilter},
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

func adminHTTPFilterItemSchema(placeholder string) *FieldSchema {
	return &FieldSchema{
		Type: FieldTypeObject,
		Properties: map[string]*FieldSchema{
			"name": {
				Type:        FieldTypeString,
				Required:    true,
				Description: "HTTP filter plugin name (built-in or custom; filters listed in ui.options.requiresBuildTags require matching gateway build tags)",
				UI: UIHints{
					Component:   "text",
					Order:       10,
					Placeholder: placeholder,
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
	}
}

func validateAdminObjectName(name, label string) []ValidationIssue {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil // validateEnvelope already reports missing metadata.name.
	}
	if strings.Contains(name, "/") {
		return []ValidationIssue{issue("metadata.name", "invalid", fmt.Sprintf("%s name must not contain '/'", label))}
	}
	if trimmed != name {
		return []ValidationIssue{issue("metadata.name", "invalid", fmt.Sprintf("%s name must not have leading or trailing whitespace", label))}
	}
	return nil
}

func validateAdminHTTPFilters(raw any, requireNonEmpty bool) []ValidationIssue {
	filters, ok := raw.([]any)
	if !ok {
		return nil
	}
	if requireNonEmpty && len(filters) == 0 {
		return []ValidationIssue{issue("spec.httpFilters", "min_items", "at least one http filter is required")}
	}
	var issues []ValidationIssue
	for index, item := range filters {
		issues = append(issues, validateAdminHTTPFilter(index, item)...)
	}
	return issues
}

func validateAdminHTTPFilter(index int, item any) []ValidationIssue {
	filterItem, ok := item.(map[string]any)
	if !ok {
		return nil
	}
	var issues []ValidationIssue
	if name, ok := filterItem["name"].(string); ok {
		trimmed := strings.TrimSpace(name)
		path := fmt.Sprintf("spec.httpFilters[%d].name", index)
		switch {
		case trimmed == "":
			issues = append(issues, issue(path, "required", "filter name is required"))
		case trimmed != name:
			issues = append(issues, issue(path, "invalid", "filter name must not have leading or trailing whitespace"))
		}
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

func httpFilterToSpecMap(name string, cfg any) map[string]any {
	filterMap := map[string]any{
		"name": name,
	}
	if cfg != nil {
		filterMap["config"] = copyutil.CloneJSONLike(cfg)
	}
	return filterMap
}

func decodeSingleDocumentYAML[T any](data []byte, label string) (T, error) {
	var target T
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&target); err != nil {
		return target, fmt.Errorf("decode %s: %w", label, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return target, fmt.Errorf("%s must contain one document", label)
		}
		return target, fmt.Errorf("decode %s: %w", label, err)
	}
	return target, nil
}

func normalizeAdminObject(registry *Registry, object AdminObject, expectedKind string) (AdminObject, error) {
	if registry == nil {
		return AdminObject{}, errors.New("admin object schema registry is nil")
	}
	normalized, err := registry.Normalize(object)
	if err != nil {
		return AdminObject{}, err
	}
	if normalized.Kind != expectedKind {
		return AdminObject{}, fmt.Errorf("cannot compile kind %q", normalized.Kind)
	}
	return normalized, nil
}
