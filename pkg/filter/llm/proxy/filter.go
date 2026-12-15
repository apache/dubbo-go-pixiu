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
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/cluster/retry"
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/common/extension/filter"
	"github.com/apache/dubbo-go-pixiu/pkg/common/util"
	contexthttp "github.com/apache/dubbo-go-pixiu/pkg/context/http"
	"github.com/apache/dubbo-go-pixiu/pkg/logger"
	"github.com/apache/dubbo-go-pixiu/pkg/model"
	"github.com/apache/dubbo-go-pixiu/pkg/server"
)

const (
	Kind         = constant.LLMProxyFilter
	APIKeyPrefix = "Bearer"
	// maxCooldownStoreEntries bounds process-wide cooldown state under registry churn.
	maxCooldownStoreEntries             = 1024
	cooldownStoreSweepLoadFactorPercent = 90
	cooldownStoreSweepAfter             = time.Second
	cooldownStoreSweepAt                = maxCooldownStoreEntries * cooldownStoreSweepLoadFactorPercent / 100
	defaultDialTimeout                  = 30 * time.Second
	defaultTLSHandshakeTimeout          = 10 * time.Second
	defaultIdleConnTimeout              = 90 * time.Second
	defaultExpectContinueTimeout        = time.Second
	// LLMUnhealthyKey is kept for downstream compatibility.
	//
	// Deprecated: runtime LLM health is now tracked outside endpoint metadata.
	LLMUnhealthyKey = "LLMUnhealthy"
	// HealthyCheckTimeKey is kept for downstream compatibility.
	//
	// Deprecated: runtime LLM health is now tracked outside endpoint metadata.
	HealthyCheckTimeKey = "HealthyCheckTime"
	// Context key to pass attempt data from proxy to downstream filters
	LLMUpstreamAttemptsKey    = "llm_upstream_attempts"
	llmPreferredEndpointIDKey = "llm_preferred_endpoint_id"
)

// UpstreamAttempt holds details for a single request attempt to an endpoint.
type UpstreamAttempt struct {
	EndpointID      string
	EndpointAddress string
	ClusterName     string
	Success         bool
	StatusCode      int
	ErrorType       string // e.g., "network_error", "status_code_error"
}

func init() {
	filter.RegisterHttpFilter(&Plugin{})
}

type (
	// Plugin is the main plugin entrypoint. It is registered once at init time
	// and lives for the whole process, so it owns the cooldown store that must
	// outlive individual filter factory reloads.
	Plugin struct {
		initOnce  sync.Once
		cooldowns *cooldownStore
	}

	// FilterFactory creates filter instances.
	FilterFactory struct {
		cfg                  *Config
		client               http.Client
		requestHeaderTimeout time.Duration
		cooldowns            *cooldownStore
	}

	// Filter is the processing entity for each request.
	Filter struct {
		client               http.Client
		requestHeaderTimeout time.Duration
		scheme               string
		streamIdleTimeout    time.Duration
		strategy             *Strategy
		clusterManager       *server.ClusterManager
		cooldowns            *cooldownStore
	}

	// Config describes the top-level configuration for the filter.
	// Note: Strategy-specific configurations are now defined on the endpoints.
	Config struct {
		// Timeout bounds complete requests, including response-body reads, when no
		// granular streaming timeout is configured. Setting ResponseHeaderTimeout or
		// StreamIdleTimeout disables this deadline so long-lived streams can complete.
		Timeout time.Duration `yaml:"timeout" json:"timeout,omitempty"`
		// ResponseHeaderTimeout bounds each attempt through connection acquisition,
		// request upload, and response headers. When set alone, it disables Timeout
		// without bounding response-body reads; set StreamIdleTimeout to bound
		// blocked body reads as well.
		ResponseHeaderTimeout time.Duration `yaml:"responseHeaderTimeout" json:"responseHeaderTimeout,omitempty"`
		// StreamIdleTimeout bounds a blocked read from an upstream response body.
		// Without ResponseHeaderTimeout, the pre-header deadline uses a positive Timeout,
		// falling back to StreamIdleTimeout only when Timeout is unset.
		StreamIdleTimeout   time.Duration `yaml:"streamIdleTimeout" json:"streamIdleTimeout,omitempty"`
		MaxIdleConns        int           `yaml:"maxIdleConns" json:"maxIdleConns,omitempty"`
		MaxIdleConnsPerHost int           `yaml:"maxIdleConnsPerHost" json:"maxIdleConnsPerHost,omitempty"`
		MaxConnsPerHost     int           `yaml:"maxConnsPerHost" json:"maxConnsPerHost,omitempty"`
		Scheme              string        `yaml:"scheme" json:"scheme,omitempty" default:"http"`
	}

	RequestExecutor struct {
		hc             *contexthttp.HttpContext
		filter         *Filter
		clusterName    string
		clusterManager *server.ClusterManager
		cooldowns      *cooldownStore
	}

	cooldownKey struct {
		clusterName     string
		endpointID      string
		endpointAddress string
		credentialHash  [32]byte
	}

	cooldownStore struct {
		mu sync.Mutex
		// lastFailureByEndpoint indexes each tracked endpoint to its node in
		// recencyOrder, so lookups stay O(1) and the node can be repositioned
		// or removed without scanning.
		lastFailureByEndpoint map[cooldownKey]*list.Element
		// recencyOrder holds *cooldownEntry values ordered oldest-at-front,
		// newest-at-back. Eviction pops the front in O(1); refreshing an entry
		// moves its node to the back.
		recencyOrder *list.List
		lastSweep    time.Time
		// nowFn is called inside the mutex so the recorded timestamp and the
		// recency-list insertion order are always consistent, even under
		// concurrent writes. Overridable in tests.
		nowFn func() time.Time
	}

	cooldownEntry struct {
		key         cooldownKey
		lastFailure time.Time
		ttl         time.Duration
	}
)

// newPlugin builds the plugin with its process-wide cooldown store, so every
// filter factory the plugin creates shares one runtime failure state that
// survives individual factory reloads.
func newPlugin() *Plugin {
	return &Plugin{cooldowns: newCooldownStore()}
}

func (p *Plugin) cooldownStore() *cooldownStore {
	p.initOnce.Do(func() {
		p.cooldowns = newCooldownStore()
	})
	return p.cooldowns
}

func getPreferredEndpointID(hc *contexthttp.HttpContext) string {
	if hc == nil || hc.Params == nil {
		return ""
	}
	val, ok := hc.Params[llmPreferredEndpointIDKey]
	if !ok {
		return ""
	}
	endpointID, ok := val.(string)
	if !ok {
		return ""
	}
	return endpointID
}

// Kind returns the unique name of this filter.
func (p *Plugin) Kind() string {
	return Kind
}

// CreateFilterFactory creates a new factory instance for this filter. The
// plugin-owned cooldown store is injected here so every factory and the
// request executors it builds share one explicit store with no global fallback.
func (p *Plugin) CreateFilterFactory() (filter.HttpFilterFactory, error) {
	return &FilterFactory{cfg: &Config{}, cooldowns: p.cooldownStore()}, nil
}

// Config returns the configuration struct for the factory.
func (factory *FilterFactory) Config() any {
	return factory.cfg
}

// Apply initializes the factory from its configuration.
func (factory *FilterFactory) Apply() error {
	scheme := strings.TrimSpace(strings.ToLower(factory.cfg.Scheme))
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%s: scheme must be http or https", Kind)
	}
	factory.cfg.Scheme = scheme

	cfg := factory.cfg
	if cfg.Timeout < 0 || cfg.ResponseHeaderTimeout < 0 || cfg.StreamIdleTimeout < 0 {
		return fmt.Errorf("%s: timeout values must not be negative", Kind)
	}

	responseHeaderTimeout := cfg.ResponseHeaderTimeout
	if responseHeaderTimeout == 0 && cfg.StreamIdleTimeout > 0 {
		responseHeaderTimeout = cfg.Timeout
		if responseHeaderTimeout == 0 {
			responseHeaderTimeout = cfg.StreamIdleTimeout
		}
	}

	clientTimeout := cfg.Timeout
	factory.requestHeaderTimeout = 0
	if cfg.ResponseHeaderTimeout > 0 || cfg.StreamIdleTimeout > 0 {
		clientTimeout = 0
		factory.requestHeaderTimeout = responseHeaderTimeout
	}

	dialer := &net.Dialer{
		Timeout:   defaultDialTimeout,
		KeepAlive: defaultDialTimeout,
	}
	factory.client = http.Client{
		Timeout: clientTimeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   defaultTLSHandshakeTimeout,
			IdleConnTimeout:       defaultIdleConnTimeout,
			ExpectContinueTimeout: defaultExpectContinueTimeout,
			MaxIdleConns:          cfg.MaxIdleConns,
			MaxIdleConnsPerHost:   cfg.MaxIdleConnsPerHost,
			MaxConnsPerHost:       cfg.MaxConnsPerHost,
			ResponseHeaderTimeout: responseHeaderTimeout,
		},
	}
	return nil
}

// PrepareFilterChain creates a new Filter instance for a request chain.
func (factory *FilterFactory) PrepareFilterChain(_ *contexthttp.HttpContext, chain filter.FilterChain) error {
	f := &Filter{
		client:               factory.client,
		requestHeaderTimeout: factory.requestHeaderTimeout,
		scheme:               factory.cfg.Scheme,
		streamIdleTimeout:    factory.cfg.StreamIdleTimeout,
		strategy:             &Strategy{},
		clusterManager:       server.GetClusterManager(),
		cooldowns:            factory.cooldowns,
	}
	chain.AppendDecodeFilters(f)
	return nil
}

// Decode is the main entry point for processing an incoming request.
func (f *Filter) Decode(hc *contexthttp.HttpContext) filter.FilterStatus {
	rEntry := hc.GetRouteEntry()
	if rEntry == nil {
		errResp := contexthttp.BadRequest.WithError(errors.New("no route entry found for request"))
		hc.SendLocalReply(errResp.Status, errResp.ToJSON())
		return filter.Stop
	}
	logger.Debugf("[dubbo-go-pixiu] client choose endpoint from cluster: %v", rEntry.Cluster)

	// Ensure the request body can be re-read for retries
	if err := f.prepareRequestBody(hc); err != nil {
		errResp := contexthttp.InternalError.WithError(fmt.Errorf("failed to read request body: %w", err))
		hc.SendLocalReply(errResp.Status, errResp.ToJSON())
		return filter.Stop
	}
	defer hc.Request.Body.Close()

	// Set up the context for our strategy executor
	executor := &RequestExecutor{
		hc:             hc,
		filter:         f,
		clusterName:    rEntry.Cluster,
		clusterManager: f.clusterManager,
		cooldowns:      f.cooldowns,
	}

	// Delegate the complex execution logic to the strategy
	resp, err := f.strategy.Execute(executor)

	// Handle the outcome
	if err != nil {
		logger.Infof("[dubbo-go-pixiu] request execution failed after all attempts: %v", err)
		if resp != nil && hc.Request.Context().Err() == nil {
			// The joined error may include an earlier failed attempt even when a
			// later fallback returned a response. Prefer the last response while
			// the caller's request is still active.
			hc.SourceResp = resp
			return filter.Continue
		}
		if resp != nil && resp.Body != nil {
			// Do not retain an upstream response after the caller cancels.
			_ = resp.Body.Close()
		}

		var urlErr *url.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &urlErr) && urlErr.Timeout()) {
			errResp := contexthttp.GatewayTimeout.WithError(err)
			hc.SendLocalReply(errResp.Status, errResp.ToJSON())
		} else {
			// No usable response was received (e.g., DNS error or connection refused).
			errResp := contexthttp.ServiceUnavailable.WithError(err)
			hc.SendLocalReply(errResp.Status, errResp.ToJSON())
		}
		return filter.Continue // Let the response writer handle the failed response
	}

	logger.Debugf("[dubbo-go-pixiu] client call successful, resp status: %s", resp.Status)
	hc.SourceResp = resp
	return filter.Continue
}

// prepareRequestBody ensures the request body can be read multiple times.
func (f *Filter) prepareRequestBody(hc *contexthttp.HttpContext) error {
	if hc.Request.Body == nil || hc.Request.GetBody != nil {
		return nil // Nothing to do
	}

	bodyBytes, err := io.ReadAll(hc.Request.Body)
	if err != nil {
		return err
	}
	hc.Request.Body.Close() // Close the original body

	// Set the body to a new reader and provide a function to get a new reader for later reads
	hc.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	hc.Request.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(bodyBytes)), nil
	}
	return nil
}

// assembleRequest creates a new http.Request for a specific endpoint.
func (f *Filter) assembleRequest(endpoint *model.Endpoint, r *http.Request) (*http.Request, error) {
	// Reset the body to the beginning for each new request attempt
	if r.GetBody != nil {
		var err error
		r.Body, err = r.GetBody()
		if err != nil {
			return nil, err
		}
	}

	parsedURL := url.URL{
		Host:     endpoint.Address.GetAddress(),
		Scheme:   f.scheme,
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, parsedURL.String(), r.Body)
	if err != nil {
		return nil, err
	}
	// Clone headers from original request to avoid mutating them across retries/fallbacks
	if r.Header != nil {
		req.Header = r.Header.Clone()
	} else {
		req.Header = make(http.Header)
	}

	// replace the header value with the endpoint's api key
	if endpoint.LLMMeta != nil {
		if apiKey := endpoint.LLMMeta.APIKey; apiKey != "" {
			req.Header.Set(constant.HeaderValueAuthorization, fmt.Sprintf("%s %s", APIKeyPrefix, apiKey))
		}
	}
	req.Header.Set(constant.HeaderKeyUserAgent, fmt.Sprintf("%s %s", constant.Name, constant.Version))

	return req, nil
}

// doRequest bounds the attempt until response headers arrive, then transfers
// cancellation ownership to the body so long-lived streams can continue.
func (f *Filter) doRequest(req *http.Request) (*http.Response, error) {
	if f.requestHeaderTimeout == 0 && f.streamIdleTimeout == 0 {
		return f.client.Do(req)
	}

	ctx, cancel := context.WithCancelCause(req.Context())
	bodyOwnsCancel := false
	defer func() {
		if !bodyOwnsCancel {
			cancel(nil)
		}
	}()
	req = req.WithContext(ctx)

	var timer *time.Timer
	expired := make(chan struct{})
	if f.requestHeaderTimeout > 0 {
		timer = time.AfterFunc(f.requestHeaderTimeout, func() {
			cancel(context.DeadlineExceeded)
			close(expired)
		})
	}
	resp, err := f.client.Do(req)
	if timer != nil && !timer.Stop() {
		// Stop does not wait for an already-running callback. Join it before
		// handing off the body, so it cannot cancel a successful stream later.
		<-expired
	}
	if cause := context.Cause(ctx); cause != nil {
		if err == nil && resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, &url.Error{Op: req.Method, URL: req.URL.String(), Err: cause}
	}
	if err != nil {
		return resp, err
	}

	if resp.Body != nil {
		resp.Body = newIdleTimeoutReadCloser(resp.Body, f.streamIdleTimeout, func() { cancel(nil) })
		bodyOwnsCancel = true
	}
	return resp, nil
}

// Strategy is a stateless executor that orchestrates the request lifecycle.
type Strategy struct{}

// Execute orchestrates the request lifecycle using dynamic policies from endpoints.
func (s *Strategy) Execute(executor *RequestExecutor) (*http.Response, error) {
	var (
		resp     *http.Response
		err      error
		attempts []UpstreamAttempt
		problems []error
	)

	if executor.hc.Params == nil {
		executor.hc.Params = make(map[string]any)
	}

	// 1. Pick initial endpoint from the cluster based on load balancing.
	endpoint := executor.clusterManager.PickEndpoint(executor.clusterName, executor.hc)
	if preferred := getPreferredEndpointID(executor.hc); preferred != "" {
		if target := executor.clusterManager.GetHealthyEndpointByID(executor.clusterName, preferred); target != nil {
			endpoint = target
		}
	}

	// 2. The main fallback loop. It continues as long as we have a valid endpoint to try.
	for endpoint != nil {
		if executor.hc.Request.Context().Err() != nil {
			break
		}

		logger.Debugf("[dubbo-go-pixiu] client attempting endpoint [%s: %v]", endpoint.ID, endpoint.Address.GetAddress())

		// 3. Check the runtime health cooldown of current endpoint.
		if executor.endpointInCooldown(endpoint) {
			logger.Debugf("[dubbo-go-pixiu] endpoint [%s: %v] is still in unhealthy cooldown period. Skipping to next endpoint.", endpoint.ID, endpoint.Address.GetAddress())
			endpoint = getNextFallbackEndpoint(endpoint, executor)
			continue
		}

		// 4. Dynamically load the retry policy for the current endpoint
		var retryPolicy retry.RetryPolicy
		retryPolicy, err = retry.GetRetryPolicy(endpoint)
		if err != nil {
			logger.Errorf("could not load retry policy for endpoint [%s: %v]. Skipping to next endpoint.", endpoint.ID, err)
			problems = append(problems, fmt.Errorf("endpoint [%s: %v] retry policy error: %w", endpoint.ID, endpoint.Address.GetAddress(), err))
			endpoint = getNextFallbackEndpoint(endpoint, executor)
			continue
		}
		retryPolicy.Reset()

		// 5. The retry loop for the current endpoint.
		canceled := false
		for retry.Attempt(executor.hc.Request.Context(), retryPolicy) {
			if executor.hc.Request.Context().Err() != nil {
				canceled = true
				break
			}
			var req *http.Request
			req, err = executor.filter.assembleRequest(endpoint, executor.hc.Request)
			if err != nil {
				// Request assembly error is fatal for this endpoint, break retry loop to go to fallback
				logger.Warnf("[dubbo-go-pixiu] failed to assemble request for endpoint [%s: %v]: %v. Skipping to next endpoint.", endpoint.ID, endpoint.Address.GetAddress(), err)
				problems = append(problems, fmt.Errorf("endpoint [%s: %v] retry: request assembly error: %w", endpoint.ID, endpoint.Address.GetAddress(), err))
				break
			}

			// Keep the last failure response available until another attempt is
			// ready. A skipped fallback must not discard the final upstream body.
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			resp, err = executor.filter.doRequest(req)

			attempt := UpstreamAttempt{
				EndpointID:      endpoint.ID,
				EndpointAddress: endpoint.Address.GetAddress(),
				ClusterName:     executor.clusterName,
			}

			if err != nil {
				// Client.Do already closes a non-nil body returned with an error.
				resp = nil
				logger.Warnf("[dubbo-go-pixiu] request to endpoint [%s: %v] failed: %v", endpoint.ID, endpoint.Address.GetAddress(), err)
				problems = append(problems, fmt.Errorf("endpoint [%s: %v] retry: request error: %w", endpoint.ID, endpoint.Address.GetAddress(), err))
				attempt.Success = false
				attempt.ErrorType = "network_error"
				attempts = append(attempts, attempt)
				if errors.Is(err, context.Canceled) || executor.hc.Request.Context().Err() != nil {
					canceled = true
				}
				break
			}

			attempt.StatusCode = resp.StatusCode
			if util.IsHTTPRespSuccessful(resp.StatusCode) {
				attempt.Success = true
				attempts = append(attempts, attempt)
				executor.hc.Params[LLMUpstreamAttemptsKey] = attempts
				return resp, nil
			}

			attempt.Success = false
			attempt.ErrorType = "status_code_error"
			problems = append(problems, fmt.Errorf("endpoint [%s: %v] retry: returned status code %d", endpoint.ID, endpoint.Address.GetAddress(), resp.StatusCode))
			attempts = append(attempts, attempt)

			logger.Debugf("[dubbo-go-pixiu] attempt failed for endpoint [%s: %v]. Error: %v, Status: %s trying to retry",
				endpoint.ID, endpoint.Address.GetAddress(), err, resp.Status)
		}

		if canceled || executor.hc.Request.Context().Err() != nil {
			break
		}

		// 6. If we are here, all retries for the current endpoint are exhausted.
		// Get the next endpoint for fallback. The loop will terminate if it's nil.
		executor.markEndpointCooldown(endpoint)
		endpoint = getNextFallbackEndpoint(endpoint, executor)
	}

	// Cancellation invalidates any response retained from an earlier attempt.
	if ctxErr := executor.hc.Request.Context().Err(); ctxErr != nil {
		problems = append(problems, ctxErr)
		err = ctxErr
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		resp = nil
	}

	// 7. If we've exited the loop, all attempts and fallbacks have failed.
	executor.hc.Params[LLMUpstreamAttemptsKey] = attempts

	// Return the last known error and response.
	if err == nil && resp != nil {
		problems = append(problems, fmt.Errorf("request failed with status code %d after all retries and fallbacks", resp.StatusCode))
	} else if err == nil {
		problems = append(problems, errors.New("all retries and fallbacks failed without a definitive error or response"))
	}
	return resp, errors.Join(problems...)
}

func (executor *RequestExecutor) endpointInCooldown(endpoint *model.Endpoint) bool {
	store := executor.cooldowns
	if store == nil || endpoint == nil {
		return false
	}

	lastFailure, ttl, ok := store.lastFailureWithCurrentTTL(executor.clusterName, endpoint)
	if !ok {
		return false
	}

	if time.Since(lastFailure) < ttl {
		return true
	}

	if store.deleteLastFailureIfMatches(executor.clusterName, endpoint, lastFailure) {
		logger.Debugf("[dubbo-go-pixiu] endpoint [%s: %v] cooldown period passed. Retrying this endpoint.", endpoint.ID, endpoint.Address.GetAddress())
	}
	return false
}

func (executor *RequestExecutor) markEndpointCooldown(endpoint *model.Endpoint) {
	store := executor.cooldowns
	if store == nil || endpoint == nil {
		return
	}
	store.markFailure(executor.clusterName, endpoint)
}

func newCooldownStore() *cooldownStore {
	return &cooldownStore{
		lastFailureByEndpoint: map[cooldownKey]*list.Element{},
		recencyOrder:          list.New(),
		nowFn:                 time.Now,
	}
}

func (s *cooldownStore) lastFailureWithCurrentTTL(clusterName string, endpoint *model.Endpoint) (time.Time, time.Duration, bool) {
	if s == nil || endpoint == nil {
		return time.Time{}, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := newCooldownKey(clusterName, endpoint)
	now := time.Now()
	s.sweepExpiredIfNeededLocked(now, key)
	element, ok := s.lastFailureByEndpoint[key]
	if !ok {
		return time.Time{}, 0, false
	}
	entry := element.Value.(*cooldownEntry)
	currentTTL := endpointCooldownInterval(endpoint)
	if entry.ttl != currentTTL {
		entry.ttl = currentTTL
	}
	return entry.lastFailure, entry.ttl, true
}

func (s *cooldownStore) markFailure(clusterName string, endpoint *model.Endpoint) {
	if s == nil || endpoint == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lastFailure := s.nowFn()
	key := newCooldownKey(clusterName, endpoint)
	s.sweepExpiredIfNeededLocked(time.Now(), key)
	ttl := endpointCooldownInterval(endpoint)
	if element, ok := s.lastFailureByEndpoint[key]; ok {
		entry := element.Value.(*cooldownEntry)
		entry.lastFailure = lastFailure
		entry.ttl = ttl
		s.recencyOrder.MoveToBack(element)
		return
	}
	s.evictOldestIfFullLocked()
	s.lastFailureByEndpoint[key] = s.recencyOrder.PushBack(&cooldownEntry{
		key:         key,
		lastFailure: lastFailure,
		ttl:         ttl,
	})
}

func (s *cooldownStore) deleteLastFailureIfMatches(clusterName string, endpoint *model.Endpoint, expected time.Time) bool {
	if s == nil || endpoint == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := newCooldownKey(clusterName, endpoint)
	element, ok := s.lastFailureByEndpoint[key]
	if !ok || element.Value.(*cooldownEntry).lastFailure != expected {
		return false
	}
	s.removeLocked(key, element)
	return true
}

// removeLocked drops one entry from both the map and the recency list,
// keeping the two structures in sync. Callers must hold s.mu.
func (s *cooldownStore) removeLocked(key cooldownKey, element *list.Element) {
	delete(s.lastFailureByEndpoint, key)
	s.recencyOrder.Remove(element)
}

func (s *cooldownStore) sweepExpiredIfNeededLocked(now time.Time, current cooldownKey) {
	if len(s.lastFailureByEndpoint) < cooldownStoreSweepAt &&
		!s.lastSweep.IsZero() &&
		now.Sub(s.lastSweep) < cooldownStoreSweepAfter {
		return
	}
	s.lastSweep = now
	s.sweepExpiredExceptLocked(now, current)
}

func (s *cooldownStore) sweepExpiredExceptLocked(now time.Time, current cooldownKey) {
	for key, element := range s.lastFailureByEndpoint {
		if key == current {
			continue
		}
		entry := element.Value.(*cooldownEntry)
		if now.Sub(entry.lastFailure) >= entry.ttl {
			s.removeLocked(key, element)
		}
	}
}

// evictOldestIfFullLocked removes the least-recently-failed entry when the
// store is at capacity, in O(1) via the front of the recency list.
func (s *cooldownStore) evictOldestIfFullLocked() {
	if len(s.lastFailureByEndpoint) < maxCooldownStoreEntries {
		return
	}
	oldest := s.recencyOrder.Front()
	if oldest == nil {
		return
	}
	s.removeLocked(oldest.Value.(*cooldownEntry).key, oldest)
}

func newCooldownKey(clusterName string, endpoint *model.Endpoint) cooldownKey {
	if endpoint == nil {
		return cooldownKey{clusterName: clusterName}
	}
	return cooldownKey{
		clusterName:     clusterName,
		endpointID:      endpoint.ID,
		endpointAddress: endpoint.Address.GetAddress(),
		credentialHash:  endpointCredentialHash(endpoint),
	}
}

func endpointCredentialHash(endpoint *model.Endpoint) [32]byte {
	if endpoint == nil || endpoint.LLMMeta == nil || endpoint.LLMMeta.APIKey == "" {
		return [32]byte{}
	}
	return sha256.Sum256([]byte(endpoint.LLMMeta.APIKey))
}

// endpointCooldownInterval returns the per-endpoint cooldown TTL derived from
// LLMMeta.HealthCheckInterval in milliseconds.
//
// Returning 0 is meaningful: an endpoint whose HealthCheckInterval is unset or
// explicitly 0 is recorded on failure, but endpointInCooldown always reports
// false because time.Since(lastFailure) < 0 is always false. The sweep loop
// then evicts the entry on its next pass. This is "cooldown disabled"
// semantics, not a bug; set HealthCheckInterval to a positive value to enable
// cooldown.
func endpointCooldownInterval(endpoint *model.Endpoint) time.Duration {
	if endpoint == nil || endpoint.LLMMeta == nil {
		return 0
	}
	return time.Millisecond * time.Duration(endpoint.LLMMeta.HealthCheckInterval)
}

// getNextFallbackEndpoint checks if fallback is enabled and returns the next endpoint.
func getNextFallbackEndpoint(currentEndpoint *model.Endpoint, executor *RequestExecutor) *model.Endpoint {
	// Fallback is controlled by a boolean in metadata. Default to false.
	if !currentEndpoint.LLMMeta.Fallback {
		return nil // Fallback disabled, end the process.
	}

	nextEndpoint := executor.clusterManager.PickNextEndpoint(executor.clusterName, currentEndpoint.ID)
	if nextEndpoint != nil {
		logger.Debugf("[dubbo-go-pixiu] client fallback to endpoint [%s: %v]", nextEndpoint.ID, nextEndpoint.Address.GetAddress())
	} else {
		logger.Debugf("[dubbo-go-pixiu] no more fallback endpoints available.")
	}

	return nextEndpoint
}

// idleTimeoutReadCloser cancels the upstream request to interrupt a blocked
// Read. The cancel function must belong to that request and unblock its body.
// Close is serialized with Read, including transport wrappers such as gzip.
type idleTimeoutReadCloser struct {
	body    io.ReadCloser
	timeout time.Duration
	cancel  context.CancelFunc

	readMu sync.Mutex
	mu     sync.Mutex
	timer  *time.Timer
	// readDeadline is zero while no body read is in progress. Checking it in
	// expire also makes a callback from an earlier read harmless after Reset.
	readDeadline time.Time
	closed       bool
	timedOut     bool
	eof          bool
	closeOnce    sync.Once
	closeErr     error
}

func newIdleTimeoutReadCloser(body io.ReadCloser, timeout time.Duration, cancel context.CancelFunc) io.ReadCloser {
	return &idleTimeoutReadCloser{
		body:    body,
		timeout: timeout,
		cancel:  cancel,
	}
}

func (r *idleTimeoutReadCloser) closeBody() error {
	r.closeOnce.Do(func() {
		r.closeErr = r.body.Close()
	})
	return r.closeErr
}

func (r *idleTimeoutReadCloser) timeoutError() error {
	return fmt.Errorf("stream idle timeout after %s: %w", r.timeout, context.DeadlineExceeded)
}

func (r *idleTimeoutReadCloser) expire() {
	r.mu.Lock()
	if r.closed || r.timedOut || r.readDeadline.IsZero() {
		r.mu.Unlock()
		return
	}
	if remaining := time.Until(r.readDeadline); remaining > 0 {
		r.timer.Reset(remaining)
		r.mu.Unlock()
		return
	}
	r.timedOut = true
	r.readDeadline = time.Time{}
	r.mu.Unlock()
	r.cancel()
}

func (r *idleTimeoutReadCloser) Read(p []byte) (int, error) {
	r.readMu.Lock()
	defer r.readMu.Unlock()

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return 0, net.ErrClosed
	}
	if r.eof {
		r.mu.Unlock()
		return 0, io.EOF
	}
	if r.timedOut {
		r.mu.Unlock()
		return 0, r.timeoutError()
	}
	if len(p) == 0 {
		r.mu.Unlock()
		return 0, nil
	}

	if r.timeout > 0 {
		r.readDeadline = time.Now().Add(r.timeout)
		if r.timer == nil {
			r.timer = time.AfterFunc(r.timeout, r.expire)
		} else {
			r.timer.Reset(r.timeout)
		}
	}
	r.mu.Unlock()

	n, err := r.body.Read(p)

	r.mu.Lock()
	r.readDeadline = time.Time{}
	if r.timer != nil {
		r.timer.Stop()
	}
	if err == io.EOF {
		// EOF is definitive completion, even if the idle timer expired while
		// this read was finishing. Preserve it on subsequent reads as well.
		r.eof = true
	}
	timedOut := r.timedOut
	closed := r.closed
	r.mu.Unlock()

	if closed || timedOut {
		// Cancel before Close even if expire has not yet called cancel. The
		// underlying Read has returned and cannot race with body.Close here.
		r.cancel()
		_ = r.closeBody()
	}
	if closed {
		return n, net.ErrClosed
	}
	if timedOut && err != io.EOF {
		return n, r.timeoutError()
	}
	return n, err
}

func (r *idleTimeoutReadCloser) Close() error {
	r.mu.Lock()
	r.closed = true
	r.readDeadline = time.Time{}
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()

	// Cancellation must unblock the active transport Read before Close waits
	// for it. Neither the timer nor Close calls body.Close concurrently with it.
	r.cancel()
	r.readMu.Lock()
	defer r.readMu.Unlock()
	return r.closeBody()
}
