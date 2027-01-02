/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to you under the Apache License, Version 2.0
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

package initialize

import (
	"testing"
)

func TestListenerDraftAndLegacyRoutesRegistered(t *testing.T) {
	want := map[string]bool{
		"GET /config/api/listener/schema":       false,
		"GET /config/api/listener/draft/list":   false,
		"GET /config/api/listener/draft/detail": false,
		"POST /config/api/listener/draft":       false,
		"PUT /config/api/listener/draft":        false,
		"POST /config/api/listener/validate":    false,
		"POST /config/api/listener/preview":     false,
		"GET /config/api/listener/status":       false,
		"GET /config/api/listener/diff":         false,
		"PUT /config/api/listener/publish":      false,
		"GET /config/api/listener/history":      false,
		"PUT /config/api/listener/rollback":     false,
		"DELETE /config/api/listener/draft":     false,
		"PUT /config/api/listener":              false,
		"POST /config/api/listener":             false,
		"DELETE /config/api/listener":           false,
	}
	for _, route := range Routers().Routes() {
		key := route.Method + " " + route.Path
		if _, exists := want[key]; exists {
			want[key] = true
		}
	}
	for key, registered := range want {
		if !registered {
			t.Errorf("route %s is not registered", key)
		}
	}
}
