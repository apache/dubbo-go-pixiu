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
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
)

import (
	perrors "github.com/pkg/errors"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/client"
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/logger"
)

var (
	mqClient *Client
	once     sync.Once
)

func NewSingletonMQClient(config Config) *Client {
	if mqClient == nil {
		once.Do(func() {
			var err error
			mqClient, err = NewMQClient(config)
			if err != nil {
				logger.Errorf("create mq client failed, %s", err.Error())
			}
		})
	}
	return mqClient
}

func NewMQClient(config Config) (*Client, error) {
	var c *Client
	switch config.MqType {
	case constant.MQTypeKafka:
		config.KafkaProducerConfig.Timeout = config.Timeout
		pf, err := NewKafkaProviderFacade(config.KafkaProducerConfig)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithCancel(context.Background())
		c = &Client{
			ctx:                   ctx,
			cancel:                cancel,
			consumers:             &consumerFacades{byGroup: make(map[string]ConsumerFacade)},
			consumerFacadeFactory: NewKafkaConsumerFacade,
			producerFacade:        pf,
			kafkaConsumerConfig:   config.KafkaConsumerConfig,
		}
	case constant.MQTypeRocketMQ:
		return nil, perrors.New("rocketmq not support")
	}

	return c, nil
}

type consumerFacades struct {
	mu      sync.Mutex
	byGroup map[string]ConsumerFacade
}

type Client struct {
	cancel                context.CancelFunc
	consumers             *consumerFacades
	ctx                   context.Context
	producerFacade        ProducerFacade
	consumerFacadeFactory func(KafkaConsumerConfig, string) (*KafkaConsumerFacade, error)
	kafkaConsumerConfig   KafkaConsumerConfig
}

func (c Client) Apply() error {
	panic("implement me")
}

func (c Client) Close() error {
	if c.cancel == nil {
		return nil
	}
	c.cancel()
	c.consumers.mu.Lock()
	facades := make([]ConsumerFacade, 0, len(c.consumers.byGroup))
	for group, facade := range c.consumers.byGroup {
		facades = append(facades, facade)
		delete(c.consumers.byGroup, group)
	}
	c.consumers.mu.Unlock()
	for _, facade := range facades {
		facade.Stop()
	}
	return nil
}

func (c Client) Call(req *client.Request) (res any, err error) {
	body, err := io.ReadAll(req.IngressRequest.Body)
	if err != nil {
		return nil, err
	}

	paths := strings.Split(req.API.Path, "/")
	if len(paths) < 3 {
		return nil, perrors.New("failed to send message, broker or Topic not found")
	}

	switch MQActionStrToInt[paths[0]] {
	case MQActionPublish:
		var pReq MQProduceRequest
		err = json.Unmarshal(body, &pReq)
		if err != nil {
			return nil, err
		}
		err = c.producerFacade.Send(pReq.Msg, WithTopic(pReq.Topic))
		if err != nil {
			return nil, err
		}
	case MQActionSubscribe:
		var cReq MQSubscribeRequest
		err = json.Unmarshal(body, &cReq)
		if err != nil {
			return nil, err
		}
		return nil, c.subscribe(cReq)
	case MQActionUnSubscribe:
		var cReq MQUnSubscribeRequest
		err = json.Unmarshal(body, &cReq)
		if err != nil {
			return nil, err
		}
		c.consumers.mu.Lock()
		facade := c.consumers.byGroup[cReq.ConsumerGroup]
		delete(c.consumers.byGroup, cReq.ConsumerGroup)
		c.consumers.mu.Unlock()
		if facade != nil {
			facade.Stop()
		}
	default:
		return nil, perrors.New("failed to get mq action")
	}

	return nil, nil
}

func (c Client) subscribe(req MQSubscribeRequest) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	c.consumers.mu.Lock()
	if c.consumers.byGroup[req.ConsumerGroup] != nil {
		c.consumers.mu.Unlock()
		return nil
	}
	c.consumers.mu.Unlock()

	factory := c.consumerFacadeFactory
	if factory == nil {
		factory = NewKafkaConsumerFacade
	}
	facade, err := factory(c.kafkaConsumerConfig, req.ConsumerGroup)
	if err != nil {
		return err
	}
	// Each subscription outlives its HTTP registration and is owned by this client.
	if err := facade.Subscribe(c.ctx, WithTopics(req.TopicList), WithConsumeUrl(req.ConsumeUrl), WithCheckUrl(req.CheckUrl), WithConsumerGroup(req.ConsumerGroup)); err != nil {
		facade.Stop()
		return err
	}

	c.consumers.mu.Lock()
	if err := c.ctx.Err(); err != nil {
		c.consumers.mu.Unlock()
		facade.Stop()
		return err
	}
	if c.consumers.byGroup[req.ConsumerGroup] != nil {
		c.consumers.mu.Unlock()
		facade.Stop()
		return nil
	}
	c.consumers.byGroup[req.ConsumerGroup] = facade
	c.consumers.mu.Unlock()
	return nil
}

func (c Client) MapParams(req *client.Request) (reqData any, err error) {
	return nil, perrors.New("map params does not support on mq mqClient")
}
