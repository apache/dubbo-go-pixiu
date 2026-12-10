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
	"context"
	"errors"
	"fmt"
	"io"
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

func TestStrategyExecuteClonesHeadersAcrossFallback(t *testing.T) {
	clusterName := "llm-clone-headers"
	ep1 := testLLMEndpoint("ep-1", 18103)
	ep1.LLMMeta.APIKey = "key-1"
	ep2 := testLLMEndpoint("ep-2", 18104)
	ep2.LLMMeta.APIKey = "key-2"
	clusterManager := server.CreateDefaultClusterManager(&model.Bootstrap{
		StaticResources: model.StaticResources{
			Clusters: []*model.ClusterConfig{{
				Name:      clusterName,
				LbStr:     model.LoadBalancerRoundRobin,
				Endpoints: []*model.Endpoint{ep1, ep2},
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
		hc:             hc,
		filter:         f,
		clusterName:    clusterName,
		clusterManager: clusterManager,
		cooldowns:      f.cooldowns,
	})
	assert.NoError(t, err)
	if assert.NotNil(t, resp) {
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	}
	assert.Equal(t, []string{"Bearer key-1", "Bearer key-2"}, seenAuth)
	assert.Equal(t, []string{"keep-me", "keep-me"}, seenCustom)
	assert.Equal(t, "Bearer client-token", req.Header.Get("Authorization"), "original request Authorization header must not be mutated")
	assert.Empty(t, req.Header.Get("User-Agent"), "original request User-Agent header must not be mutated")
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

	t.Run("responseHeaderTimeout disables whole-request client timeout", func(t *testing.T) {
		factory := &FilterFactory{
			cfg: &Config{
				Scheme:                "http",
				Timeout:               5 * time.Second,
				ResponseHeaderTimeout: 100 * time.Millisecond,
			},
		}
		assert.NoError(t, factory.Apply())
		assert.Zero(t, factory.client.Timeout)
		tr, ok := factory.client.Transport.(*http.Transport)
		if assert.True(t, ok) {
			assert.Equal(t, 100*time.Millisecond, tr.ResponseHeaderTimeout)
		}
	})

	t.Run("streamIdleTimeout disables whole-request client timeout", func(t *testing.T) {
		factory := &FilterFactory{
			cfg: &Config{
				Scheme:            "http",
				Timeout:           5 * time.Second,
				StreamIdleTimeout: 200 * time.Millisecond,
			},
		}
		assert.NoError(t, factory.Apply())
		assert.Zero(t, factory.client.Timeout)
	})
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

	t.Run("active stream longer than ResponseHeaderTimeout completes", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			for i := 0; i < 4; i++ {
				_, _ = fmt.Fprintf(w, "data: chunk-%d\n\n", i)
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(30 * time.Millisecond)
			}
		}))
		defer srv.Close()

		resp, err := executeAgainstServer(t, srv, &Config{
			Scheme:                "http",
			ResponseHeaderTimeout: 60 * time.Millisecond,
			StreamIdleTimeout:     200 * time.Millisecond,
		})
		if !assert.NoError(t, err) || !assert.NotNil(t, resp) {
			return
		}
		defer resp.Body.Close()
		body, readErr := io.ReadAll(resp.Body)
		assert.NoError(t, readErr)
		assert.True(t, strings.Contains(string(body), "data: chunk-3"))
	})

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
	closes atomic.Int32
}

func (c *countingReadCloser) Close() error {
	c.closes.Add(1)
	return c.ReadCloser.Close()
}

func TestIdleTimeoutReadCloserConcurrentReadClose(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()

	tracked := &countingReadCloser{ReadCloser: pr}
	wrapped := newIdleTimeoutReadCloser(tracked, 200*time.Millisecond)

	readErrCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 32)
		_, err := wrapped.Read(buf)
		readErrCh <- err
	}()

	time.Sleep(20 * time.Millisecond)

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
	assert.Error(t, readErr)
	assert.NotContains(t, readErr.Error(), "stream idle timeout")
	assert.Equal(t, int32(1), tracked.closes.Load(), "underlying body must be closed at most once")
}
