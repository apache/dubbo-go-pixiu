/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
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

package remote

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

import (
	cst "github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/config"
	"github.com/apache/dubbo-go-pixiu/pkg/router"
)

func newTestAPI(ir config.IntegrationRequest, pattern string) router.API {
	if pattern == "" {
		pattern = "/users/:id"
	}
	if ir.RequestType == "" {
		ir.RequestType = cst.DubboRequest
	}
	return router.API{
		URLPattern: pattern,
		Method: config.Method{
			Enable:             true,
			HTTPVerb:           http.MethodPost,
			IntegrationRequest: ir,
		},
	}
}

func TestBuildOutboundMapsQueryHeaderBodyAndURI(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "SayHello",
			Group:     "demo-group",
			Version:   "1.0.0",
		},
	}, "/users/:id")
	api.MappingParams = []config.MappingParam{
		{Name: "queryStrings.page", MapTo: "0", MapType: "java.lang.Integer"},
		{Name: "headers.x-user", MapTo: "1", MapType: cst.JavaLangStringClassName},
		{Name: "requestBody.profile.age", MapTo: "2", MapType: "java.lang.Integer"},
		{Name: "uri.id", MapTo: "3"},
	}

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42?page=7",
		bytes.NewBufferString(`{"profile":{"age":"18"}}`),
	)
	require.NoError(t, err)
	req.Header.Set("x-user", "alice")

	outbound, err := handler.BuildOutbound(req, api)
	require.NoError(t, err)
	require.NotNil(t, outbound)
	assert.Equal(t, "com.demo.UserService", outbound.Service)
	assert.Equal(t, "SayHello", outbound.Method)
	assert.Equal(t, "demo-group", outbound.Group)
	assert.Equal(t, "1.0.0", outbound.Version)
	assert.Equal(t, "dubbo", outbound.Protocol)
	assert.Empty(t, outbound.Serialization)
	assert.Equal(t, []any{7, "alice", 18, "42"}, outbound.Arguments)
	assert.Equal(t, []string{
		"java.lang.Integer",
		cst.JavaLangStringClassName,
		"java.lang.Integer",
		cst.JavaLangStringClassName,
	}, outbound.ParamTypes)
}

func TestBuildOutboundMapsDottedURIParameterName(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "GetUser",
		},
	}, "/users/:id.json")
	api.MappingParams = []config.MappingParam{{Name: "uri.id.json", MapTo: "0"}}

	req, err := http.NewRequest(http.MethodGet, "http://example.com/users/42.json", nil)
	require.NoError(t, err)
	outbound, err := handler.BuildOutbound(req, api)
	require.NoError(t, err)
	assert.Equal(t, []any{"42.json"}, outbound.Arguments)
}

func TestBuildOutboundParameterTypesPriority(t *testing.T) {
	handler := &DubboHandler{}

	t.Run("integration request parameter types override opt types", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface:      "com.demo.UserService",
				Method:         "SayHello",
				Group:          "demo-group",
				Version:        "1.0.0",
				ParameterTypes: []string{"java.lang.Integer"},
			},
			MappingParams: []config.MappingParam{
				{Name: "requestBody.values", MapTo: "opt.values"},
				{Name: "requestBody.types", MapTo: "opt.types"},
			},
		}, "/users/:id")

		req, err := http.NewRequest(
			http.MethodPost,
			"http://example.com/users/42",
			bytes.NewBufferString(`{"values":["7"],"types":"java.lang.String"}`),
		)
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, []string{"java.lang.Integer"}, outbound.ParamTypes)
		assert.Equal(t, []any{7}, outbound.Arguments)
	})

	t.Run("opt types override inferred types", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface: "com.demo.UserService",
				Method:    "SayHello",
				Group:     "demo-group",
				Version:   "1.0.0",
			},
			MappingParams: []config.MappingParam{
				{Name: "requestBody.values", MapTo: "opt.values"},
				{Name: "requestBody.types", MapTo: "opt.types"},
			},
		}, "/users/:id")

		req, err := http.NewRequest(
			http.MethodPost,
			"http://example.com/users/42",
			bytes.NewBufferString(`{"values":["7"],"types":"java.lang.Integer"}`),
		)
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, []string{"java.lang.Integer"}, outbound.ParamTypes)
		assert.Equal(t, []any{7}, outbound.Arguments)
	})

	t.Run("infer parameter types when none declared", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface: "com.demo.UserService",
				Method:    "SayHello",
				Group:     "demo-group",
				Version:   "1.0.0",
			},
			MappingParams: []config.MappingParam{
				{Name: "queryStrings.name", MapTo: "0"},
			},
		}, "/users/:id")

		req, err := http.NewRequest(
			http.MethodPost,
			"http://example.com/users/42?name=alice",
			bytes.NewBufferString(`{}`),
		)
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, []string{cst.JavaLangStringClassName}, outbound.ParamTypes)
		assert.Equal(t, []any{"alice"}, outbound.Arguments)
	})
}

func TestBuildOutboundDeclaredIntegers(t *testing.T) {
	const large, max = int64(9007199254740993), int64(9223372036854775807)
	values := config.MappingParam{Name: "requestBody.values", MapTo: "opt.values"}
	id := config.MappingParam{Name: "requestBody.id", MapTo: "0", MapType: "double"}
	ids := config.MappingParam{Name: "requestBody.ids", MapTo: "0", MapType: "java.lang.Long[]"}
	unknown := config.MappingParam{Name: "requestBody.id", MapTo: "0", MapType: "unknown"}
	for _, tc := range []struct {
		mapping config.MappingParam
		types   []string
		body    string
		want    any
		wantErr string
	}{
		{values, []string{"long"}, `{"values":[9007199254740993]}`, large, ""},
		{values, []string{"long"}, `{"values":[9223372036854775807]}`, max, ""},
		{values, []string{"long"}, `{"values":["9223372036854775807"]}`, max, ""},
		{values, []string{"long[]"}, `{"values":[[9007199254740993,-9223372036854775808]]}`, []any{large, -max - 1}, ""},
		{id, []string{"long"}, `{"id":9007199254740993}`, large, ""},
		{ids, nil, `{"ids":[9007199254740993,"9223372036854775807"]}`, []any{large, max}, ""},
		{values, []string{"long"}, `{"values":[1.5]}`, nil, "values[0]"},
		{values, []string{"long"}, `{"values":[9223372036854775808]}`, nil, "values[0]"},
		{values, []string{"long[]"}, `{"values":[[1,9223372036854775808]]}`, nil, "values[0][1]"},
		{id, []string{"long"}, `{"id":1.5}`, nil, "id:"},
		{ids, nil, `{"ids":[-9223372036854775809]}`, nil, "ids[0]"},
		{unknown, nil, `{"id":1}`, nil, "Invalid parameter type"},
		{values, []string{"java.lang.Integer"}, `{"values":[2147483648]}`, nil, "values[0]"},
		{values, []string{"short"}, `{"values":["-32769"]}`, nil, "values[0]"},
		{values, []string{"byte"}, `{"values":[128]}`, nil, "values[0]"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			api := newTestAPI(config.IntegrationRequest{
				DubboBackendConfig: config.DubboBackendConfig{ParameterTypes: tc.types},
				MappingParams:      []config.MappingParam{tc.mapping},
			}, "")
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(tc.body))
			out, err := (&DubboHandler{}).BuildOutbound(req, api)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, out)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, []any{tc.want}, out.Arguments)
		})
	}
}

func TestBuildOutboundRejectsMixedPositionalAndOptValues(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "SayHello",
			Group:     "demo-group",
			Version:   "1.0.0",
		},
		MappingParams: []config.MappingParam{
			{Name: "queryStrings.name", MapTo: "0"},
			{Name: "requestBody.values", MapTo: "opt.values"},
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42?name=alice",
		bytes.NewBufferString(`{"values":["bob"]}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mutually exclusive")
}

func TestBuildOutboundRejectsUnknownOptMapping(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "SayHello",
			Group:     "demo-group",
			Version:   "1.0.0",
		},
		MappingParams: []config.MappingParam{
			{Name: "queryStrings.name", MapTo: "opt.unknown"},
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42?name=alice",
		bytes.NewBufferString(`{}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown opt mapping")
}

func TestBuildOutboundRejectsDeprecatedOptApplication(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "SayHello",
			Group:     "demo-group",
			Version:   "1.0.0",
		},
		MappingParams: []config.MappingParam{
			{Name: "queryStrings.app", MapTo: "opt.application"},
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42?app=demo",
		bytes.NewBufferString(`{}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "deprecated opt mapping")
}

func TestBuildOutboundRejectsNegativePositionalMapping(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "SayHello",
		},
		MappingParams: []config.MappingParam{
			{Name: "queryStrings.name", MapTo: "-1"},
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42?name=alice",
		bytes.NewBufferString(`{}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Parameter mapping")
	assert.Contains(t, err.Error(), "incorrect")
}

func TestBuildOutboundRejectsProtocolSchemeMismatch(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface:     "com.demo.UserService",
			Method:        "SayHello",
			Group:         "demo-group",
			Version:       "1.0.0",
			Protocol:      "tri",
			Serialization: "hessian2",
		},
		HTTPBackendConfig: config.HTTPBackendConfig{
			URL: "dubbo://127.0.0.1:20880",
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42",
		bytes.NewBufferString(`{}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "direct protocol mismatch")
}

func TestBuildOutboundRejectsDirectURLWithoutSerialization(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "SayHello",
			Group:     "demo-group",
			Version:   "1.0.0",
		},
		HTTPBackendConfig: config.HTTPBackendConfig{
			URL: "dubbo://127.0.0.1:20880",
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42",
		bytes.NewBufferString(`{}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.EqualError(t, err, "direct generic invoke requires serialization")
}

func TestBuildOutboundRejectsDirectURLWithoutParameterTypes(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface:     "com.demo.UserService",
			Method:        "SayHello",
			Serialization: "hessian2",
		},
		HTTPBackendConfig: config.HTTPBackendConfig{
			URL: "dubbo://127.0.0.1:20880",
		},
		MappingParams: []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42",
		bytes.NewBufferString(`{"values":["alice"]}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.EqualError(t, err, "direct generic invoke requires parameterTypes")
}

func TestBuildOutboundResolvesProtocolPriority(t *testing.T) {
	handler := &DubboHandler{}

	t.Run("integration request protocol wins", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface: "com.demo.UserService",
				Method:    "SayHello",
				Group:     "demo-group",
				Version:   "1.0.0",
				Protocol:  "triple",
			},
		}, "/users/:id")

		req, err := http.NewRequest(http.MethodPost, "http://example.com/users/42", bytes.NewBufferString(`{}`))
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, "tri", outbound.Protocol)
	})

	t.Run("request type wins when protocol empty", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.TripleRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface: "com.demo.UserService",
				Method:    "SayHello",
				Group:     "demo-group",
				Version:   "1.0.0",
			},
		}, "/users/:id")

		req, err := http.NewRequest(http.MethodPost, "http://example.com/users/42", bytes.NewBufferString(`{}`))
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, "tri", outbound.Protocol)
	})

	t.Run("default to dubbo", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			DubboBackendConfig: config.DubboBackendConfig{
				Interface: "com.demo.UserService",
				Method:    "SayHello",
				Group:     "demo-group",
				Version:   "1.0.0",
			},
		}, "/users/:id")

		req, err := http.NewRequest(http.MethodPost, "http://example.com/users/42", bytes.NewBufferString(`{}`))
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, "dubbo", outbound.Protocol)
	})

	t.Run("direct url scheme wins when protocol empty", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface:      "com.demo.UserService",
				Method:         "SayHello",
				ParameterTypes: []string{},
				Serialization:  "hessian2",
			},
			HTTPBackendConfig: config.HTTPBackendConfig{
				URL: "tri://127.0.0.1:50051",
			},
		}, "/users/:id")

		req, err := http.NewRequest(http.MethodPost, "http://example.com/users/42", bytes.NewBufferString(`{}`))
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, "tri", outbound.Protocol)
		assert.Empty(t, outbound.Arguments)
		assert.Empty(t, outbound.ParamTypes)
	})

	t.Run("direct host address uses declared protocol", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.TripleRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface:      "com.demo.UserService",
				Method:         "SayHello",
				Protocol:       "tri",
				Serialization:  "protobuf",
				ParameterTypes: []string{},
			},
			HTTPBackendConfig: config.HTTPBackendConfig{
				URL: "127.0.0.1:50051",
			},
		}, "/users/:id")

		req, err := http.NewRequest(http.MethodPost, "http://example.com/users/42", bytes.NewBufferString(`{}`))
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, "tri", outbound.Protocol)
		assert.Equal(t, "127.0.0.1:50051", outbound.Address)
	})

	t.Run("direct host address accepts opt types", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.TripleRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface:     "com.demo.UserService",
				Method:        "SayHello",
				Protocol:      "tri",
				Serialization: "protobuf",
			},
			HTTPBackendConfig: config.HTTPBackendConfig{
				URL: "127.0.0.1:50051",
			},
			MappingParams: []config.MappingParam{
				{Name: "requestBody.values", MapTo: "opt.values"},
				{Name: "requestBody.types", MapTo: "opt.types"},
			},
		}, "/users/:id")

		req, err := http.NewRequest(
			http.MethodPost,
			"http://example.com/users/42",
			bytes.NewBufferString(`{"values":[{"name":"test"}],"types":["org.apache.dubbogo.samples.api.HelloRequest"]}`),
		)
		require.NoError(t, err)

		outbound, err := handler.BuildOutbound(req, api)
		require.NoError(t, err)
		assert.Equal(t, "tri", outbound.Protocol)
		assert.Equal(t, "127.0.0.1:50051", outbound.Address)
		assert.Equal(t, []string{"org.apache.dubbogo.samples.api.HelloRequest"}, outbound.ParamTypes)
		assert.Equal(t, []any{map[string]any{"name": "test"}}, outbound.Arguments)
	})
}

func TestBuildOutboundValidatesDirectInvokeArity(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface:      "com.demo.UserService",
			Method:         "SayHello",
			Group:          "demo-group",
			Version:        "1.0.0",
			ParameterTypes: []string{"java.lang.Integer", cst.JavaLangStringClassName},
			Serialization:  "hessian2",
		},
		HTTPBackendConfig: config.HTTPBackendConfig{
			URL: "dubbo://127.0.0.1:20880",
		},
		MappingParams: []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42",
		bytes.NewBufferString(`{"values":["7"]}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	assert.Nil(t, outbound)
	require.Error(t, err)
	assert.EqualError(t, err, "direct generic invoke requires values to match parameterTypes")
}

func TestBuildOutboundPreservesOptValuesInlineTypeCoercion(t *testing.T) {
	handler := &DubboHandler{}
	api := newTestAPI(config.IntegrationRequest{
		RequestType: cst.DubboRequest,
		DubboBackendConfig: config.DubboBackendConfig{
			Interface: "com.demo.UserService",
			Method:    "SayHello",
			Group:     "demo-group",
			Version:   "1.0.0",
		},
		MappingParams: []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values", MapType: "java.lang.Integer,java.lang.String"},
		},
	}, "/users/:id")

	req, err := http.NewRequest(
		http.MethodPost,
		"http://example.com/users/42",
		bytes.NewBufferString(`{"values":["7","alice"]}`),
	)
	require.NoError(t, err)

	outbound, err := handler.BuildOutbound(req, api)
	require.NoError(t, err)
	assert.Equal(t, []any{7, "alice"}, outbound.Arguments)
	assert.Equal(t, []string{"java.lang.Integer", "java.lang.String"}, outbound.ParamTypes)
}

func TestNormalizeOptTypes(t *testing.T) {
	handler := &DubboHandler{}

	t.Run("nil", func(t *testing.T) {
		types, err := handler.normalizeOptTypes(nil)
		require.NoError(t, err)
		assert.Nil(t, types)
	})

	t.Run("string slice", func(t *testing.T) {
		types, err := handler.normalizeOptTypes([]string{" java.lang.Integer ", "java.lang.String"})
		require.NoError(t, err)
		assert.Equal(t, []string{"java.lang.Integer", "java.lang.String"}, types)
	})
}

func TestNormalizeOptValues(t *testing.T) {
	handler := &DubboHandler{}

	t.Run("nil", func(t *testing.T) {
		values, err := handler.normalizeOptValues(nil)
		require.NoError(t, err)
		assert.Nil(t, values)
	})

	t.Run("string slice", func(t *testing.T) {
		values, err := handler.normalizeOptValues([]string{"1", "2"})
		require.NoError(t, err)
		assert.Equal(t, []any{"1", "2"}, values)
	})

	t.Run("default single value", func(t *testing.T) {
		values, err := handler.normalizeOptValues(7)
		require.NoError(t, err)
		assert.Equal(t, []any{7}, values)
	})
}

func TestBuildOutboundCarriesGenericMode(t *testing.T) {
	handler := &DubboHandler{}

	newGenericAPI := func(generic string) router.API {
		return newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface: "com.demo.UserService",
				Method:    "SayHello",
				Generic:   config.GenericMode(generic),
			},
			MappingParams: []config.MappingParam{
				{Name: "requestBody.values", MapTo: "opt.values"},
			},
		}, "/users/:id")
	}

	newRequest := func(t *testing.T) *http.Request {
		t.Helper()
		req, err := http.NewRequest(
			http.MethodPost,
			"http://example.com/users/42",
			bytes.NewBufferString(`{"values":{"name":"tc"}}`),
		)
		require.NoError(t, err)
		return req
	}

	t.Run("empty mode uses the map mode", func(t *testing.T) {
		outbound, err := handler.BuildOutbound(newRequest(t), newGenericAPI(""))
		require.NoError(t, err)
		assert.Equal(t, cst.GenericModeMap, outbound.Generic)
	})

	t.Run("configured mode is passed through", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface:      "com.demo.UserService",
				Method:         "SayHello",
				Generic:        cst.GenericModeGson,
				ParameterTypes: []string{"com.demo.HelloRequest"},
			},
			MappingParams: []config.MappingParam{
				{Name: "requestBody.values", MapTo: "opt.values"},
			},
		}, "/users/:id")

		outbound, err := handler.BuildOutbound(newRequest(t), api)
		require.NoError(t, err)
		assert.Equal(t, cst.GenericModeGson, outbound.Generic)
	})

	t.Run("unsupported mode is rejected", func(t *testing.T) {
		outbound, err := handler.BuildOutbound(newRequest(t), newGenericAPI("protobuf"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not supported")
		assert.Nil(t, outbound)
	})
}

func TestBuildOutboundJSONTextGenericMode(t *testing.T) {
	handler := &DubboHandler{}

	newJSONTextAPI := func(parameterTypes []string, mappingParams []config.MappingParam) router.API {
		return newTestAPI(config.IntegrationRequest{
			RequestType: cst.DubboRequest,
			DubboBackendConfig: config.DubboBackendConfig{
				Interface:      "com.demo.Greeter",
				Method:         "SayHello",
				Generic:        cst.GenericModeProtobufJSON,
				ParameterTypes: parameterTypes,
			},
			MappingParams: mappingParams,
		}, "/users/:id")
	}

	newRequestBody := func(t *testing.T, body string) *http.Request {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, "http://example.com/users/42", bytes.NewBufferString(body))
		require.NoError(t, err)
		return req
	}

	t.Run("object value becomes one JSON text argument", func(t *testing.T) {
		api := newJSONTextAPI([]string{"com.demo.HelloRequest"}, []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"values":{"name":"test"}}`), api)
		require.NoError(t, err)
		assert.Equal(t, []any{`{"name":"test"}`}, outbound.Arguments)
		assert.Equal(t, []string{"com.demo.HelloRequest"}, outbound.ParamTypes)
	})

	t.Run("text value is passed through", func(t *testing.T) {
		api := newJSONTextAPI([]string{"com.demo.HelloRequest"}, []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"values":"{\"name\":\"test\"}"}`), api)
		require.NoError(t, err)
		assert.Equal(t, []any{`{"name":"test"}`}, outbound.Arguments)
	})

	t.Run("integer above the float64 range keeps every digit", func(t *testing.T) {
		api := newJSONTextAPI([]string{"com.demo.HelloRequest"}, []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"values":{"id":9007199254740993}}`), api)
		require.NoError(t, err)
		assert.Equal(t, []any{`{"id":9007199254740993}`}, outbound.Arguments)
	})

	t.Run("plain text value is rejected", func(t *testing.T) {
		api := newJSONTextAPI([]string{"com.demo.HelloRequest"}, []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"values":"hello"}`), api)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is not valid JSON text")
		assert.Nil(t, outbound)
	})

	t.Run("positional mapping keeps the mapped value", func(t *testing.T) {
		api := newJSONTextAPI([]string{"com.demo.HelloRequest"}, []config.MappingParam{
			{Name: "requestBody." + cst.DefaultBodyAll, MapTo: "0", MapType: "com.demo.HelloRequest"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"name":"test"}`), api)
		require.NoError(t, err)
		assert.Equal(t, []any{`{"name":"test"}`}, outbound.Arguments)
	})

	t.Run("positional mapping declares the request message", func(t *testing.T) {
		api := newJSONTextAPI(nil, []config.MappingParam{
			{Name: "requestBody." + cst.DefaultBodyAll, MapTo: "0", MapType: "com.demo.HelloRequest"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"name":"test"}`), api)
		require.NoError(t, err)
		assert.Equal(t, []any{`{"name":"test"}`}, outbound.Arguments)
		assert.Equal(t, []string{"com.demo.HelloRequest"}, outbound.ParamTypes)
	})

	t.Run("missing declared type is rejected", func(t *testing.T) {
		api := newJSONTextAPI(nil, []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"values":{"name":"test"}}`), api)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "requires parameterTypes to name the request message")
		assert.Nil(t, outbound)
	})

	t.Run("more than one argument is rejected", func(t *testing.T) {
		api := newJSONTextAPI([]string{"com.demo.HelloRequest"}, []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"values":["a","b"]}`), api)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exactly one argument")
		assert.Nil(t, outbound)
	})

	t.Run("more than one parameter type is rejected", func(t *testing.T) {
		api := newJSONTextAPI([]string{"com.demo.HelloRequest", cst.JavaLangStringClassName}, []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		})

		outbound, err := handler.BuildOutbound(newRequestBody(t, `{"values":{"name":"test"}}`), api)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exactly one parameter type")
		assert.Nil(t, outbound)
	})
}

func TestReadRequestBody(t *testing.T) {
	handler := &DubboHandler{}

	newRequest := func(t *testing.T, body string) *http.Request {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, "http://example.com/users/42", bytes.NewBufferString(body))
		require.NoError(t, err)
		return req
	}

	t.Run("keeps integers exact until mapping", func(t *testing.T) {
		decoded, err := handler.readRequestBody(newRequest(t, `{"id":9007199254740993}`))
		require.NoError(t, err)
		assert.Equal(t, json.Number("9007199254740993"), decoded["id"])
	})

	t.Run("untyped map numbers retain float64 inference", func(t *testing.T) {
		api := newTestAPI(config.IntegrationRequest{MappingParams: []config.MappingParam{
			{Name: "requestBody.values", MapTo: "opt.values"},
		}}, "")
		out, err := handler.BuildOutbound(newRequest(t, `{"values":[1,{"ids":[2]}]}`), api)
		require.NoError(t, err)
		assert.Equal(t, []any{1.0, map[string]any{"ids": []any{2.0}}}, out.Arguments)
		assert.Equal(t, []string{cst.JavaLangDoubleClassName, cst.JavaLangObjectClassName}, out.ParamTypes)
	})

	t.Run("body stays readable", func(t *testing.T) {
		req := newRequest(t, `{"name":"test"}`)
		_, err := handler.readRequestBody(req)
		require.NoError(t, err)

		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"name":"test"}`, string(raw))
	})

	t.Run("empty body decodes to an empty object", func(t *testing.T) {
		decoded, err := handler.readRequestBody(newRequest(t, " "))
		require.NoError(t, err)
		assert.Empty(t, decoded)
	})

	t.Run("a second document is rejected", func(t *testing.T) {
		_, err := handler.readRequestBody(newRequest(t, `{"a":1} {"b":2}`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "single JSON object")
	})

	t.Run("trailing content is rejected", func(t *testing.T) {
		_, err := handler.readRequestBody(newRequest(t, `{"a":1} x`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid character")
	})
}
