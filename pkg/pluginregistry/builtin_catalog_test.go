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

package pluginregistry

import (
	"testing"
)

import (
	"github.com/stretchr/testify/require"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/common/extension/filter"
	"github.com/apache/dubbo-go-pixiu/pkg/config/schema"
)

func TestBuiltinHTTPFilterCatalogMatchesRegisteredPlugins(t *testing.T) {
	catalog := schema.BuiltinHTTPFilterCatalog()
	require.NotEmpty(t, catalog)

	for _, entry := range catalog {
		if entry.RequiresBuildTag != "" {
			continue
		}
		plugin, err := filter.GetHttpFilterPlugin(entry.Name)
		require.NoError(t, err, "built-in catalog filter %q is not registered in pkg/pluginregistry", entry.Name)
		require.Equal(t, entry.Name, plugin.Kind())
	}
}
