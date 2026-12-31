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
	legacyconfig "github.com/apache/dubbo-go-pixiu/pkg/config"
)

func validAdminListener() AdminObject {
	return AdminObject{
		Kind:     KindAdminListener,
		Metadata: ObjectMetadata{Name: "http-gateway"},
		Spec: map[string]any{
			"address": map[string]any{
				"address": "0.0.0.0",
				"port":    8888,
				"name":    "http",
			},
			"routes": []any{
				map[string]any{
					"match": map[string]any{"prefix": "/api/v1"},
					"route": map[string]any{
						"cluster":                     "user-provider",
						"clusterNotFoundResponseCode": 503,
					},
				},
			},
			"httpFilters": []any{
				map[string]any{
					"name": "dgp.filter.http.httpproxy",
				},
				map[string]any{
					"name": "dgp.filter.http.cors",
					"config": map[string]any{
						"allow_origin": []any{"*"},
					},
				},
			},
		},
	}
}

func TestAdminListenerSchemaAndCompile(t *testing.T) {
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	definition, ok := registry.Lookup(KindAdminListener)
	require.True(t, ok)
	require.Equal(t, float64(1), *definition.Fields["address"].Properties["port"].Minimum)
	require.Equal(t, float64(65535), *definition.Fields["address"].Properties["port"].Maximum)
	require.Nil(t, definition.Fields["routes"].Items.Properties["match"].Properties["prefix"].Default)
	filterNameField := definition.Fields["httpFilters"].Items.Properties["name"]
	require.Equal(t, constant.HTTPProxyFilter, filterNameField.UI.Placeholder)
	require.Contains(t, filterNameField.UI.Options["suggestions"], constant.HTTPProxyFilter)
	require.Equal(t, map[string]any{constant.HTTPWasmFilter: "wasm"}, filterNameField.UI.Options["requiresBuildTags"])
	*definition.Fields["address"].Properties["port"].Maximum = 10
	unchanged, ok := registry.Lookup(KindAdminListener)
	require.True(t, ok)
	require.Equal(t, float64(65535), *unchanged.Fields["address"].Properties["port"].Maximum)

	minimal := AdminObject{
		Kind:     KindAdminListener,
		Metadata: ObjectMetadata{Name: "minimal-http"},
		Spec: map[string]any{
			"address": map[string]any{"address": "127.0.0.1", "port": 8888},
		},
	}
	compiledMinimal, err := CompileAdminListener(registry, minimal)
	require.NoError(t, err)
	require.NotContains(t, minimal.Spec, "routes", "defaults must not mutate caller input")
	require.NotContains(t, minimal.Spec, "httpFilters", "defaults must not mutate caller input")
	require.Equal(t, []any{}, compiledMinimal.Source.Spec["routes"])
	require.Equal(t, []any{}, compiledMinimal.Source.Spec["httpFilters"])
	require.Equal(t, "minimal-http", compiledMinimal.Listener.Name)
	require.Equal(t, "127.0.0.1", compiledMinimal.Listener.Address.SocketAddress.Address)
	require.Equal(t, 8888, compiledMinimal.Listener.Address.SocketAddress.Port)
	require.Empty(t, compiledMinimal.Listener.RouteConfig.Routes)
	require.Empty(t, compiledMinimal.Listener.HTTPFilters)

	full := validAdminListener()
	compiled, err := CompileAdminListener(registry, full)
	require.NoError(t, err)
	require.Equal(t, "http-gateway", compiled.Listener.Name)
	require.Equal(t, "0.0.0.0", compiled.Listener.Address.SocketAddress.Address)
	require.Equal(t, 8888, compiled.Listener.Address.SocketAddress.Port)
	require.Equal(t, "http", compiled.Listener.Address.Name)
	require.Len(t, compiled.Listener.RouteConfig.Routes, 1)
	require.Equal(t, "/api/v1", compiled.Listener.RouteConfig.Routes[0].Match.Prefix)
	require.Equal(t, "user-provider", compiled.Listener.RouteConfig.Routes[0].Route.Cluster)
	require.Equal(t, 503, compiled.Listener.RouteConfig.Routes[0].Route.ClusterNotFoundResponseCode)
	require.Len(t, compiled.Listener.HTTPFilters, 2)
	require.Nil(t, compiled.Listener.HTTPFilters[0].Config)
	require.Equal(t, map[string]any{"allow_origin": []any{"*"}}, compiled.Listener.HTTPFilters[1].Config)

	preview, err := compiled.PreviewYAML()
	require.NoError(t, err)
	require.Contains(t, string(preview), "socket-address:")
	require.Contains(t, string(preview), "route_config:")
	require.Contains(t, string(preview), "http_filters:")
	var decoded legacyconfig.Listener
	require.NoError(t, yaml.Unmarshal(preview, &decoded))
	require.Equal(t, compiled.Listener, decoded)
}

func TestAdminListenerValidationPaths(t *testing.T) {
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	cases := []struct {
		name string
		edit func(*AdminObject)
		path string
		code string
	}{
		{"empty name", func(o *AdminObject) { o.Metadata.Name = "  " }, "metadata.name", "required"},
		{"slash in name", func(o *AdminObject) { o.Metadata.Name = "http/8888" }, "metadata.name", "invalid"},
		{"padded name", func(o *AdminObject) { o.Metadata.Name = " http-8888 " }, "metadata.name", "invalid"},
		{"missing address", func(o *AdminObject) { delete(o.Spec, "address") }, "spec.address", "required"},
		{"blank socket address", func(o *AdminObject) { o.Spec["address"].(map[string]any)["address"] = " \t " }, "spec.address.address", "required"},
		{"padded socket address", func(o *AdminObject) { o.Spec["address"].(map[string]any)["address"] = " 127.0.0.1 " }, "spec.address.address", "invalid"},
		{"socket address with port", func(o *AdminObject) { o.Spec["address"].(map[string]any)["address"] = "0.0.0.0:8080" }, "spec.address.address", "invalid"},
		{"socket address with bracketed ipv6 port", func(o *AdminObject) { o.Spec["address"].(map[string]any)["address"] = "[::1]:8080" }, "spec.address.address", "invalid"},
		{"socket address invalid chars", func(o *AdminObject) { o.Spec["address"].(map[string]any)["address"] = "not an ip!" }, "spec.address.address", "invalid"},
		{"socket address invalid ipv4 digits", func(o *AdminObject) { o.Spec["address"].(map[string]any)["address"] = "999.999.999.999" }, "spec.address.address", "invalid"},
		{"socket address invalid hostname hyphen", func(o *AdminObject) { o.Spec["address"].(map[string]any)["address"] = "-bad.host" }, "spec.address.address", "invalid"},
		{"padded address name", func(o *AdminObject) { o.Spec["address"].(map[string]any)["name"] = " http " }, "spec.address.name", "invalid"},
		{"port 0", func(o *AdminObject) { o.Spec["address"].(map[string]any)["port"] = 0 }, "spec.address.port", "minimum"},
		{"port 65536", func(o *AdminObject) { o.Spec["address"].(map[string]any)["port"] = 65536 }, "spec.address.port", "maximum"},
		{"float port", func(o *AdminObject) { o.Spec["address"].(map[string]any)["port"] = 8888.5 }, "spec.address.port", "type"},
		{"unknown spec field", func(o *AdminObject) { o.Spec["protocol"] = "HTTP" }, "spec.protocol", "unknown"},
		{"route missing prefix", func(o *AdminObject) {
			delete(o.Spec["routes"].([]any)[0].(map[string]any)["match"].(map[string]any), "prefix")
		}, "spec.routes[0].match.prefix", "required"},
		{"route prefix missing slash", func(o *AdminObject) {
			o.Spec["routes"].([]any)[0].(map[string]any)["match"].(map[string]any)["prefix"] = "api/v1"
		}, "spec.routes[0].match.prefix", "pattern"},
		{"route blank cluster", func(o *AdminObject) {
			o.Spec["routes"].([]any)[0].(map[string]any)["route"].(map[string]any)["cluster"] = "   "
		}, "spec.routes[0].route.cluster", "required"},
		{"route padded cluster", func(o *AdminObject) {
			o.Spec["routes"].([]any)[0].(map[string]any)["route"].(map[string]any)["cluster"] = " user-provider "
		}, "spec.routes[0].route.cluster", "invalid"},
		{"route status code low", func(o *AdminObject) {
			o.Spec["routes"].([]any)[0].(map[string]any)["route"].(map[string]any)["clusterNotFoundResponseCode"] = 99
		}, "spec.routes[0].route.clusterNotFoundResponseCode", "minimum"},
		{"route status code high", func(o *AdminObject) {
			o.Spec["routes"].([]any)[0].(map[string]any)["route"].(map[string]any)["clusterNotFoundResponseCode"] = 600
		}, "spec.routes[0].route.clusterNotFoundResponseCode", "maximum"},
		{"filter blank name", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["name"] = " "
		}, "spec.httpFilters[0].name", "required"},
		{"filter padded name", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["name"] = " dgp.filter.http.httpproxy "
		}, "spec.httpFilters[0].name", "invalid"},
		{"filter non-object config", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["config"] = "invalid"
		}, "spec.httpFilters[0].config", "type"},
		{"filter non-structpb config", func(o *AdminObject) {
			o.Spec["httpFilters"].([]any)[0].(map[string]any)["config"] = map[string]any{"timestamp": time.Now()}
		}, "spec.httpFilters[0].config", "invalid"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			object := validAdminListener()
			tc.edit(&object)
			_, err := CompileAdminListener(registry, object)
			var issues ValidationErrors
			require.True(t, errors.As(err, &issues), "expected field-level validation error: %v", err)
			require.NotEmpty(t, findIssueMessage(issues, tc.path, tc.code), "expected message at %s (%s): %+v", tc.path, tc.code, issues)
		})
	}

	// Valid IPv4, IPv6, and hostnames all compile cleanly.
	for _, validAddr := range []string{"0.0.0.0", "127.0.0.1", "::", "::1", "2001:db8::1", "localhost", "gateway-01.internal"} {
		t.Run("valid address "+validAddr, func(t *testing.T) {
			obj := validAdminListener()
			obj.Spec["address"].(map[string]any)["address"] = validAddr
			compiledAddr, compileErr := CompileAdminListener(registry, obj)
			require.NoError(t, compileErr)
			require.Equal(t, validAddr, compiledAddr.Listener.Address.SocketAddress.Address)
		})
	}

	// JSON requests decode numbers as float64.
	object := validAdminListener()
	object.Spec["address"].(map[string]any)["port"] = float64(8080)
	object.Spec["routes"].([]any)[0].(map[string]any)["route"].(map[string]any)["clusterNotFoundResponseCode"] = float64(505)
	compiled, err := CompileAdminListener(registry, object)
	require.NoError(t, err)
	require.Equal(t, 8080, compiled.Listener.Address.SocketAddress.Port)
	require.Equal(t, 505, compiled.Listener.RouteConfig.Routes[0].Route.ClusterNotFoundResponseCode)
}

func TestAdminListenerLegacyYAMLCompatibility(t *testing.T) {
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	input := []byte(`name: http-gateway
address:
  socket-address:
    address: 0.0.0.0
    port: 8888
  name: http
route_config:
  routes:
    - match:
        prefix: /api/v1
      route:
        cluster: user-provider
        cluster_not_found_response_code: 503
http_filters:
  - name: dgp.filter.http.httpproxy
    config:
  - name: dgp.filter.http.apiconfig
    config:
      api_meta_config:
        address: 127.0.0.1:2379
        api_config_path: /pixiu/config/api
`)
	object, err := decodeLegacyListenerYAML(input)
	require.NoError(t, err)
	compiled, err := CompileAdminListener(registry, object)
	require.NoError(t, err)

	var original legacyconfig.Listener
	require.NoError(t, yaml.Unmarshal(input, &original))
	require.Equal(t, original, compiled.Listener)

	preview, err := compiled.PreviewYAML()
	require.NoError(t, err)
	previewObject, err := decodeLegacyListenerYAML(preview)
	require.NoError(t, err)
	require.Equal(t, object, previewObject)
	require.Equal(t, compiled.Source, previewObject)

	// Invalid legacy status code stays representable as a draft, then fails compile.
	invalidLegacy, err := decodeLegacyListenerYAML([]byte(`name: bad-code
address:
  socket-address:
    address: 127.0.0.1
    port: 8888
route_config:
  routes:
    - match:
        prefix: /
      route:
        cluster: backend
        cluster_not_found_response_code: 99
`))
	require.NoError(t, err)
	_, err = CompileAdminListener(registry, invalidLegacy)
	var issues ValidationErrors
	require.ErrorAs(t, err, &issues)
	require.NotEmpty(t, findIssueMessage(issues, "spec.routes[0].route.clusterNotFoundResponseCode", "minimum"))

	_, err = decodeLegacyListenerYAML(append(input, []byte("unexpected: value\n")...))
	require.ErrorContains(t, err, "unexpected")
	_, err = decodeLegacyListenerYAML([]byte("name: one\n---\nname: two\n"))
	require.ErrorContains(t, err, "one document")
	_, err = decodeLegacyListenerYAML([]byte("name: one\n---\nname: ["))
	require.ErrorContains(t, err, "decode legacy Listener YAML")
}

func TestCompileAdminListenerRejectsInvalidCall(t *testing.T) {
	_, err := CompileAdminListener(nil, validAdminListener())
	require.ErrorContains(t, err, "registry is nil")
	registry, err := NewBuiltinRegistry()
	require.NoError(t, err)
	_, err = CompileAdminListener(registry, validAdminCluster())
	require.ErrorContains(t, err, `cannot compile kind "AdminCluster"`)
}
