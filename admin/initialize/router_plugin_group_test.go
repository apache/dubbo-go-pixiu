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

package initialize

import (
	"testing"
)

func TestPluginGroupPublishRouteRegistered(t *testing.T) {
	for _, route := range Routers().Routes() {
		if route.Method == "PUT" && route.Path == "/config/api/plugin_group/publish" {
			return
		}
	}
	t.Fatal("PUT /config/api/plugin_group/publish is not registered")
}

func TestPluginGroupDraftAndCRUDRoutesRegistered(t *testing.T) {
	want := map[string]bool{
		"GET /config/api/plugin_group/list":         false,
		"GET /config/api/plugin_group/detail":       false,
		"POST /config/api/plugin_group":             false,
		"PUT /config/api/plugin_group":              false,
		"DELETE /config/api/plugin_group":           false,
		"GET /config/api/plugin_group/schema":       false,
		"GET /config/api/plugin_group/draft/list":   false,
		"GET /config/api/plugin_group/draft/detail": false,
		"POST /config/api/plugin_group/draft":       false,
		"PUT /config/api/plugin_group/draft":        false,
		"POST /config/api/plugin_group/validate":    false,
		"POST /config/api/plugin_group/preview":     false,
		"GET /config/api/plugin_group/status":       false,
		"GET /config/api/plugin_group/diff":         false,
		"PUT /config/api/plugin_group/publish":      false,
		"GET /config/api/plugin_group/history":      false,
		"PUT /config/api/plugin_group/rollback":     false,
		"DELETE /config/api/plugin_group/draft":     false,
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
