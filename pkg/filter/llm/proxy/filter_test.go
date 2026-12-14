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
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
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
	"github.com/stretchr/testify/assert"
)

import (
	_ "github.com/apache/dubbo-go-pixiu/pkg/cluster/loadbalancer/roundrobin" // Register RoundRobin for LLM proxy cluster tests.
	_ "github.com/apache/dubbo-go-pixiu/pkg/cluster/retry/countbased"        // Register count-based retries for body lifecycle tests.
	_ "github.com/apache/dubbo-go-pixiu/pkg/cluster/retry/noretry"           // Register NoRetry for LLM proxy retry tests.
	contexthttp "github.com/apache/dubbo-go-pixiu/pkg/context/http"
	"github.com/apache/dubbo-go-pixiu/pkg/model"
	"github.com/apache/dubbo-go-pixiu/pkg/server"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFilterFactoriesShareRuntimeCooldownStore(t *testing.T) {
	plugin := &Plugin{}
	firstFactory, err := plugin.CreateFilterFactory()
	if !assert.NoError(t, err) {
		return
	}
	secondFactory, err := plugin.CreateFilterFactory()
	if !assert.NoError(t, err) {
		return
	}

	firstStore := firstFactory.(*FilterFactory).cooldowns
	secondStore := secondFactory.(*FilterFactory).cooldowns

	assert.NotNil(t, firstStore)
	assert.Same(t, firstStore, secondStore)

	clusterName := "llm-shared-runtime-cooldown"
	endpoint := testLLMEndpoint("ep-1", 18089)
	firstExecutor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   firstStore,
	}
	secondExecutor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   secondStore,
	}

	firstExecutor.markEndpointCooldown(endpoint)

	assert.True(t, secondExecutor.endpointInCooldown(endpoint))
}

func TestIndependentPluginsDoNotShareCooldownState(t *testing.T) {
	firstPlugin := &Plugin{}
	secondPlugin := &Plugin{}

	firstFactory, err := firstPlugin.CreateFilterFactory()
	if !assert.NoError(t, err) {
		return
	}
	secondFactory, err := secondPlugin.CreateFilterFactory()
	if !assert.NoError(t, err) {
		return
	}

	firstStore := firstFactory.(*FilterFactory).cooldowns
	secondStore := secondFactory.(*FilterFactory).cooldowns

	assert.NotNil(t, firstStore)
	assert.NotNil(t, secondStore)
	assert.NotSame(t, firstStore, secondStore)

	clusterName := "llm-isolated-runtime-cooldown"
	endpoint := testLLMEndpoint("ep-1", 18189)
	firstExecutor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   firstStore,
	}
	secondExecutor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   secondStore,
	}

	firstExecutor.markEndpointCooldown(endpoint)

	assert.True(t, firstExecutor.endpointInCooldown(endpoint))
	assert.False(t, secondExecutor.endpointInCooldown(endpoint))
}

func TestStrategyExecuteUsesRuntimeCooldownStateWithoutMutatingEndpointMetadata(t *testing.T) {
	clusterName := "llm-runtime-cooldown"
	endpoints := []*model.Endpoint{
		testLLMEndpoint("ep-1", 18080),
		testLLMEndpoint("ep-2", 18081),
	}
	clusterConfig := &model.ClusterConfig{
		Name:      clusterName,
		LbStr:     model.LoadBalancerRoundRobin,
		Endpoints: endpoints,
	}
	clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{
			Clusters: []*model.ClusterConfig{clusterConfig},
		},
	})
	filter := &Filter{
		client: http.Client{
			Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("upstream unavailable")
			}),
		},
		scheme:    "http",
		cooldowns: newCooldownStore(),
	}
	strategy := &Strategy{}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 50; j++ {
				req, err := http.NewRequest(http.MethodPost, "http://example.com/v1/chat/completions", http.NoBody)
				if err != nil {
					t.Errorf("new request: %v", err)
					return
				}
				hc := &contexthttp.HttpContext{
					Request: req,
					Params:  map[string]any{},
				}
				_, _ = strategy.Execute(&RequestExecutor{
					hc:             hc,
					filter:         filter,
					clusterName:    clusterName,
					clusterManager: clusterManager,
					cooldowns:      filter.cooldowns,
				})
			}
		}()
	}

	close(start)
	wg.Wait()

	for _, endpoint := range endpoints {
		assert.Equal(t, map[string]string{"static": "value"}, endpoint.Metadata)
		lastFailure, _, ok := filter.cooldowns.lastFailureWithCurrentTTL(clusterName, endpoint)
		assert.True(t, ok)
		assert.False(t, lastFailure.IsZero())
	}
}

func TestRequestExecutorEndpointInCooldownClearsExpiredCooldownFromProxyStore(t *testing.T) {
	clusterName := "llm-expired-cooldown"
	endpoint := testLLMEndpoint("ep-1", 18082)
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}
	store.nowFn = func() time.Time { return time.Now().Add(-time.Hour) }
	store.markFailure(clusterName, endpoint)
	store.nowFn = time.Now

	assert.False(t, executor.endpointInCooldown(endpoint))

	_, _, ok := store.lastFailureWithCurrentTTL(clusterName, endpoint)
	assert.False(t, ok)
}

func TestRequestExecutorMarkEndpointCooldownStoresCooldownInProxyStore(t *testing.T) {
	clusterName := "llm-mark-cooldown"
	endpoint := testLLMEndpoint("ep-1", 18083)
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}

	executor.markEndpointCooldown(endpoint)

	lastFailure, _, ok := store.lastFailureWithCurrentTTL(clusterName, endpoint)
	assert.True(t, ok)
	assert.False(t, lastFailure.IsZero())
}

func TestRequestExecutorCooldownIsIsolatedByEndpointAddress(t *testing.T) {
	clusterName := "llm-address-cooldown"
	oldEndpoint := testLLMEndpoint("ep-1", 18084)
	movedEndpoint := testLLMEndpoint("ep-1", 18085)
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}

	executor.markEndpointCooldown(oldEndpoint)

	assert.True(t, executor.endpointInCooldown(oldEndpoint))
	assert.False(t, executor.endpointInCooldown(movedEndpoint))
	_, _, ok := store.lastFailureWithCurrentTTL(clusterName, movedEndpoint)
	assert.False(t, ok)
}

func TestRequestExecutorCooldownIsIsolatedByEndpointCredential(t *testing.T) {
	clusterName := "llm-credential-cooldown"
	oldEndpoint := testLLMEndpoint("ep-1", 18088)
	replacement := testLLMEndpoint("ep-1", 18088)
	replacement.LLMMeta.APIKey = "fixed-key"
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}
	executor.markEndpointCooldown(oldEndpoint)

	assert.True(t, executor.endpointInCooldown(oldEndpoint))
	assert.False(t, executor.endpointInCooldown(replacement))
	_, _, ok := store.lastFailureWithCurrentTTL(clusterName, replacement)
	assert.False(t, ok)
}

func TestRequestExecutorCooldownSurvivesNonIdentityLLMConfigChanges(t *testing.T) {
	clusterName := "llm-policy-cooldown"
	oldEndpoint := testLLMEndpoint("ep-1", 18089)
	oldEndpoint.LLMMeta.APIKey = "same-key"
	oldEndpoint.LLMMeta.HealthCheckInterval = 10
	replacement := testLLMEndpoint("ep-1", 18089)
	replacement.Name = "renamed-endpoint"
	replacement.Metadata["dynamic"] = "value"
	replacement.LLMMeta.APIKey = "same-key"
	replacement.LLMMeta.HealthCheckInterval = 60000
	replacement.LLMMeta.RetryPolicy = model.RetryPolicy{
		Name: model.RetryerCountBased,
		Config: map[string]any{
			"attempts": 2,
		},
	}
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}
	store.nowFn = func() time.Time { return time.Now().Add(-50 * time.Millisecond) }
	store.markFailure(clusterName, oldEndpoint)
	store.nowFn = time.Now

	assert.True(t, executor.endpointInCooldown(replacement))
}

func TestCooldownStoreLazySweepKeepsEntryAfterEndpointIntervalExtends(t *testing.T) {
	clusterName := "llm-extended-cooldown"
	oldEndpoint := testLLMEndpoint("ep-1", 18090)
	oldEndpoint.LLMMeta.APIKey = "same-key"
	oldEndpoint.LLMMeta.HealthCheckInterval = 10
	replacement := testLLMEndpoint("ep-1", 18090)
	replacement.LLMMeta.APIKey = "same-key"
	replacement.LLMMeta.HealthCheckInterval = 60000
	activeEndpoint := testLLMEndpoint("ep-2", 18091)
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}
	store.nowFn = func() time.Time { return time.Now().Add(-50 * time.Millisecond) }
	store.markFailure(clusterName, oldEndpoint)
	store.nowFn = time.Now

	assert.True(t, executor.endpointInCooldown(replacement))
	_, _, _ = store.lastFailureWithCurrentTTL(clusterName, activeEndpoint)
	store.mu.Lock()
	_, ok := store.lastFailureByEndpoint[newCooldownKey(clusterName, replacement)]
	store.mu.Unlock()
	assert.True(t, ok)
}

func TestLegacyEndpointHealthMetadataKeysRemainExported(t *testing.T) {
	assert.Equal(t, "LLMUnhealthy", LLMUnhealthyKey)
	assert.Equal(t, "HealthyCheckTime", HealthyCheckTimeKey)
}

func TestCooldownStoreLazySweepRemovesExpiredChurnedEndpointEntry(t *testing.T) {
	clusterName := "llm-churn-cooldown"
	oldEndpoint := testLLMEndpoint("ep-1", 18084)
	movedEndpoint := testLLMEndpoint("ep-1", 18085)
	activeEndpoint := testLLMEndpoint("ep-2", 18086)
	store := newCooldownStore()

	store.nowFn = func() time.Time { return time.Now().Add(-time.Hour) }
	store.markFailure(clusterName, oldEndpoint)
	store.nowFn = time.Now
	store.markFailure(clusterName, movedEndpoint)

	store.mu.Lock()
	_, oldExistsAfterMove := store.lastFailureByEndpoint[newCooldownKey(clusterName, oldEndpoint)]
	_, movedExists := store.lastFailureByEndpoint[newCooldownKey(clusterName, movedEndpoint)]
	store.mu.Unlock()
	assert.True(t, oldExistsAfterMove)
	assert.True(t, movedExists)

	store.mu.Lock()
	store.lastSweep = time.Now().Add(-cooldownStoreSweepAfter - time.Millisecond)
	store.mu.Unlock()
	store.lastFailureWithCurrentTTL(clusterName, activeEndpoint)

	store.mu.Lock()
	_, oldExistsAfterUnrelatedSweep := store.lastFailureByEndpoint[newCooldownKey(clusterName, oldEndpoint)]
	store.mu.Unlock()
	assert.False(t, oldExistsAfterUnrelatedSweep)
}

func TestCooldownStoreLazySweepRemovesExpiredEndpointFromDifferentCluster(t *testing.T) {
	expiredEndpoint := testLLMEndpoint("ep-1", 18092)
	activeEndpoint := testLLMEndpoint("ep-2", 18093)
	store := newCooldownStore()

	store.nowFn = func() time.Time { return time.Now().Add(-time.Hour) }
	store.markFailure("old-cluster", expiredEndpoint)
	store.nowFn = time.Now
	store.mu.Lock()
	store.lastSweep = time.Now().Add(-cooldownStoreSweepAfter - time.Millisecond)
	store.mu.Unlock()
	store.lastFailureWithCurrentTTL("active-cluster", activeEndpoint)

	store.mu.Lock()
	_, expiredExists := store.lastFailureByEndpoint[newCooldownKey("old-cluster", expiredEndpoint)]
	store.mu.Unlock()
	assert.False(t, expiredExists)
}

func TestCooldownStoreEvictsOldestEntryWhenCapacityExceeded(t *testing.T) {
	store := newCooldownStore()
	now := time.Now()
	current := now
	store.nowFn = func() time.Time { return current }
	oldestEndpoint := testLLMEndpoint("ep-0", 19000)

	for i := 0; i < maxCooldownStoreEntries; i++ {
		endpoint := testLLMEndpoint(fmt.Sprintf("ep-%d", i), 19000+i)
		if i == 0 {
			oldestEndpoint = endpoint
		}
		current = now.Add(time.Duration(i) * time.Millisecond)
		store.markFailure("capacity-cluster", endpoint)
	}

	newestEndpoint := testLLMEndpoint("ep-new", 21000)
	current = now.Add(time.Hour)
	store.markFailure("capacity-cluster", newestEndpoint)

	store.mu.Lock()
	_, oldestExists := store.lastFailureByEndpoint[newCooldownKey("capacity-cluster", oldestEndpoint)]
	_, newestExists := store.lastFailureByEndpoint[newCooldownKey("capacity-cluster", newestEndpoint)]
	entryCount := len(store.lastFailureByEndpoint)
	store.mu.Unlock()

	assert.False(t, oldestExists)
	assert.True(t, newestExists)
	assert.Equal(t, maxCooldownStoreEntries, entryCount)
}

// TestCooldownStoreRefreshUpdatesRecency verifies that re-failing an existing
// endpoint moves it to the newest side of the LRU, so a later eviction drops a
// genuinely older entry instead of the just-refreshed one.
func TestCooldownStoreRefreshUpdatesRecency(t *testing.T) {
	store := newCooldownStore()
	now := time.Now()
	current := now
	store.nowFn = func() time.Time { return current }

	first := testLLMEndpoint("ep-first", 19000)
	second := testLLMEndpoint("ep-second", 19001)
	store.markFailure("recency-cluster", first)
	current = now.Add(time.Millisecond)
	store.markFailure("recency-cluster", second)

	// Refresh the first endpoint so it becomes the most recently failed.
	current = now.Add(2 * time.Millisecond)
	store.markFailure("recency-cluster", first)

	store.mu.Lock()
	front := store.recencyOrder.Front().Value.(*cooldownEntry)
	back := store.recencyOrder.Back().Value.(*cooldownEntry)
	listLen := store.recencyOrder.Len()
	mapLen := len(store.lastFailureByEndpoint)
	store.mu.Unlock()

	assert.Equal(t, newCooldownKey("recency-cluster", second), front.key, "least-recent should be the un-refreshed entry")
	assert.Equal(t, newCooldownKey("recency-cluster", first), back.key, "most-recent should be the refreshed entry")
	assert.Equal(t, 2, listLen)
	assert.Equal(t, mapLen, listLen, "map and recency list must stay in sync")
}

// TestCooldownStoreSweepRemovesMapAndListState verifies the lazy TTL sweep
// drops an expired entry from both the map and the recency list, leaving no
// stale list element behind.
func TestCooldownStoreSweepRemovesMapAndListState(t *testing.T) {
	clusterName := "sweep-cluster"
	expiredEndpoint := testLLMEndpoint("ep-expired", 19000)
	activeEndpoint := testLLMEndpoint("ep-active", 19001)
	store := newCooldownStore()

	store.nowFn = func() time.Time { return time.Now().Add(-time.Hour) }
	store.markFailure(clusterName, expiredEndpoint)
	store.nowFn = time.Now
	store.mu.Lock()
	store.lastSweep = time.Now().Add(-cooldownStoreSweepAfter - time.Millisecond)
	store.mu.Unlock()

	// Touching an unrelated endpoint triggers the lazy sweep.
	store.lastFailureWithCurrentTTL(clusterName, activeEndpoint)

	store.mu.Lock()
	_, expiredExists := store.lastFailureByEndpoint[newCooldownKey(clusterName, expiredEndpoint)]
	listLen := store.recencyOrder.Len()
	mapLen := len(store.lastFailureByEndpoint)
	store.mu.Unlock()

	assert.False(t, expiredExists)
	assert.Equal(t, 0, listLen, "expired entry must be removed from the recency list, not just the map")
	assert.Equal(t, mapLen, listLen, "map and recency list must stay in sync")
}

// TestCooldownStoreDeleteExpiredLeavesNoStaleListElement verifies that clearing
// an expired cooldown via the request path removes both the map entry and its
// recency list element.
func TestCooldownStoreDeleteExpiredLeavesNoStaleListElement(t *testing.T) {
	clusterName := "delete-expired-cluster"
	endpoint := testLLMEndpoint("ep-1", 19000)
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}
	store.nowFn = func() time.Time { return time.Now().Add(-time.Hour) }
	store.markFailure(clusterName, endpoint)
	store.nowFn = time.Now

	// endpointInCooldown observes the entry as expired and deletes it.
	assert.False(t, executor.endpointInCooldown(endpoint))

	store.mu.Lock()
	mapLen := len(store.lastFailureByEndpoint)
	listLen := store.recencyOrder.Len()
	store.mu.Unlock()

	assert.Equal(t, 0, mapLen)
	assert.Equal(t, 0, listLen, "deleting an expired cooldown must not leave a stale list element")
}

func TestStrategyExecuteIgnoresUnhealthyPreferredEndpoint(t *testing.T) {
	clusterName := "llm-preferred-health"
	healthyEndpoint := testLLMEndpoint("ep-1", 18086)
	preferredEndpoint := testLLMEndpoint("ep-2", 18087)
	preferredEndpoint.UnHealthy = true
	clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{
			Clusters: []*model.ClusterConfig{{
				Name:      clusterName,
				LbStr:     model.LoadBalancerRoundRobin,
				Endpoints: []*model.Endpoint{healthyEndpoint, preferredEndpoint},
			}},
		},
	})

	var attemptedHost string
	filter := &Filter{
		client: http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				attemptedHost = req.URL.Host
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Body:       http.NoBody,
				}, nil
			}),
		},
		scheme:    "http",
		cooldowns: newCooldownStore(),
	}
	req, err := http.NewRequest(http.MethodPost, "http://example.com/v1/chat/completions", http.NoBody)
	if !assert.NoError(t, err) {
		return
	}
	hc := &contexthttp.HttpContext{
		Request: req,
		Params: map[string]any{
			llmPreferredEndpointIDKey: preferredEndpoint.ID,
		},
	}

	resp, err := (&Strategy{}).Execute(&RequestExecutor{
		hc:             hc,
		filter:         filter,
		clusterName:    clusterName,
		clusterManager: clusterManager,
		cooldowns:      filter.cooldowns,
	})

	assert.NoError(t, err)
	if assert.NotNil(t, resp) {
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	}
	assert.Equal(t, healthyEndpoint.Address.GetAddress(), attemptedHost)
}

func testLLMEndpoint(id string, port int) *model.Endpoint {
	return &model.Endpoint{
		ID:       id,
		Name:     "endpoint-" + id,
		Metadata: map[string]string{"static": "value"},
		Address: model.SocketAddress{
			Address: "127.0.0.1",
			Port:    port,
		},
		LLMMeta: &model.LLMMeta{
			RetryPolicy: model.RetryPolicy{
				Name: model.RetryerNoRetry,
			},
			Fallback:            true,
			HealthCheckInterval: 60000,
		},
	}
}

func BenchmarkCooldown_EndpointInCooldown(b *testing.B) {
	const clusterName = "llm-cooldown-bench"
	const endpointCount = 100
	// Keep the cooldown TTL far longer than any -benchtime run so every
	// iteration stays on the intended in-cooldown hot path. Otherwise entries
	// could expire mid-benchmark and shift measurement onto the delete+log path.
	const cooldownTTLMillis = int64(24 * time.Hour / time.Millisecond)
	store := newCooldownStore()
	executor := &RequestExecutor{
		clusterName: clusterName,
		cooldowns:   store,
	}
	endpoints := make([]*model.Endpoint, endpointCount)
	for i := range endpoints {
		endpoint := testLLMEndpoint(fmt.Sprintf("ep-%d", i), 19000+i)
		endpoint.LLMMeta.APIKey = fmt.Sprintf("api-key-%d", i)
		endpoint.LLMMeta.HealthCheckInterval = cooldownTTLMillis
		endpoints[i] = endpoint
		store.markFailure(clusterName, endpoint)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		executor.endpointInCooldown(endpoints[i%endpointCount])
	}
}

func TestStrategyExecutePropagatesContextCancellationAndSkipsFallback(t *testing.T) {
	clusterName := "llm-context-cancel"
	ep1 := testLLMEndpoint("ep-1", 18101)
	ep2 := testLLMEndpoint("ep-2", 18102)
	clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{
			Clusters: []*model.ClusterConfig{{
				Name:      clusterName,
				LbStr:     model.LoadBalancerRoundRobin,
				Endpoints: []*model.Endpoint{ep1, ep2},
			}},
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0
	var observedCtxErr error
	f := &Filter{
		client: http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				attempts++
				cancel()
				observedCtxErr = req.Context().Err()
				return nil, req.Context().Err()
			}),
		},
		scheme:    "http",
		cooldowns: newCooldownStore(),
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://example.com/v1/chat/completions", http.NoBody)
	if !assert.NoError(t, err) {
		return
	}
	hc := &contexthttp.HttpContext{
		Request: req,
		Params:  map[string]any{},
	}
	executor := &RequestExecutor{
		hc:             hc,
		filter:         f,
		clusterName:    clusterName,
		clusterManager: clusterManager,
		cooldowns:      f.cooldowns,
	}

	resp, err := (&Strategy{}).Execute(executor)
	assert.Nil(t, resp)
	assert.ErrorIs(t, err, context.Canceled)
	assert.ErrorIs(t, observedCtxErr, context.Canceled)
	assert.Equal(t, 1, attempts, "should not fallback after client context cancellation")
	assert.False(t, executor.endpointInCooldown(ep1), "client cancellation must not mark healthy endpoint in cooldown")
}

func TestStrategyExecuteRecordsAttemptsWithoutSendingRequest(t *testing.T) {
	for _, reason := range []string{"no endpoint", "canceled", "deadline exceeded"} {
		t.Run(reason, func(t *testing.T) {
			ctx := context.Background()
			var wantErr error
			endpoints := []*model.Endpoint{testLLMEndpoint("ep-1", 18101)}
			switch reason {
			case "no endpoint":
				endpoints = nil
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				wantErr = context.Canceled
			case "deadline exceeded":
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
				wantErr = context.DeadlineExceeded
			}
			clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
				StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
					Name: t.Name(), LbStr: model.LoadBalancerRoundRobin, Endpoints: endpoints,
				}}},
			})
			f := &Filter{client: http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("must not send a request without an endpoint or with an expired context")
				return nil, errors.New("unexpected request")
			})}}
			hc := &contexthttp.HttpContext{Request: httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)}
			if !assert.NotPanics(t, func() {
				resp, err := (&Strategy{}).Execute(&RequestExecutor{
					hc: hc, filter: f, clusterName: t.Name(), clusterManager: clusterManager,
				})
				assert.Nil(t, resp)
				assert.Error(t, err)
				if wantErr != nil {
					assert.ErrorIs(t, err, wantErr)
				}
			}) {
				return
			}
			attempts, ok := hc.Params[LLMUpstreamAttemptsKey].([]UpstreamAttempt)
			assert.True(t, ok, "record an empty attempt list even when Params was nil")
			assert.Empty(t, attempts)
		})
	}
}

func TestStrategyExecuteDiscardsResponseWhenContextEnds(t *testing.T) {
	for _, idleTimeout := range []time.Duration{0, time.Second} {
		for _, fallback := range []bool{false, true} {
			t.Run(fmt.Sprintf("idle=%s/fallback=%t", idleTimeout, fallback), func(t *testing.T) {
				ep1 := testLLMEndpoint("ep-1", 18101)
				ep2 := testLLMEndpoint("ep-2", 18102)
				ep1.LLMMeta.Fallback = fallback
				if !fallback {
					ep1.LLMMeta.RetryPolicy = model.RetryPolicy{
						Name: model.RetryerCountBased, Config: map[string]any{"times": 1},
					}
				}
				clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
					StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
						Name: t.Name(), LbStr: model.LoadBalancerRoundRobin, Endpoints: []*model.Endpoint{ep1, ep2},
					}}},
				})
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				body := &countingReadCloser{ReadCloser: io.NopCloser(strings.NewReader("stale error"))}
				calls := 0
				f := &Filter{
					scheme: "http", streamIdleTimeout: idleTimeout, cooldowns: newCooldownStore(),
					client: http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
						calls++
						cancel()
						return &http.Response{StatusCode: http.StatusInternalServerError, Body: body}, nil
					})},
				}
				hc := &contexthttp.HttpContext{
					Request: httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx),
					Params:  map[string]any{llmPreferredEndpointIDKey: ep1.ID},
				}
				executor := &RequestExecutor{
					hc: hc, filter: f, clusterName: t.Name(), clusterManager: clusterManager, cooldowns: f.cooldowns,
				}
				resp, err := (&Strategy{}).Execute(executor)
				assert.Nil(t, resp, "do not pass a stale response to the downstream after cancellation")
				assert.ErrorIs(t, err, context.Canceled)
				assert.Equal(t, 1, calls, "do not retry or fall back after cancellation")
				assert.Equal(t, int32(1), body.closes.Load(), "release the last response on cancellation")
				assert.False(t, executor.endpointInCooldown(ep1), "cancellation must not penalize the endpoint")
			})
		}
	}
}

func TestFilterDecodeForwardsFallbackRateLimitAfterEarlierTimeout(t *testing.T) {
	const clusterName = "llm-fallback-rate-limit-after-timeout"
	firstEndpoint := testLLMEndpoint("ep-timeout", 18101)
	firstEndpoint.LLMMeta.Fallback = true
	fallbackEndpoint := testLLMEndpoint("ep-rate-limited", 18102)
	fallbackEndpoint.LLMMeta.Fallback = false
	clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
			Name: clusterName, LbStr: model.LoadBalancerRoundRobin,
			Endpoints: []*model.Endpoint{firstEndpoint, fallbackEndpoint},
		}}},
	})

	const responseBody = `{"error":"rate limited"}`
	upstreamBody := &countingReadCloser{ReadCloser: io.NopCloser(strings.NewReader(responseBody))}
	calls := 0
	f := &Filter{
		scheme:            "http",
		strategy:          &Strategy{},
		clusterManager:    clusterManager,
		streamIdleTimeout: time.Second,
		cooldowns:         newCooldownStore(),
		client: http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return nil, context.DeadlineExceeded
			}
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": {"30"}, "Content-Type": {"application/json"}},
				Body:       upstreamBody,
			}, nil
		})},
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	writer := httptest.NewRecorder()
	hc := &contexthttp.HttpContext{
		Request: req,
		Writer:  writer,
		Route:   &model.RouteAction{Cluster: clusterName},
		Params:  map[string]any{llmPreferredEndpointIDKey: firstEndpoint.ID},
	}

	f.Decode(hc)

	assert.Equal(t, 2, calls, "try the fallback endpoint after the first endpoint times out")
	assert.False(t, hc.LocalReply(), "the earlier endpoint timeout must not replace a later upstream response")
	assert.Zero(t, writer.Body.Len(), "Decode must leave the upstream response to the response writer")
	response, ok := hc.SourceResp.(*http.Response)
	if !assert.True(t, ok, "forward the fallback endpoint's response") {
		return
	}
	assert.Equal(t, http.StatusTooManyRequests, response.StatusCode)
	assert.Equal(t, "30", response.Header.Get("Retry-After"))
	assert.Zero(t, upstreamBody.closes.Load(), "keep the body open for the downstream response writer")

	body, err := io.ReadAll(response.Body)
	assert.NoError(t, err)
	assert.Equal(t, responseBody, string(body))
	assert.NoError(t, response.Body.Close())
	assert.Equal(t, int32(1), upstreamBody.closes.Load(), "the downstream must close the fallback body exactly once")
}

func TestFilterDecodeMapsExecutionErrors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		contextErr  error
		assemblyErr error
		requestErr  error
		wantStatus  int
	}{
		{name: "deadline before first attempt", contextErr: context.DeadlineExceeded, wantStatus: http.StatusGatewayTimeout},
		{name: "wrapped deadline", assemblyErr: fmt.Errorf("prepare body: %w", context.DeadlineExceeded), wantStatus: http.StatusGatewayTimeout},
		{name: "joined deadline", assemblyErr: errors.Join(errors.New("other failure"), context.DeadlineExceeded), wantStatus: http.StatusGatewayTimeout},
		{name: "url timeout", requestErr: &net.DNSError{Err: "timeout", IsTimeout: true}, wantStatus: http.StatusGatewayTimeout},
		{name: "network failure", requestErr: errors.New("connection refused"), wantStatus: http.StatusServiceUnavailable},
		{name: "client cancellation", contextErr: context.Canceled, wantStatus: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ep := testLLMEndpoint("ep-1", 18101)
			ep.LLMMeta.Fallback = false
			clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
				StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
					Name: t.Name(), LbStr: model.LoadBalancerRoundRobin, Endpoints: []*model.Endpoint{ep},
				}}},
			})
			ctx := context.Background()
			if tc.contextErr != nil {
				var cancel context.CancelFunc
				if tc.contextErr == context.Canceled {
					ctx, cancel = context.WithCancel(ctx)
					cancel()
				} else {
					ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				}
				defer cancel()
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
			if tc.assemblyErr != nil {
				req.GetBody = func() (io.ReadCloser, error) { return nil, tc.assemblyErr }
			}
			writer := httptest.NewRecorder()
			hc := &contexthttp.HttpContext{Request: req, Writer: writer, Route: &model.RouteAction{Cluster: t.Name()}, Params: map[string]any{}}
			f := &Filter{
				scheme: "http", strategy: &Strategy{}, clusterManager: clusterManager,
				client: http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					if tc.requestErr == nil {
						t.Error("context or assembly failure must not reach the upstream")
					}
					return nil, tc.requestErr
				})},
			}
			f.Decode(hc)
			assert.Equal(t, tc.wantStatus, writer.Code)
			assert.True(t, hc.LocalReply())
			assert.Nil(t, hc.SourceResp)
		})
	}
}

func TestStrategyExecuteClonesHeadersAcrossFallback(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		fallbackAPIKey            string
		wantFallbackAuthorization string
	}{
		{name: "fallback has API key", fallbackAPIKey: "key-2", wantFallbackAuthorization: "Bearer key-2"},
		{name: "fallback has no API key", wantFallbackAuthorization: "Bearer client-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clusterName := t.Name()
			ep1 := testLLMEndpoint("ep-1", 18103)
			ep1.LLMMeta.APIKey = "key-1"
			ep2 := testLLMEndpoint("ep-2", 18104)
			ep2.LLMMeta.APIKey = tc.fallbackAPIKey
			clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
				StaticResources: model.StaticResources{
					Clusters: []*model.ClusterConfig{{
						Name: clusterName, LbStr: model.LoadBalancerRoundRobin, Endpoints: []*model.Endpoint{ep1, ep2},
					}},
				},
			})

			var seenAuth []string
			var seenCustom []string
			f := &Filter{
				client: http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						seenAuth = append(seenAuth, req.Header.Get("Authorization"))
						seenCustom = append(seenCustom, req.Header.Get("X-Custom"))
						if len(seenAuth) == 1 {
							return &http.Response{
								StatusCode: http.StatusInternalServerError,
								Status:     "500 Internal Server Error",
								Body:       http.NoBody,
							}, nil
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Status:     "200 OK",
							Body:       http.NoBody,
						}, nil
					}),
				},
				scheme:    "http",
				cooldowns: newCooldownStore(),
			}

			req, err := http.NewRequest(http.MethodPost, "http://example.com/v1/chat/completions", http.NoBody)
			if !assert.NoError(t, err) {
				return
			}
			req.Header.Set("Authorization", "Bearer client-token")
			req.Header.Set("X-Custom", "keep-me")
			hc := &contexthttp.HttpContext{
				Request: req,
				Params:  map[string]any{},
			}

			resp, err := (&Strategy{}).Execute(&RequestExecutor{
				hc: hc, filter: f, clusterName: clusterName, clusterManager: clusterManager, cooldowns: f.cooldowns,
			})
			assert.NoError(t, err)
			if assert.NotNil(t, resp) {
				assert.Equal(t, http.StatusOK, resp.StatusCode)
			}
			assert.Equal(t, []string{"Bearer key-1", tc.wantFallbackAuthorization}, seenAuth)
			assert.Equal(t, []string{"keep-me", "keep-me"}, seenCustom)
			assert.Equal(t, "Bearer client-token", req.Header.Get("Authorization"), "original request Authorization header must not be mutated")
			assert.Empty(t, req.Header.Get("User-Agent"), "original request User-Agent header must not be mutated")
		})
	}
}

func TestStrategyExecuteClosesDiscardedResponseBodies(t *testing.T) {
	for _, idleTimeout := range []time.Duration{0, time.Second} {
		for _, fallback := range []bool{false, true} {
			t.Run(fmt.Sprintf("idle=%s/fallback=%t", idleTimeout, fallback), func(t *testing.T) {
				clusterName := t.Name()
				ep1 := testLLMEndpoint("ep-1", 18105)
				ep2 := testLLMEndpoint("ep-2", 18106)
				ep1.LLMMeta.Fallback = fallback
				if !fallback {
					ep1.LLMMeta.RetryPolicy = model.RetryPolicy{
						Name:   model.RetryerCountBased,
						Config: map[string]any{"times": 1},
					}
				}
				clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
					StaticResources: model.StaticResources{
						Clusters: []*model.ClusterConfig{{
							Name:      clusterName,
							LbStr:     model.LoadBalancerRoundRobin,
							Endpoints: []*model.Endpoint{ep1, ep2},
						}},
					},
				})

				first := &countingReadCloser{ReadCloser: io.NopCloser(strings.NewReader("discarded error"))}
				final := &countingReadCloser{ReadCloser: io.NopCloser(strings.NewReader("final error"))}
				var firstCtx context.Context
				calls := 0
				f := &Filter{
					scheme:            "http",
					streamIdleTimeout: idleTimeout,
					cooldowns:         newCooldownStore(),
					client: http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						calls++
						body := first
						if calls == 1 {
							firstCtx = req.Context()
						} else {
							assert.Equal(t, int32(1), first.closes.Load(), "close discarded body before the next request")
							if idleTimeout > 0 {
								assert.ErrorIs(t, firstCtx.Err(), context.Canceled, "release the discarded attempt context")
							}
							body = final
						}
						return &http.Response{StatusCode: http.StatusInternalServerError, Body: body}, nil
					})},
				}
				req := httptest.NewRequest(http.MethodPost, "http://example.com/v1/chat/completions", nil)
				hc := &contexthttp.HttpContext{Request: req, Params: map[string]any{llmPreferredEndpointIDKey: ep1.ID}}
				resp, err := (&Strategy{}).Execute(&RequestExecutor{
					hc: hc, filter: f, clusterName: clusterName,
					clusterManager: clusterManager, cooldowns: f.cooldowns,
				})
				assert.Error(t, err)
				assert.Equal(t, 2, calls)
				if !assert.NotNil(t, resp) {
					return
				}
				assert.Zero(t, final.closes.Load(), "keep the final response readable by the downstream")
				body, readErr := io.ReadAll(resp.Body)
				assert.NoError(t, readErr)
				assert.Equal(t, "final error", string(body))
				assert.NoError(t, resp.Body.Close())
				assert.Equal(t, int32(1), first.closes.Load())
				assert.Equal(t, int32(1), final.closes.Load())
			})
		}
	}
}

func TestFilterFactoryApplyStreamingTimeouts(t *testing.T) {
	t.Run("legacy timeout preserved when streaming timeouts unset", func(t *testing.T) {
		factory := &FilterFactory{
			cfg: &Config{
				Scheme:  "http",
				Timeout: 5 * time.Second,
			},
		}
		assert.NoError(t, factory.Apply())
		assert.Equal(t, 5*time.Second, factory.client.Timeout)
		tr, ok := factory.client.Transport.(*http.Transport)
		if assert.True(t, ok) {
			assert.Zero(t, tr.ResponseHeaderTimeout)
		}
	})

	t.Run("responseHeaderTimeout disables the total timeout and bounds transport phases", func(t *testing.T) {
		factory := &FilterFactory{
			cfg: &Config{
				Scheme:                "http",
				Timeout:               5 * time.Second,
				ResponseHeaderTimeout: 100 * time.Millisecond,
				StreamIdleTimeout:     200 * time.Millisecond,
			},
		}
		assert.NoError(t, factory.Apply())
		assert.Zero(t, factory.client.Timeout, "streaming phase timeouts allow long-lived streams")
		tr, ok := factory.client.Transport.(*http.Transport)
		if assert.True(t, ok) {
			assert.Equal(t, 100*time.Millisecond, tr.ResponseHeaderTimeout)
			assert.NotNil(t, tr.DialContext, "TCP dialing must have an explicit bound")
			assert.Positive(t, tr.TLSHandshakeTimeout, "TLS handshakes must have an explicit bound")
		}
	})

	t.Run("streamIdleTimeout uses the legacy timeout while waiting for headers", func(t *testing.T) {
		factory := &FilterFactory{
			cfg: &Config{
				Scheme:            "http",
				Timeout:           5 * time.Second,
				StreamIdleTimeout: 200 * time.Millisecond,
			},
		}
		assert.NoError(t, factory.Apply())
		assert.Zero(t, factory.client.Timeout, "streaming phase timeouts allow long-lived streams")
		tr, ok := factory.client.Transport.(*http.Transport)
		if assert.True(t, ok) {
			assert.Equal(t, 5*time.Second, tr.ResponseHeaderTimeout)
			assert.NotNil(t, tr.DialContext)
			assert.Positive(t, tr.TLSHandshakeTimeout)
		}
	})

	t.Run("streamIdleTimeout bounds headers when no legacy timeout is configured", func(t *testing.T) {
		factory := &FilterFactory{
			cfg: &Config{
				Scheme:            "http",
				StreamIdleTimeout: 200 * time.Millisecond,
			},
		}
		assert.NoError(t, factory.Apply())
		assert.Zero(t, factory.client.Timeout)
		tr, ok := factory.client.Transport.(*http.Transport)
		if assert.True(t, ok) {
			assert.Equal(t, 200*time.Millisecond, tr.ResponseHeaderTimeout)
		}
	})

	t.Run("negative timeouts are rejected", func(t *testing.T) {
		for _, cfg := range []*Config{
			{Scheme: "http", Timeout: -time.Second},
			{Scheme: "http", ResponseHeaderTimeout: -time.Second},
			{Scheme: "http", StreamIdleTimeout: -time.Second},
		} {
			factory := &FilterFactory{cfg: cfg}
			assert.Error(t, factory.Apply())
		}
	})
}

func TestFilterFactoryNegotiatesHTTP2(t *testing.T) {
	for _, cfg := range []*Config{
		{Scheme: "https", Timeout: 5 * time.Second},
		{Scheme: "https", ResponseHeaderTimeout: time.Second},
		{Scheme: "https", StreamIdleTimeout: time.Second},
	} {
		t.Run(fmt.Sprintf("timeout=%s/header=%s/idle=%s", cfg.Timeout, cfg.ResponseHeaderTimeout, cfg.StreamIdleTimeout), func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, r.Proto)
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			defer srv.Close()

			factory := &FilterFactory{cfg: cfg}
			if !assert.NoError(t, factory.Apply()) {
				return
			}
			tr := factory.client.Transport.(*http.Transport)
			defer tr.CloseIdleConnections()
			assert.Nil(t, tr.Proxy, "keep environment proxy settings out of the upstream transport")
			roots := x509.NewCertPool()
			roots.AddCert(srv.Certificate())
			tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}

			resp, err := factory.client.Get(srv.URL)
			if !assert.NoError(t, err) {
				return
			}
			defer resp.Body.Close()
			assert.Equal(t, 2, resp.ProtoMajor, "HTTPS upstreams must retain HTTP/2 support")
			body, err := io.ReadAll(resp.Body)
			assert.NoError(t, err)
			assert.Equal(t, "HTTP/2.0", string(body), "the upstream must receive the request over HTTP/2")
		})
	}
}

func TestFilterDecodeAllowsUnaryHeaderWaitBeyondStreamIdleTimeout(t *testing.T) {
	const responseBody = `{"choices":[{"text":"complete"}]}`
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"stream":false}`, string(body))
		// Unary generation takes longer than the body-read idle timeout before
		// it can send headers. The configured legacy timeout allows this wait.
		timer := time.NewTimer(100 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, responseBody)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if !assert.NoError(t, err) {
		return
	}
	port, err := strconv.Atoi(u.Port())
	if !assert.NoError(t, err) {
		return
	}
	ep := testLLMEndpoint("ep-unary", port)
	ep.LLMMeta.Fallback = false
	clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{Clusters: []*model.ClusterConfig{{
			Name: t.Name(), LbStr: model.LoadBalancerRoundRobin, Endpoints: []*model.Endpoint{ep},
		}}},
	})
	factory := &FilterFactory{cfg: &Config{
		Scheme: "http", Timeout: 2 * time.Second, StreamIdleTimeout: 20 * time.Millisecond,
	}}
	if !assert.NoError(t, factory.Apply()) {
		return
	}
	defer factory.client.CloseIdleConnections()
	f := &Filter{
		client: factory.client, scheme: factory.cfg.Scheme, streamIdleTimeout: factory.cfg.StreamIdleTimeout,
		strategy: &Strategy{}, clusterManager: clusterManager, cooldowns: newCooldownStore(),
	}
	hc := &contexthttp.HttpContext{
		Request: httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"stream":false}`)),
		Writer:  httptest.NewRecorder(),
		Route:   &model.RouteAction{Cluster: t.Name()},
	}
	f.Decode(hc)

	assert.False(t, hc.LocalReply(), "allow the unary response to finish within the legacy header-wait bound")
	resp, ok := hc.SourceResp.(*http.Response)
	if !assert.True(t, ok, "forward the unary response") {
		return
	}
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	assert.NoError(t, err)
	assert.Equal(t, responseBody, string(body))
	assert.Equal(t, int32(1), calls.Load(), "do not retry a unary response that is still being generated")
}

func TestStreamingTimeoutsEndToEnd(t *testing.T) {
	executeAgainstServer := func(t *testing.T, srv *httptest.Server, cfg *Config) (*http.Response, error) {
		t.Helper()
		u, err := url.Parse(srv.URL)
		if !assert.NoError(t, err) {
			return nil, err
		}
		port, err := strconv.Atoi(u.Port())
		if !assert.NoError(t, err) {
			return nil, err
		}
		ep := testLLMEndpoint("ep-stream", port)
		ep.LLMMeta.Fallback = false
		clusterName := "llm-stream-e2e-" + t.Name()
		clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
			StaticResources: model.StaticResources{
				Clusters: []*model.ClusterConfig{{
					Name:      clusterName,
					LbStr:     model.LoadBalancerRoundRobin,
					Endpoints: []*model.Endpoint{ep},
				}},
			},
		})
		factory := &FilterFactory{cfg: cfg, cooldowns: newCooldownStore()}
		if !assert.NoError(t, factory.Apply()) {
			return nil, errors.New("apply failed")
		}
		f := &Filter{
			client:            factory.client,
			scheme:            factory.cfg.Scheme,
			streamIdleTimeout: factory.cfg.StreamIdleTimeout,
			strategy:          &Strategy{},
			clusterManager:    clusterManager,
			cooldowns:         factory.cooldowns,
		}
		req, err := http.NewRequest(http.MethodPost, "http://example.com/v1/chat/completions", http.NoBody)
		if !assert.NoError(t, err) {
			return nil, err
		}
		hc := &contexthttp.HttpContext{Request: req, Params: map[string]any{}}
		return f.strategy.Execute(&RequestExecutor{
			hc:             hc,
			filter:         f,
			clusterName:    clusterName,
			clusterManager: clusterManager,
			cooldowns:      f.cooldowns,
		})
	}

	t.Run("slow response header triggers ResponseHeaderTimeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(200 * time.Millisecond):
				w.WriteHeader(http.StatusOK)
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()

		resp, err := executeAgainstServer(t, srv, &Config{
			Scheme:                "http",
			ResponseHeaderTimeout: 50 * time.Millisecond,
			StreamIdleTimeout:     200 * time.Millisecond,
		})
		assert.Nil(t, resp)
		var urlErr *url.Error
		if assert.ErrorAs(t, err, &urlErr) {
			assert.True(t, urlErr.Timeout())
		}
	})

	t.Run("active stream body is not limited by ResponseHeaderTimeout", func(t *testing.T) {
		responseHeaderTimeout := 50 * time.Millisecond
		headersFlushed := make(chan struct{})
		releaseBody := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseBody) }) }
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher := w.(http.Flusher)
			_, _ = fmt.Fprint(w, "data: chunk-0\n\n")
			flusher.Flush()
			close(headersFlushed)
			select {
			case <-releaseBody:
			case <-r.Context().Done():
				return
			}
			for i := 1; i < 4; i++ {
				_, _ = fmt.Fprintf(w, "data: chunk-%d\n\n", i)
				flusher.Flush()
			}
		}))
		defer srv.Close()
		defer release()

		type executeResult struct {
			resp *http.Response
			err  error
		}
		result := make(chan executeResult, 1)
		go func() {
			resp, err := executeAgainstServer(t, srv, &Config{
				Scheme:                "http",
				ResponseHeaderTimeout: responseHeaderTimeout,
				StreamIdleTimeout:     time.Second,
			})
			result <- executeResult{resp: resp, err: err}
		}()

		select {
		case <-headersFlushed:
		case <-time.After(3 * time.Second):
			t.Fatal("upstream did not flush response headers")
		}
		var got executeResult
		select {
		case got = <-result:
		case <-time.After(3 * time.Second):
			t.Fatal("client did not return after response headers were flushed")
		}
		if !assert.NoError(t, got.err) || !assert.NotNil(t, got.resp) {
			if got.resp != nil {
				_ = got.resp.Body.Close()
			}
			return
		}
		defer got.resp.Body.Close()

		// Keep the body blocked beyond the header timeout. Once headers have
		// arrived, that timeout must no longer govern this streaming response.
		select {
		case <-time.After(2 * responseHeaderTimeout):
		case <-got.resp.Request.Context().Done():
			t.Fatal("request context ended while only the response body was idle")
		}
		release()
		body, readErr := io.ReadAll(got.resp.Body)
		assert.NoError(t, readErr)
		assert.Contains(t, string(body), "data: chunk-3")
	})

	for _, statusCode := range []int{http.StatusOK, http.StatusBadRequest} {
		for _, compressed := range []bool{false, true} {
			t.Run(fmt.Sprintf("stalled body status=%d/gzip=%t", statusCode, compressed), func(t *testing.T) {
				release := make(chan struct{})
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					if compressed {
						w.Header().Set("Content-Encoding", "gzip")
					}
					w.WriteHeader(statusCode)
					if compressed {
						gz := gzip.NewWriter(w)
						_, _ = io.WriteString(gz, "data: first\n\n")
						_ = gz.Flush()
					} else {
						_, _ = io.WriteString(w, "data: first\n\n")
					}
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
					case <-release:
					}
				}))
				defer srv.Close()
				defer close(release)

				resp, executeErr := executeAgainstServer(t, srv, &Config{
					Scheme: "http", ResponseHeaderTimeout: time.Second, StreamIdleTimeout: 100 * time.Millisecond,
				})
				if statusCode == http.StatusOK {
					assert.NoError(t, executeErr)
				} else {
					assert.Error(t, executeErr, "failed status still returns a readable response body")
				}
				if !assert.NotNil(t, resp) {
					return
				}
				assert.Equal(t, compressed, resp.Uncompressed, "exercise net/http's automatic gzip reader")
				readErrCh := make(chan error, 1)
				go func() {
					_, readErr := io.ReadAll(resp.Body)
					readErrCh <- readErr
				}()
				select {
				case readErr := <-readErrCh:
					assert.ErrorIs(t, readErr, context.DeadlineExceeded)
					assert.NoError(t, resp.Body.Close())
				case <-time.After(3 * time.Second):
					t.Error("stalled upstream body did not stop within the idle bound")
				}
			})
		}
	}

	t.Run("stalled stream triggers StreamIdleTimeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			_, _ = fmt.Fprint(w, "data: first\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		}))
		defer srv.Close()

		resp, err := executeAgainstServer(t, srv, &Config{
			Scheme:                "http",
			ResponseHeaderTimeout: 200 * time.Millisecond,
			StreamIdleTimeout:     60 * time.Millisecond,
		})
		if !assert.NoError(t, err) || !assert.NotNil(t, resp) {
			return
		}
		defer resp.Body.Close()
		_, readErr := io.ReadAll(resp.Body)
		if assert.Error(t, readErr) {
			assert.Contains(t, readErr.Error(), "stream idle timeout")
		}
	})
}

type countingReadCloser struct {
	io.ReadCloser
	closes         atomic.Int32
	reads          atomic.Int32
	readStarted    chan struct{}
	readStartedOne sync.Once
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	c.reads.Add(1)
	if c.readStarted != nil {
		c.readStartedOne.Do(func() { close(c.readStarted) })
	}
	return c.ReadCloser.Read(p)
}

func (c *countingReadCloser) Close() error {
	c.closes.Add(1)
	return c.ReadCloser.Close()
}

type cancelDrivenReadCloser struct {
	canceled          <-chan struct{}
	result            error
	readStarted       chan struct{}
	reading           atomic.Bool
	closeWhileReading atomic.Bool
	closes            atomic.Int32
}

func (r *cancelDrivenReadCloser) Read([]byte) (int, error) {
	r.reading.Store(true)
	close(r.readStarted)
	<-r.canceled
	r.reading.Store(false)
	return 0, r.result
}

func (r *cancelDrivenReadCloser) Close() error {
	if r.reading.Load() {
		r.closeWhileReading.Store(true)
	}
	r.closes.Add(1)
	return nil
}

func TestIdleTimeoutReadCloserConcurrentReadClose(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()

	tracked := &countingReadCloser{ReadCloser: pr, readStarted: make(chan struct{})}
	wrapped := newIdleTimeoutReadCloser(tracked, time.Second, func() { _ = pr.CloseWithError(context.Canceled) })

	readErrCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 32)
		_, err := wrapped.Read(buf)
		readErrCh <- err
	}()

	<-tracked.readStarted

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = wrapped.Close()
		}()
	}
	wg.Wait()

	readErr := <-readErrCh
	assert.ErrorIs(t, readErr, net.ErrClosed)
	assert.Equal(t, int32(1), tracked.closes.Load(), "underlying body must be closed at most once")
}

func TestIdleTimeoutReadCloserCancelsBeforeClosingActiveRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	body := &cancelDrivenReadCloser{
		canceled:    ctx.Done(),
		result:      context.Canceled,
		readStarted: make(chan struct{}),
	}
	wrapped := newIdleTimeoutReadCloser(body, time.Second, cancel)
	t.Cleanup(func() {
		// Release both goroutines even when Close fails to cancel the request.
		cancel()
		_ = wrapped.Close()
	})

	readErrCh := make(chan error, 1)
	go func() {
		_, err := wrapped.Read(make([]byte, 1))
		readErrCh <- err
	}()
	select {
	case <-body.readStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("underlying Read did not start")
	}

	closeErrCh := make(chan error, 1)
	go func() { closeErrCh <- wrapped.Close() }()
	select {
	case err := <-closeErrCh:
		assert.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not cancel the active Read")
	}
	select {
	case err := <-readErrCh:
		assert.ErrorIs(t, err, net.ErrClosed)
	case <-time.After(3 * time.Second):
		t.Fatal("Read did not return after Close")
	}
	assert.False(t, body.closeWhileReading.Load(), "underlying Close must wait until Read exits")
	assert.Equal(t, int32(1), body.closes.Load())
}

func TestIdleTimeoutReadCloserDoesNotConvertEOFToTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	body := &cancelDrivenReadCloser{
		canceled:    ctx.Done(),
		result:      io.EOF,
		readStarted: make(chan struct{}),
	}
	wrapped := newIdleTimeoutReadCloser(body, 20*time.Millisecond, cancel)
	defer wrapped.Close()

	_, err := wrapped.Read(make([]byte, 1))
	assert.Same(t, io.EOF, err, "completion racing expiry must preserve exact EOF")
	_, err = wrapped.Read(make([]byte, 1))
	assert.Same(t, io.EOF, err, "completed readers must keep returning EOF")
	assert.False(t, body.closeWhileReading.Load())
}

func TestIdleTimeoutReadCloserReadAfterCloseIsDeterministic(t *testing.T) {
	body := &countingReadCloser{ReadCloser: io.NopCloser(strings.NewReader("body"))}
	wrapped := newIdleTimeoutReadCloser(body, time.Second, func() {})
	assert.NoError(t, wrapped.Close())

	_, err := wrapped.Read(make([]byte, 1))
	assert.ErrorIs(t, err, net.ErrClosed)
	assert.Zero(t, body.reads.Load(), "closed wrapper must not delegate another Read")
}

func TestIdleTimeoutReadCloserTimeoutCancelsBeforeClosingActiveRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	body := &cancelDrivenReadCloser{
		canceled: ctx.Done(), result: context.Canceled, readStarted: make(chan struct{}),
	}
	wrapped := newIdleTimeoutReadCloser(body, 20*time.Millisecond, cancel)
	defer wrapped.Close()

	_, err := wrapped.Read(make([]byte, 1))
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	var timeoutErr net.Error
	if assert.ErrorAs(t, err, &timeoutErr) {
		assert.True(t, timeoutErr.Timeout())
	}
	assert.False(t, body.closeWhileReading.Load())
	assert.Equal(t, int32(1), body.closes.Load())

	_, err = wrapped.Read(make([]byte, 1))
	assert.ErrorIs(t, err, context.DeadlineExceeded, "timed-out readers must not enter the body again")
}
