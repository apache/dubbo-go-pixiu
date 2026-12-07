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

package nacos

import (
	"errors"
	"sync"
	"testing"
	"time"
)

import (
	"github.com/nacos-group/nacos-sdk-go/v2/clients/naming_client"
	nacosModel "github.com/nacos-group/nacos-sdk-go/v2/model"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/adapter/dubboregistry/common"
	"github.com/apache/dubbo-go-pixiu/pkg/adapter/dubboregistry/registry"
	baseRegistry "github.com/apache/dubbo-go-pixiu/pkg/adapter/dubboregistry/registry/base"
	"github.com/apache/dubbo-go-pixiu/pkg/model"
)

// mockNamingClient embeds the SDK interface and overrides the polling and
// close operations needed to exercise shutdown without a real gRPC connection.
type mockNamingClient struct {
	naming_client.INamingClient

	mu             sync.Mutex
	closeClientCnt int
	pollStarted    chan struct{}
	pollOnce       sync.Once
	pollErr        error
}

func (m *mockNamingClient) GetAllServicesInfo(vo.GetAllServiceInfoParam) (nacosModel.ServiceList, error) {
	m.pollOnce.Do(func() {
		if m.pollStarted != nil {
			close(m.pollStarted)
		}
	})
	return nacosModel.ServiceList{}, m.pollErr
}

func (m *mockNamingClient) CloseClient() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeClientCnt++
}

func (m *mockNamingClient) closeCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closeClientCnt
}

// closeTrackingListener is a minimal registry.Listener that records Close.
type closeTrackingListener struct {
	closeCount int
	mu         sync.Mutex
}

func (l *closeTrackingListener) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closeCount++
}

func (l *closeTrackingListener) WatchAndHandle() {}

// newTestNacosRegistry builds a NacosRegistry wired with a mock naming client
// and a listener registered under the given registered type, without going
// through the factory (which would create a real gRPC client).
func newTestNacosRegistry(client naming_client.INamingClient, rt registry.RegisteredType, listener registry.Listener) *NacosRegistry {
	reg := &NacosRegistry{
		client:         client,
		nacosListeners: map[registry.RegisteredType]registry.Listener{rt: listener},
	}
	reg.BaseRegistry = baseRegistry.NewBaseRegistry(reg, &mockRegistryEventListener{}, rt)
	return reg
}

// TestDoUnsubscribeClosesClient locks in the v2 close path: DoUnsubscribe must
// close the naming client (CloseClient) in addition to stopping the listener,
// otherwise the gRPC connection and internal retry goroutines outlive shutdown.
func TestDoUnsubscribeClosesClient(t *testing.T) {
	client := &mockNamingClient{}
	listener := &closeTrackingListener{}
	reg := newTestNacosRegistry(client, registry.RegisteredTypeInterface, listener)

	// Register a service-level listener so the close loop over GetAllSvcListener
	// is also exercised (it must Close and remove each one).
	svcListener := &closeTrackingListener{}
	reg.SetSvcListener("svc-1", svcListener)

	assert.Equal(t, 0, client.closeCalls(), "client must not be closed before unsubscribe")
	assert.Zero(t, listener.closeCount, "listener must not be closed before unsubscribe")

	err := reg.DoUnsubscribe()
	assert.NoError(t, err)

	assert.Equal(t, 1, listener.closeCount, "DoUnsubscribe must close the listener first")
	assert.Equal(t, 1, svcListener.closeCount, "DoUnsubscribe must close service-level listeners")
	assert.Nil(t, reg.GetSvcListener("svc-1"), "DoUnsubscribe must remove closed service-level listeners")
	assert.Equal(t, 1, client.closeCalls(),
		"DoUnsubscribe must close the naming client to release the v2 gRPC connection")
}

// TestDoUnsubscribe_NoListener ensures DoUnsubscribe returns an error when no
// listener is registered for the configured registered type (instead of the
// previous panic("implement me") behavior).
func TestDoUnsubscribe_NoListener(t *testing.T) {
	client := &mockNamingClient{}
	reg := newTestNacosRegistry(client, registry.RegisteredTypeInterface, nil)
	// Overwrite the listener map so the configured type has no listener.
	reg.nacosListeners = map[registry.RegisteredType]registry.Listener{}
	svcListener := &closeTrackingListener{}
	reg.SetSvcListener("svc-1", svcListener)

	err := reg.DoUnsubscribe()
	assert.Error(t, err)
	assert.ErrorIs(t, reg.DoUnsubscribe(), err)
	assert.Equal(t, 1, svcListener.closeCount, "missing primary listener must not skip service listener cleanup")
	assert.Nil(t, reg.GetSvcListener("svc-1"))
	assert.Equal(t, 1, client.closeCalls(), "missing listener must not leak the naming client")
}

func TestNacosRegistryRequiresInitialization(t *testing.T) {
	client := &mockNamingClient{}
	reg := &NacosRegistry{client: client}
	assert.ErrorContains(t, reg.DoSubscribe(), "base registry is not initialized")
	assert.ErrorContains(t, reg.DoUnsubscribe(), "base registry is not initialized")
	assert.Equal(t, 1, client.closeCalls(), "an initialized client must close even if the base registry is missing")
}

func TestDoUnsubscribeStopsActiveListeners(t *testing.T) {
	tests := []struct {
		name         string
		registryType registry.RegisteredType
		newListener  func(naming_client.INamingClient, *NacosRegistry, *model.Registry, common.RegistryEventListener) registry.Listener
	}{
		{
			name:         "interface listener",
			registryType: registry.RegisteredTypeInterface,
			newListener:  newNacosIntfListener,
		},
		{
			name:         "application listener",
			registryType: registry.RegisteredTypeApplication,
			newListener:  newNacosAppListener,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &mockNamingClient{pollStarted: make(chan struct{})}
			reg := newTestNacosRegistry(client, tt.registryType, nil)
			listener := tt.newListener(client, reg, &model.Registry{}, &mockRegistryEventListener{})
			reg.nacosListeners[tt.registryType] = listener

			assert.NoError(t, reg.DoSubscribe())
			select {
			case <-client.pollStarted:
			case <-time.After(time.Second):
				t.Fatal("listener did not start polling")
			}

			done := make(chan error, 1)
			go func() {
				done <- reg.DoUnsubscribe()
			}()

			select {
			case err := <-done:
				assert.NoError(t, err)
				assert.Equal(t, 1, client.closeCalls())
			case <-time.After(2 * time.Second):
				t.Fatal("DoUnsubscribe blocked waiting for the active listener")
			}
		})
	}
}

type lifecycleNamingClient struct {
	mockNamingClient

	mu             sync.Mutex
	services       nacosModel.ServiceList
	subscribed     []*vo.SubscribeParam
	unsubscribed   []*vo.SubscribeParam
	subscribeErr   error
	unsubscribeErr error
}

func (m *lifecycleNamingClient) GetAllServicesInfo(vo.GetAllServiceInfoParam) (nacosModel.ServiceList, error) {
	return m.services, nil
}

func (m *lifecycleNamingClient) Subscribe(param *vo.SubscribeParam) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.subscribed = append(m.subscribed, param)
	return m.subscribeErr
}

func (m *lifecycleNamingClient) Unsubscribe(param *vo.SubscribeParam) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unsubscribed = append(m.unsubscribed, param)
	return m.unsubscribeErr
}

func (m *lifecycleNamingClient) subscriptionCounts() (int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.subscribed), len(m.unsubscribed)
}

func TestNacosRegistry_DoUnsubscribeRequiresInitialization(t *testing.T) {
	n := &NacosRegistry{}

	err := n.DoUnsubscribe()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "base registry is not initialized")
}

func TestNacosRegistry_ApplicationLifecycle(t *testing.T) {
	client := &lifecycleNamingClient{
		services: nacosModel.ServiceList{Doms: []string{"orders-app"}},
	}
	regConfig := &model.Registry{Group: "test-group", Namespace: "test-namespace"}
	listener := newNacosAppListener(client, nil, regConfig, nil)
	n := newLifecycleRegistry(registry.RegisteredTypeApplication, listener)
	n.client = client
	service := &closeTrackingListener{}
	n.SetSvcListener("orders-app", service)
	snapshot := n.GetAllSvcListener()

	require.NoError(t, n.DoSubscribe())
	require.Eventually(t, func() bool {
		subscribed, _ := client.subscriptionCounts()
		return subscribed == 1
	}, time.Second, 10*time.Millisecond)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, n.DoUnsubscribe())
		}()
	}
	wg.Wait()

	assert.Equal(t, 1, client.closeCalls())
	assert.Equal(t, 1, service.closeCount)
	assert.Empty(t, n.GetAllSvcListener())
	assert.Same(t, service, snapshot["orders-app"])

	subscribed, unsubscribed := client.subscriptionCounts()
	assert.Equal(t, 1, subscribed)
	assert.Equal(t, 1, unsubscribed)
	client.mu.Lock()
	defer client.mu.Unlock()
	assert.Same(t, client.subscribed[0], client.unsubscribed[0])
}

func TestNacosRegistry_InterfaceLifecycle(t *testing.T) {
	client := &lifecycleNamingClient{
		services: nacosModel.ServiceList{Doms: []string{"providers:org.example.OrderService:1.0.0:test-group"}},
	}
	regConfig := &model.Registry{Group: "test-group", Namespace: "test-namespace"}
	listener := newNacosIntfListener(client, nil, regConfig, nil)
	n := newLifecycleRegistry(registry.RegisteredTypeInterface, listener)

	require.NoError(t, n.DoSubscribe())
	require.Eventually(t, func() bool {
		subscribed, _ := client.subscriptionCounts()
		return subscribed == 1
	}, time.Second, 10*time.Millisecond)
	require.NoError(t, n.DoUnsubscribe())

	client.mu.Lock()
	defer client.mu.Unlock()
	require.Len(t, client.subscribed, 1)
	require.Len(t, client.unsubscribed, 1)
	assert.Equal(t, client.subscribed[0].ServiceName, client.unsubscribed[0].ServiceName)
	assert.Same(t, client.subscribed[0], client.unsubscribed[0])
}

func newLifecycleRegistry(registeredType registry.RegisteredType, listener registry.Listener) *NacosRegistry {
	reg := &NacosRegistry{
		nacosListeners: map[registry.RegisteredType]registry.Listener{
			registeredType: listener,
		},
	}
	reg.BaseRegistry = baseRegistry.NewBaseRegistry(reg, &mockRegistryEventListener{}, registeredType)
	return reg
}

// A failed subscription must be retried on the next discovery update. Removing
// a service must release its listener even if Nacos rejects the unsubscribe.
func TestDiscoverySubscriptionsRecoverAndRelease(t *testing.T) {
	type discoveryListener interface {
		updateServiceList([]string) error
		Close()
	}
	for _, name := range []string{"application", "interface"} {
		t.Run(name, func(t *testing.T) {
			client := &lifecycleNamingClient{subscribeErr: errors.New("temporary subscription failure")}
			var listener discoveryListener
			var listenerExit func() <-chan struct{}
			service := "orders-app"
			if name == "application" {
				app := newNacosAppListener(client, nil, &model.Registry{}, nil).(*nacosAppListener)
				listener = app
				listenerExit = func() <-chan struct{} { return app.appInfoMap[service].listener.exit }
			} else {
				intf := newNacosIntfListener(client, nil, &model.Registry{}, nil).(*nacosIntfListener)
				listener = intf
				service = "providers:org.example.OrderService:1.0.0:test-group"
				listenerExit = func() <-chan struct{} {
					return intf.serviceInfoMap["org.example.OrderService:1.0.0:test-group"].listener.exit
				}
			}
			t.Cleanup(listener.Close)
			require.NoError(t, listener.updateServiceList([]string{service}))
			client.subscribeErr = nil
			require.NoError(t, listener.updateServiceList([]string{service}))
			require.Len(t, client.subscribed, 2, "discovery must retry a failed subscription")
			require.NoError(t, listener.updateServiceList([]string{service}))
			require.Len(t, client.subscribed, 2, "unchanged discovery must not subscribe twice")
			exit := listenerExit()

			client.unsubscribeErr = errors.New("Nacos is unavailable during cleanup")
			require.NoError(t, listener.updateServiceList(nil))
			require.Len(t, client.unsubscribed, 1)
			require.Same(t, client.subscribed[1], client.unsubscribed[0])
			select {
			case <-exit:
			default:
				t.Fatal("removing a service must close its listener despite unsubscribe failure")
			}

			require.NoError(t, listener.updateServiceList([]string{service}))
			require.Len(t, client.subscribed, 3, "a reappearing service needs a fresh subscription")
			exit = listenerExit()
			listener.Close()
			listener.Close()
			require.Len(t, client.unsubscribed, 2, "shutdown must release the remaining subscription once")
			require.Same(t, client.subscribed[2], client.unsubscribed[1])
			select {
			case <-exit:
			default:
				t.Fatal("shutdown must close the remaining listener despite unsubscribe failure")
			}
		})
	}
}
