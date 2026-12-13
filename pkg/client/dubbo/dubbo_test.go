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

package dubbo

import (
	"errors"
	"fmt"
	"net"
	"testing"
)

import (
	"dubbo.apache.org/dubbo-go/v3/common/rpcerror"

	perrors "github.com/pkg/errors"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClose(t *testing.T) {
	client := SingletonDubboClient()
	client.GenericServicePool["key1"] = nil
	client.GenericServicePool["key2"] = nil
	client.GenericServicePool["key3"] = nil
	client.GenericServicePool["key4"] = nil
	assert.Equal(t, 4, len(client.GenericServicePool))
	client.Close()
	assert.Equal(t, 0, len(client.GenericServicePool))
}

func TestApply(t *testing.T) {
	dClient := NewDubboClient()
	err := dClient.Apply()
	assert.Nil(t, err)
}

func TestNormalizeDubboCallError(t *testing.T) {
	baseTimeout := rpcerror.NewKindError(rpcerror.KindTimeout, "maybe the client read timeout")
	nonTimeoutKind := rpcerror.NewKindError(rpcerror.KindServiceUnavailable, "upstream timeout unavailable")
	textOnlyTimeout := errors.New("java.util.concurrent.TimeoutException: business timeout")

	tests := []struct {
		name        string
		err         error
		wantTimeout bool
	}{
		{
			name:        "nil error",
			err:         nil,
			wantTimeout: false,
		},
		{
			name:        "direct dubbo-go typed timeout",
			err:         baseTimeout,
			wantTimeout: true,
		},
		{
			name:        "perrors.WithStack wrapped typed timeout",
			err:         perrors.WithStack(baseTimeout),
			wantTimeout: true,
		},
		{
			name:        "perrors.Wrap wrapped typed timeout",
			err:         perrors.Wrap(baseTimeout, "dubbo invoke failed"),
			wantTimeout: true,
		},
		{
			name:        "fmt.Errorf wrapped typed timeout",
			err:         fmt.Errorf("generic invoke failed: %w", baseTimeout),
			wantTimeout: true,
		},
		{
			name:        "non-timeout rpcerror kind with timeout text",
			err:         nonTimeoutKind,
			wantTimeout: false,
		},
		{
			name:        "timeout text without timeout cause",
			err:         textOnlyTimeout,
			wantTimeout: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeDubboCallError(tt.err)
			if tt.err == nil {
				assert.Nil(t, got)
				return
			}

			var netErr net.Error
			isNetErr := errors.As(got, &netErr)
			if tt.wantTimeout {
				require.True(t, isNetErr, "expected net.Error, got %T (%v)", got, got)
				assert.True(t, netErr.Timeout())
				assert.False(t, netErr.Temporary())
				assert.Equal(t, tt.err.Error(), got.Error())
				assert.ErrorIs(t, got, baseTimeout)
				assert.Equal(t, rpcerror.KindTimeout, rpcerror.KindOf(got))
				return
			}

			assert.False(t, isNetErr, "did not expect net.Error for %v", tt.err)
			assert.Same(t, tt.err, got)
		})
	}
}
