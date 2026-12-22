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
	want := map[string]struct{}{
		"GET /config/api/plugin_group/list":         {},
		"GET /config/api/plugin_group/detail":       {},
		"POST /config/api/plugin_group":             {},
		"PUT /config/api/plugin_group":              {},
		"DELETE /config/api/plugin_group":           {},
		"GET /config/api/plugin_group/schema":       {},
		"GET /config/api/plugin_group/draft/list":   {},
		"GET /config/api/plugin_group/draft/detail": {},
		"POST /config/api/plugin_group/draft":       {},
		"PUT /config/api/plugin_group/draft":        {},
		"POST /config/api/plugin_group/validate":    {},
		"POST /config/api/plugin_group/preview":     {},
		"GET /config/api/plugin_group/status":       {},
		"GET /config/api/plugin_group/diff":         {},
		"PUT /config/api/plugin_group/publish":      {},
		"GET /config/api/plugin_group/history":      {},
		"PUT /config/api/plugin_group/rollback":     {},
		"DELETE /config/api/plugin_group/draft":     {},
	}
	for _, route := range Routers().Routes() {
		delete(want, route.Method+" "+route.Path)
	}
	for key := range want {
		t.Errorf("route %s is not registered", key)
	}
}
