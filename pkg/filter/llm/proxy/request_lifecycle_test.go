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

package proxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

import (
	"github.com/stretchr/testify/require"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/cluster/retry"
	"github.com/apache/dubbo-go-pixiu/pkg/cluster/retry/exponentialbackoff"
	"github.com/apache/dubbo-go-pixiu/pkg/common/extension/filter"
	contexthttp "github.com/apache/dubbo-go-pixiu/pkg/context/http"
	"github.com/apache/dubbo-go-pixiu/pkg/model"
	"github.com/apache/dubbo-go-pixiu/pkg/server"
)

type capturingFilterChain struct {
	filter.FilterChain
	proxy *Filter
}

func (c *capturingFilterChain) AppendDecodeFilters(filters ...filter.HttpDecodeFilter) {
	c.proxy = filters[0].(*Filter)
}

func prepareTestFilter(t *testing.T, factory *FilterFactory) *Filter {
	t.Helper()
	chain := &capturingFilterChain{FilterChain: filter.NewDefaultFilterChain()}
	require.NoError(t, factory.PrepareFilterChain(nil, chain))
	require.NotNil(t, chain.proxy)
	return chain.proxy
}

func TestFilterUploadTimeoutAllowsFallback(t *testing.T) {
	for name, cfg := range map[string]*Config{
		"header only":     {Scheme: "http", ResponseHeaderTimeout: 100 * time.Millisecond},
		"legacy and idle": {Scheme: "http", Timeout: 100 * time.Millisecond, StreamIdleTimeout: time.Second},
		"idle only":       {Scheme: "http", StreamIdleTimeout: 100 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			const payload = "fallback response"
			var fallbackCalls atomic.Int32
			fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackCalls.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				_, _ = io.WriteString(w, payload)
			}))
			defer fallback.Close()
			u, err := url.Parse(fallback.URL)
			require.NoError(t, err)
			port, err := strconv.Atoi(u.Port())
			require.NoError(t, err)
			first := testLLMEndpoint("blocked-upload", 18101)
			last := testLLMEndpoint("fallback", port)
			last.LLMMeta.Fallback = false
			factory := &FilterFactory{cfg: cfg, cooldowns: newCooldownStore()}
			require.NoError(t, factory.Apply())
			defer factory.client.CloseIdleConnections()
			tr := factory.client.Transport.(*http.Transport)
			dial := tr.DialContext
			headersRead := make(chan struct{})
			release := make(chan struct{})
			defer close(release)
			tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				if address != first.Address.GetAddress() {
					return dial(ctx, network, address)
				}
				client, upstream := net.Pipe()
				go func() {
					defer upstream.Close()
					reader := bufio.NewReader(upstream)
					for {
						line, readErr := reader.ReadString('\n')
						if readErr != nil {
							return
						}
						if line == "\r\n" {
							break
						}
					}
					close(headersRead)
					// The connection is established, but the upstream never consumes
					// the prompt. net.Pipe makes the blocked upload deterministic.
					<-release
				}()
				return client, nil
			}
			f := prepareTestFilter(t, factory)
			f.clusterManager = server.CreateDefaultClusterManager(&model.Bootstrap{
				StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
					Name: t.Name(), LbStr: model.LoadBalancerRoundRobin, Endpoints: []*model.Endpoint{first, last},
				}}},
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hc := &contexthttp.HttpContext{
				Request: httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(strings.Repeat("x", 1<<20))).WithContext(ctx),
				Writer:  httptest.NewRecorder(), Route: &model.RouteAction{Cluster: t.Name()},
				Params: map[string]any{llmPreferredEndpointIDKey: first.ID},
			}
			done := make(chan struct{})
			go func() { f.Decode(hc); close(done) }()
			t.Cleanup(func() {
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Error("Decode did not stop after cleanup cancellation")
				}
			})
			select {
			case <-headersRead:
			case <-time.After(3 * time.Second):
				t.Fatal("upstream did not receive request headers")
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("blocked upload prevented fallback")
			}
			require.NoError(t, ctx.Err(), "only the failed attempt should be canceled")
			require.False(t, hc.LocalReply())
			resp, ok := hc.SourceResp.(*http.Response)
			require.True(t, ok)
			defer resp.Body.Close()
			require.Equal(t, http.StatusOK, resp.StatusCode)
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, payload, string(body))
			require.Equal(t, int32(1), fallbackCalls.Load())
			attempts := hc.Params[LLMUpstreamAttemptsKey].([]UpstreamAttempt)
			require.Len(t, attempts, 2)
			require.Equal(t, "network_error", attempts[0].ErrorType)
			require.True(t, attempts[1].Success)
		})
	}
}

// Notify the test when the real policy starts its retry wait. Both methods
// are provided so the regression also exercises the old call path.
type notifyingBackoff struct {
	retry.RetryPolicy
	waiting chan struct{}
	calls   int
	once    sync.Once
}

func (p *notifyingBackoff) notify() {
	p.calls++
	if p.calls > 1 {
		p.once.Do(func() { close(p.waiting) })
	}
}

func (p *notifyingBackoff) Attempt() bool {
	p.notify()
	return p.RetryPolicy.Attempt()
}

func (p *notifyingBackoff) AttemptContext(ctx context.Context) bool {
	if policy, ok := p.RetryPolicy.(interface{ AttemptContext(context.Context) bool }); ok {
		return policy.AttemptContext(backoffWaitContext{Context: ctx, waiting: p.waiting, once: &p.once})
	}
	return p.Attempt()
}

type backoffWaitContext struct {
	context.Context
	waiting chan struct{}
	once    *sync.Once
}

func (c backoffWaitContext) Done() <-chan struct{} {
	// The real exponential policy evaluates Done only after creating its
	// backoff timer, so cancellation is triggered during the wait itself.
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestStrategyCancellationInterruptsRetryBackoff(t *testing.T) {
	waiting := make(chan struct{})
	policyName := model.RetryType(t.Name())
	retry.RegisterRetryPolicy(policyName, func(map[string]any) (retry.RetryPolicy, error) {
		return &notifyingBackoff{waiting: waiting, RetryPolicy: &exponentialbackoff.ExponentialBackoffRetry{
			MaxAttempts: 2, InitialInterval: 2 * time.Second, MaxInterval: 2 * time.Second, Multiplier: 2,
		}}, nil
	})
	first := testLLMEndpoint("retrying", 18101)
	first.LLMMeta.RetryPolicy = model.RetryPolicy{Name: policyName}
	last := testLLMEndpoint("fallback", 18102)
	manager := server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
			Name: t.Name(), LbStr: model.LoadBalancerRoundRobin, Endpoints: []*model.Endpoint{first, last},
		}}},
	})
	body := &countingReadCloser{ReadCloser: io.NopCloser(strings.NewReader("upstream failure"))}
	var calls atomic.Int32
	f := &Filter{scheme: "http", cooldowns: newCooldownStore(), client: http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusInternalServerError, Body: body}, nil
	})}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hc := &contexthttp.HttpContext{
		Request: httptest.NewRequest(http.MethodPost, "/", strings.NewReader("prompt")).WithContext(ctx),
		Params:  map[string]any{llmPreferredEndpointIDKey: first.ID},
	}
	executor := &RequestExecutor{hc: hc, filter: f, clusterName: t.Name(), clusterManager: manager, cooldowns: f.cooldowns}
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		resp, err := (&Strategy{}).Execute(executor)
		if resp != nil {
			err = errors.New("canceled request returned a stale response")
		}
		result <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("retry loop did not stop after cleanup cancellation")
		}
	})
	select {
	case <-waiting:
	case <-time.After(time.Second):
		t.Fatal("retry backoff did not start")
	}
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("cancellation did not interrupt retry backoff")
	}
	require.Equal(t, int32(1), calls.Load(), "do not retry or fall back after cancellation")
	require.Equal(t, int32(1), body.closes.Load())
	require.False(t, executor.endpointInCooldown(first), "client cancellation must not penalize the upstream")
}

func TestFilterHeaderDeadlineCoversConnectionQueue(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, "first chunk")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	factory := &FilterFactory{cfg: &Config{
		Scheme: "http", ResponseHeaderTimeout: 100 * time.Millisecond, MaxConnsPerHost: 1,
	}}
	require.NoError(t, factory.Apply())
	defer factory.client.CloseIdleConnections()
	f := prepareTestFilter(t, factory)
	firstReq, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	first, err := f.doRequest(firstReq)
	require.NoError(t, err)
	defer first.Body.Close()

	// The first unread response occupies the sole connection. The next attempt
	// must expire even though the transport's ResponseHeaderTimeout has not begun.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := f.doRequest(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.Nil(t, resp)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NoError(t, ctx.Err(), "expire the attempt before the caller's deadline")
	require.Equal(t, int32(1), calls.Load(), "the queued request must not reach the server")
}

func TestFilterHeaderOnlyTimeoutDoesNotLimitBody(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	finish := func() { releaseOnce.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(w, "data: last\n\n")
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer finish()
	factory := &FilterFactory{cfg: &Config{Scheme: "http", ResponseHeaderTimeout: 100 * time.Millisecond}}
	require.NoError(t, factory.Apply())
	defer factory.client.CloseIdleConnections()
	f := prepareTestFilter(t, factory)
	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := f.doRequest(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	type readResult struct {
		body []byte
		err  error
	}
	read := make(chan readResult, 1)
	go func() {
		body, err := io.ReadAll(resp.Body)
		read <- readResult{body: body, err: err}
	}()
	select {
	case got := <-read:
		t.Fatalf("body read ended before the upstream finished: %v", got.err)
	case <-resp.Request.Context().Done():
		t.Fatal("header deadline canceled the live response body")
	case <-time.After(2 * factory.cfg.ResponseHeaderTimeout):
	}
	finish()
	select {
	case got := <-read:
		require.NoError(t, got.err)
		require.Equal(t, "data: first\n\ndata: last\n\n", string(got.body))
	case <-time.After(time.Second):
		t.Fatal("body read did not complete")
	}
	require.NoError(t, resp.Body.Close())
	require.ErrorIs(t, resp.Request.Context().Err(), context.Canceled, "body close must release the attempt context")
}

func TestFilterPreHeaderDeadlineReturnsGatewayTimeout(t *testing.T) {
	endpoint := testLLMEndpoint("timeout", 18101)
	endpoint.LLMMeta.Fallback = false
	factory := &FilterFactory{cfg: &Config{Scheme: "http", ResponseHeaderTimeout: 20 * time.Millisecond}}
	require.NoError(t, factory.Apply())
	factory.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	f := prepareTestFilter(t, factory)
	f.clusterManager = server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
			Name: t.Name(), LbStr: model.LoadBalancerRoundRobin, Endpoints: []*model.Endpoint{endpoint},
		}}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	writer := httptest.NewRecorder()
	hc := &contexthttp.HttpContext{
		Request: httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx),
		Writer:  writer, Route: &model.RouteAction{Cluster: t.Name()},
	}
	f.Decode(hc)
	require.True(t, hc.LocalReply())
	require.Equal(t, http.StatusGatewayTimeout, writer.Code)
	require.NoError(t, ctx.Err(), "attempt timeout must not cancel the caller")
	require.Nil(t, hc.SourceResp)
}
