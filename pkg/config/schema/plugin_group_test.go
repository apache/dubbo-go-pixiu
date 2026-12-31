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
	"testing"
	"time"
)

import (
	"github.com/stretchr/testify/require"

	"gopkg.in/yaml.v3"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
)

func validAdminPluginGroup() AdminObject {
	return AdminObject{
		Kind:     KindAdminPluginGroup,
		Metadata: ObjectMetadata{Name: "standard-security"},
		Spec: map[string]any{
			"description": "CORS, rate limiting, and OPA authorization",
			"httpFilters": []any{
				map[string]any{
					"name": constant.HTTPCorsFilter,
					"config": map[string]any{
						"allow_origin": []any{"*"},
					},
				},
				map[string]any{
					"name": constant.HTTPRateLimitFilter,
				},
			},
		},
	}
}

func TestAdminPluginGroupSchemaAndCompile(t *testing.T) {
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	definition, ok := registry.Lookup(KindAdminPluginGroup)
	require.True(t, ok)

	require.False(t, definition.Fields["httpFilters"].Required)
	suggestions, ok := definition.Fields["httpFilters"].Items.Properties["name"].UI.Options["suggestions"].([]any)
	require.True(t, ok)
	require.Contains(t, suggestions, constant.HTTPCorsFilter)
	require.Contains(t, suggestions, constant.HTTPRateLimitFilter)
	require.Contains(t, suggestions, constant.HTTPAuthOPAFilter)
	require.Contains(t, suggestions, constant.HTTPProxyFilter)
	require.Contains(t, suggestions, constant.HTTPOpenAPIFilter)
	require.NotContains(t, suggestions, constant.HTTPResponseFilter)
	require.NotContains(t, suggestions, constant.HTTPTimeoutFilter)
	require.NotContains(t, suggestions, constant.HTTPCircuitBreakerFilter)
	require.NotContains(t, suggestions, constant.HTTPEventFilter)
	builtinCatalog := BuiltinHTTPFilterCatalog()
	require.Equal(t, len(builtinCatalog), len(suggestions))
	seenNames := make(map[string]struct{}, len(builtinCatalog))
	for i, entry := range builtinCatalog {
		require.NotContains(t, seenNames, entry.Name, "duplicate built-in HTTP filter name %q", entry.Name)
		seenNames[entry.Name] = struct{}{}
		require.Equal(t, entry.Name, suggestions[i])
		if entry.Name == constant.HTTPWasmFilter {
			require.Equal(t, "wasm", entry.RequiresBuildTag)
		} else {
			require.Empty(t, entry.RequiresBuildTag)
		}
	}

	buildTags, ok := definition.Fields["httpFilters"].Items.Properties["name"].UI.Options["requiresBuildTags"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, map[string]any{constant.HTTPWasmFilter: "wasm"}, buildTags)

	// Mutating a looked-up schema or returned catalog must not mutate the registry.
	suggestions[0] = "mutated"
	buildTags[constant.HTTPWasmFilter] = "mutated"
	builtinCatalog[0].Name = "mutated"
	unchanged, ok := registry.Lookup(KindAdminPluginGroup)
	require.True(t, ok)
	require.Equal(t, constant.HTTPProxyFilter, unchanged.Fields["httpFilters"].Items.Properties["name"].UI.Options["suggestions"].([]any)[0])
	require.Equal(t, "wasm", unchanged.Fields["httpFilters"].Items.Properties["name"].UI.Options["requiresBuildTags"].(map[string]any)[constant.HTTPWasmFilter])
	require.Equal(t, constant.HTTPProxyFilter, BuiltinHTTPFilterCatalog()[0].Name)

	input := validAdminPluginGroup()
	compiled, err := CompileAdminPluginGroup(registry, input)
	require.NoError(t, err)
	require.Equal(t, "standard-security", compiled.Group.Name)
	require.Equal(t, "CORS, rate limiting, and OPA authorization", compiled.Group.Description)
	require.Len(t, compiled.Group.HTTPFilters, 2)
	require.Equal(t, constant.HTTPCorsFilter, compiled.Group.HTTPFilters[0].Name)
	require.Equal(t, map[string]any{"allow_origin": []any{"*"}}, compiled.Group.HTTPFilters[0].Config)
	require.Nil(t, compiled.Group.HTTPFilters[1].Config)

	// Custom filter names are allowed alongside built-in suggestions.
	custom := validAdminPluginGroup()
	custom.Spec["httpFilters"] = []any{map[string]any{"name": "dgp.custom.myfilter", "config": map[string]any{"enabled": true}}}
	compiledCustom, err := CompileAdminPluginGroup(registry, custom)
	require.NoError(t, err)
	require.Equal(t, "dgp.custom.myfilter", compiledCustom.Group.HTTPFilters[0].Name)

	preview, err := compiled.PreviewYAML()
	require.NoError(t, err)
	require.Contains(t, string(preview), "http_filters:")
	var decoded PluginGroup
	require.NoError(t, yaml.Unmarshal(preview, &decoded))
	require.Equal(t, compiled.Group, decoded)
}

func TestAdminPluginGroupValidationPaths(t *testing.T) {
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	cases := []struct {
		name string
		edit func(*AdminObject)
		path string
		code string
	}{
		{"empty name", func(o *AdminObject) { o.Metadata.Name = "  " }, "metadata.name", "required"},
		{"slash in name", func(o *AdminObject) { o.Metadata.Name = "sec/default" }, "metadata.name", "invalid"},
		{"padded name", func(o *AdminObject) { o.Metadata.Name = " standard-security " }, "metadata.name", "invalid"},
		{"empty filters", func(o *AdminObject) { o.Spec["httpFilters"] = []any{} }, "spec.httpFilters", "min_items"},
		{"missing filters defaults empty", func(o *AdminObject) { delete(o.Spec, "httpFilters") }, "spec.httpFilters", "min_items"},
		{"blank filter name", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["name"] = " \t "
		}, "spec.httpFilters[0].name", "required"},
		{"padded filter name", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["name"] = " " + constant.HTTPCorsFilter + " "
		}, "spec.httpFilters[0].name", "invalid"},
		{"non-object filter config", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["config"] = "invalid"
		}, "spec.httpFilters[0].config", "type"},
		{"non-structpb filter config", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["config"] = map[string]any{"at": time.Now()}
		}, "spec.httpFilters[0].config", "invalid"},
		{"unknown spec field", func(o *AdminObject) { o.Spec["externalLookupName"] = "legacy" }, "spec.externalLookupName", "unknown"},
		{"unknown filter field", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["priority"] = 100
		}, "spec.httpFilters[0].priority", "unknown"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			object := validAdminPluginGroup()
			tc.edit(&object)
			_, err := CompileAdminPluginGroup(registry, object)
			var issues ValidationErrors
			require.True(t, errors.As(err, &issues), "expected field-level validation error: %v", err)
			require.NotEmpty(t, findIssueMessage(issues, tc.path, tc.code), "expected message at %s (%s): %+v", tc.path, tc.code, issues)
		})
	}
}

func TestAdminPluginGroupYAMLCompatibility(t *testing.T) {
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	input := []byte(`name: standard-security
description: Default gateway policy bundle
http_filters:
  - name: dgp.filter.http.cors
    config:
      allow_origin:
        - "*"
  - name: dgp.filter.http.ratelimit
`)
	object, err := DecodePluginGroupYAML(input)
	require.NoError(t, err)
	compiled, err := CompileAdminPluginGroup(registry, object)
	require.NoError(t, err)

	var original PluginGroup
	require.NoError(t, yaml.Unmarshal(input, &original))
	require.Equal(t, original, compiled.Group)

	preview, err := compiled.PreviewYAML()
	require.NoError(t, err)
	previewObject, err := DecodePluginGroupYAML(preview)
	require.NoError(t, err)
	require.Equal(t, object, previewObject)
	require.Equal(t, compiled.Source, previewObject)

	_, err = DecodePluginGroupYAML(append(input, []byte("unexpected: true\n")...))
	require.ErrorContains(t, err, "unexpected")
	_, err = DecodePluginGroupYAML([]byte("name: one\n---\nname: two\n"))
	require.ErrorContains(t, err, "one document")
	_, err = DecodePluginGroupYAML([]byte("name: one\n---\nname: ["))
	require.ErrorContains(t, err, "decode PluginGroup YAML")
}

func TestCompileAdminPluginGroupRejectsInvalidCall(t *testing.T) {
	_, err := CompileAdminPluginGroup(nil, validAdminPluginGroup())
	require.ErrorContains(t, err, "registry is nil")
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	_, err = CompileAdminPluginGroup(registry, validAdminCluster())
	require.ErrorContains(t, err, `cannot compile kind "AdminCluster"`)
}
