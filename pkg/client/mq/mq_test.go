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

package mq

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

import (
	"github.com/agiledragon/gomonkey/v2"

	"github.com/stretchr/testify/require"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/client"
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/router"
)

func TestMQSubscriptionOutlivesRegistrationRequest(t *testing.T) {
	for _, unsubscribe := range []bool{false, true} {
		name := "client close"
		if unsubscribe {
			name = "unsubscribe"
		}
		t.Run(name, func(t *testing.T) {
			facade, fake := newTestFacade(t)
			fake.started = make(chan context.Context, 1)
			patches := gomonkey.ApplyFunc(NewKafkaConsumerFacade, func(KafkaConsumerConfig, string) (*KafkaConsumerFacade, error) {
				return facade, nil
			})
			defer patches.Reset()
			patches.ApplyFunc(NewKafkaProviderFacade, func(KafkaProducerConfig) (*KafkaProducerFacade, error) {
				return &KafkaProducerFacade{}, nil
			})
			mqClient, err := NewMQClient(Config{MqType: constant.MQTypeKafka})
			require.NoError(t, err)
			group := t.Name()
			body, err := json.Marshal(MQSubscribeRequest{ConsumerGroup: group, TopicList: []string{"topic"}})
			require.NoError(t, err)
			requestCtx, cancelRequest := context.WithCancel(context.Background())
			defer cancelRequest()
			api := router.API{}
			api.Path = "subscribe/kafka/topic"
			request := &client.Request{
				Context:        requestCtx,
				IngressRequest: httptest.NewRequest("POST", "/subscribe/kafka/topic", bytes.NewReader(body)).WithContext(requestCtx),
				API:            api,
				Timeout:        time.Nanosecond,
			}
			_, err = mqClient.Call(request)
			require.NoError(t, err)
			cancelRequest()
			var consumeCtx context.Context
			select {
			case consumeCtx = <-fake.started:
			case <-time.After(3 * time.Second):
				t.Fatal("registered consumer did not start")
			}
			require.NoError(t, consumeCtx.Err(), "returning from Call must not cancel a subscription")
			_, hasDeadline := consumeCtx.Deadline()
			require.False(t, hasDeadline, "HTTP registration timeout must not bound subscription lifetime")
			if unsubscribe {
				unsubscribeBody, err := json.Marshal(MQUnSubscribeRequest{ConsumerGroup: group})
				require.NoError(t, err)
				api.Path = "unsubscribe/kafka/topic"
				_, err = mqClient.Call(&client.Request{
					IngressRequest: httptest.NewRequest("POST", "/unsubscribe/kafka/topic", bytes.NewReader(unsubscribeBody)),
					API:            api,
				})
				require.NoError(t, err)
			} else {
				require.NoError(t, mqClient.Close())
			}
			require.ErrorIs(t, consumeCtx.Err(), context.Canceled)
			require.Empty(t, mqClient.consumers.byGroup)
			require.NoError(t, mqClient.Close())
			require.Equal(t, 1, fake.closes)

			retry := httptest.NewRequest("POST", "/subscribe/kafka/topic", bytes.NewReader(body))
			_, err = mqClient.Call(&client.Request{
				Context:        retry.Context(),
				IngressRequest: retry,
				API:            request.API,
			})
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestMQSubscribeDoesNotHoldClientLockDuringKafkaSetup(t *testing.T) {
	facade, _ := newTestFacade(t)
	setupStarted := make(chan struct{})
	releaseSetup := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	var err error
	mqClient := &Client{
		ctx:    ctx,
		cancel: cancel,
		consumers: &consumerFacades{
			byGroup: make(map[string]ConsumerFacade),
		},
		consumerFacadeFactory: func(KafkaConsumerConfig, string) (*KafkaConsumerFacade, error) {
			close(setupStarted)
			<-releaseSetup
			return facade, nil
		},
	}
	defer cancel()

	subscribeDone := make(chan error, 1)
	go func() {
		subscribeDone <- mqClient.subscribe(MQSubscribeRequest{
			ConsumerGroup: "slow-setup-group",
			TopicList:     []string{"topic"},
		})
	}()
	select {
	case <-setupStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("Kafka setup did not start")
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- mqClient.Close() }()
	select {
	case err = <-closeDone:
		require.NoError(t, err, "Close must not wait for Kafka setup while holding consumers.mu")
	case <-time.After(1 * time.Second):
		t.Fatal("Close blocked while Kafka setup was in progress")
	}

	close(releaseSetup)
	select {
	case err = <-subscribeDone:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		t.Fatal("subscribe did not finish after Kafka setup was released")
	}
	require.Empty(t, mqClient.consumers.byGroup)
}
