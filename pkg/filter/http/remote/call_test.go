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
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/client/dubbo"
	clienthttp "github.com/apache/dubbo-go-pixiu/pkg/client/http"
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	extfilter "github.com/apache/dubbo-go-pixiu/pkg/common/extension/filter"
	"github.com/apache/dubbo-go-pixiu/pkg/config"
	contexthttp "github.com/apache/dubbo-go-pixiu/pkg/context/http"
	"github.com/apache/dubbo-go-pixiu/pkg/router"
)

type recordingDubboClient struct {
	req           *dubbo.DubboOutboundRequest
	res           any
	err           error
	contextMarker any
}

type testContextKey struct{}

type timeoutTestError struct{}

func (timeoutTestError) Error() string   { return "network timeout" }
func (timeoutTestError) Timeout() bool   { return true }
func (timeoutTestError) Temporary() bool { return false }

func (c *recordingDubboClient) Apply() error {
	return nil
}

func (c *recordingDubboClient) Close() error {
	return nil
}

func (c *recordingDubboClient) Call(ctx context.Context, req *dubbo.DubboOutboundRequest) (any, error) {
	c.req = req
	c.contextMarker = ctx.Value(testContextKey{})
	return c.res, c.err
}

func TestMatchClientRoutesHTTPToHTTPClient(t *testing.T) {
	filter := &Filter{conf: filterConfig{DubboProxyConfig: &dubbo.DubboProxyConfig{}}}

	cli, err := filter.matchHTTPClient(constant.HTTPRequest)
	require.NoError(t, err)
	assert.Same(t, clienthttp.SingletonHTTPClient(), cli)
}

func TestDecodeRoutesDubboAndTripleThroughOutboundClient(t *testing.T) {
	for _, requestType := range []string{constant.DubboRequest, constant.TripleRequest} {
		t.Run(requestType, func(t *testing.T) {
			resp := map[string]string{"ok": requestType}

			marker := struct{}{}
			req := httptest.NewRequest(http.MethodPost, "http://example.com/users/42?name=alice", nil)
			req = req.WithContext(context.WithValue(req.Context(), testContextKey{}, marker))
			recorder := &recordingDubboClient{res: resp}
			ctx := &contexthttp.HttpContext{
				Timeout: 150 * time.Millisecond,
				Request: req,
				Writer:  httptest.NewRecorder(),
			}
			ctx.API(router.API{
				Method: config.Method{
					Timeout:  time.Second,
					HTTPVerb: http.MethodPost,
					IntegrationRequest: config.IntegrationRequest{
						RequestType: requestType,
						DubboBackendConfig: config.DubboBackendConfig{
							Interface: "com.demo.UserService",
							Method:    "SayHello",
						},
						MappingParams: []config.MappingParam{
							{Name: "queryStrings.name", MapTo: "0"},
						},
					},
				},
			})

			f := &Filter{
				conf:        filterConfig{DubboProxyConfig: &dubbo.DubboProxyConfig{}},
				dubboClient: recorder,
			}
			status := f.Decode(ctx)

			require.Equal(t, extfilter.Continue, status)
			assert.Equal(t, resp, ctx.SourceResp)
			require.NotNil(t, recorder.req)
			assert.Equal(t, marker, recorder.contextMarker)
			assert.Equal(t, "com.demo.UserService", recorder.req.Service)
			assert.Equal(t, "SayHello", recorder.req.Method)
			assert.Equal(t, []any{"alice"}, recorder.req.Arguments)
			assert.Equal(t, 150*time.Millisecond, recorder.req.Timeout)
		})
	}
}

func TestDecodeUnwrapsJSONTextResult(t *testing.T) {
	tests := []struct {
		desc string
		res  any
		want []byte
	}{
		{desc: "object result text", res: `{"greeting":"hello"}`, want: []byte(`{"greeting":"hello"}`)},
		{desc: "string result keeps its quotes", res: `"hello"`, want: []byte(`"hello"`)},
	}

	for _, test := range tests {
		t.Run(test.desc, func(t *testing.T) {
			recorder := &recordingDubboClient{res: test.res}
			ctx := &contexthttp.HttpContext{
				Timeout: time.Second,
				Request: httptest.NewRequest(http.MethodPost, "http://example.com/greet",
					strings.NewReader(`{"values":{"name":"test"}}`)),
				Writer: httptest.NewRecorder(),
			}
			ctx.API(router.API{
				Method: config.Method{
					Timeout:  time.Second,
					HTTPVerb: http.MethodPost,
					IntegrationRequest: config.IntegrationRequest{
						RequestType: constant.DubboRequest,
						DubboBackendConfig: config.DubboBackendConfig{
							Interface:      "com.demo.Greeter",
							Method:         "SayHello",
							Generic:        constant.GenericModeProtobufJSON,
							ParameterTypes: []string{"com.demo.HelloRequest"},
						},
						MappingParams: []config.MappingParam{
							{Name: "requestBody.values", MapTo: "0"},
						},
					},
				},
			})

			f := &Filter{
				conf:        filterConfig{DubboProxyConfig: &dubbo.DubboProxyConfig{}},
				dubboClient: recorder,
			}
			status := f.Decode(ctx)

			require.Equal(t, extfilter.Continue, status)
			assert.Equal(t, test.want, ctx.SourceResp)
			require.NotNil(t, recorder.req)
			assert.Equal(t, []any{`{"name":"test"}`}, recorder.req.Arguments)
		})
	}
}

func TestMatchClientRejectsUnknownRequestType(t *testing.T) {
	filter := &Filter{conf: filterConfig{DubboProxyConfig: &dubbo.DubboProxyConfig{}}}

	cli, err := filter.matchHTTPClient("grpc")
	assert.Nil(t, cli)
	assert.EqualError(t, err, "not support")
}

func TestDecodeStopsWithLocalReplyWhenBuildOutboundFails(t *testing.T) {
	recorder := &recordingDubboClient{res: "should not be called"}

	writer := httptest.NewRecorder()
	ctx := &contexthttp.HttpContext{
		Timeout: time.Second,
		Request: httptest.NewRequest(http.MethodPost, "http://example.com/users/42?app=demo", nil),
		Writer:  writer,
	}
	ctx.API(router.API{
		Method: config.Method{
			Timeout:  time.Second,
			HTTPVerb: http.MethodPost,
			IntegrationRequest: config.IntegrationRequest{
				RequestType: constant.DubboRequest,
				DubboBackendConfig: config.DubboBackendConfig{
					Interface: "com.demo.UserService",
					Method:    "SayHello",
				},
				MappingParams: []config.MappingParam{
					{Name: "queryStrings.app", MapTo: "opt.application"},
				},
			},
		},
	})

	f := &Filter{
		conf:        filterConfig{DubboProxyConfig: &dubbo.DubboProxyConfig{}},
		dubboClient: recorder,
	}
	status := f.Decode(ctx)

	assert.Equal(t, extfilter.Stop, status)
	assert.Nil(t, recorder.req)
	assert.True(t, ctx.LocalReply())
	assert.Equal(t, http.StatusInternalServerError, writer.Code)
	assert.Contains(t, writer.Body.String(), "client call error")
}

func TestHandleClientErrorClassifiesTimeoutsByType(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{
			name:       "deadline exceeded",
			err:        context.DeadlineExceeded,
			wantStatus: http.StatusGatewayTimeout,
		},
		{
			name:       "wrapped deadline exceeded",
			err:        fmt.Errorf("upstream call failed: %w", context.DeadlineExceeded),
			wantStatus: http.StatusGatewayTimeout,
		},
		{
			name:       "network timeout",
			err:        timeoutTestError{},
			wantStatus: http.StatusGatewayTimeout,
		},
		{
			name:       "timeout text without timeout cause",
			err:        errors.New("upstream timeout setting is invalid"),
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writer := httptest.NewRecorder()
			ctx := &contexthttp.HttpContext{Writer: writer}

			got := (&Filter{}).handleClientError(ctx, tt.err)

			assert.Equal(t, extfilter.Stop, got)
			assert.Equal(t, tt.wantStatus, writer.Code)
		})
	}
}

func TestDecodeClassifiesDubboCallTimeouts(t *testing.T) {
	tests := []struct {
		name        string
		requestType string
		callErr     error
		wantStatus  int
	}{
		{
			name:        "dubbo deadline exceeded",
			requestType: constant.DubboRequest,
			callErr:     context.DeadlineExceeded,
			wantStatus:  http.StatusGatewayTimeout,
		},
		{
			name:        "triple wrapped deadline exceeded",
			requestType: constant.TripleRequest,
			callErr:     fmt.Errorf("triple invoke failed: %w", context.DeadlineExceeded),
			wantStatus:  http.StatusGatewayTimeout,
		},
		{
			name:        "dubbo normalized net timeout error",
			requestType: constant.DubboRequest,
			callErr:     timeoutTestError{},
			wantStatus:  http.StatusGatewayTimeout,
		},
		{
			name:        "dubbo timeout text without timeout cause",
			requestType: constant.DubboRequest,
			callErr:     errors.New("java.util.concurrent.TimeoutException"),
			wantStatus:  http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := &recordingDubboClient{err: tt.callErr}
			writer := httptest.NewRecorder()
			ctx := &contexthttp.HttpContext{
				Timeout: time.Second,
				Request: httptest.NewRequest(http.MethodPost, "http://example.com/users?name=alice", nil),
				Writer:  writer,
			}
			ctx.API(router.API{
				Method: config.Method{
					Timeout:  time.Second,
					HTTPVerb: http.MethodPost,
					IntegrationRequest: config.IntegrationRequest{
						RequestType: tt.requestType,
						DubboBackendConfig: config.DubboBackendConfig{
							Interface: "com.demo.UserService",
							Method:    "SayHello",
						},
						MappingParams: []config.MappingParam{
							{Name: "queryStrings.name", MapTo: "0"},
						},
					},
				},
			})

			f := &Filter{
				conf:        filterConfig{DubboProxyConfig: &dubbo.DubboProxyConfig{}},
				dubboClient: recorder,
			}
			status := f.Decode(ctx)

			assert.Equal(t, extfilter.Stop, status)
			assert.True(t, ctx.LocalReply())
			assert.Equal(t, tt.wantStatus, writer.Code)
			require.NotNil(t, recorder.req)
		})
	}
}

func TestFilterFactoryApplyOnlyInitializesDubboClient(t *testing.T) {
	originalDubboInit := initDubboClient
	t.Cleanup(func() {
		initDubboClient = originalDubboInit
	})

	dubboInitCalls := 0
	initDubboClient = func(conf *dubbo.DubboProxyConfig) {
		dubboInitCalls++
	}

	factory := &FilterFactory{
		conf: &filterConfig{
			DubboProxyConfig: &dubbo.DubboProxyConfig{},
		},
	}

	require.NoError(t, factory.Apply())
	assert.Equal(t, 1, dubboInitCalls)
}

func TestFilterFactoryApplyRejectsDeprecatedAutoResolve(t *testing.T) {
	trueVal := true
	factory := &FilterFactory{
		conf: &filterConfig{
			DubboProxyConfig: &dubbo.DubboProxyConfig{
				AutoResolve: &trueVal,
			},
		},
	}
	err := factory.Apply()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auto_resolve is no longer supported")
}
