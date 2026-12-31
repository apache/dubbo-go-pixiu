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

package schema

import (
	"strings"
)

import (
	"gopkg.in/yaml.v3"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/common/copyutil"
)

// PluginGroupFilter represents one HTTP filter entry in a reusable PluginGroup
// that can be picked directly into a Listener's httpFilters chain.
type PluginGroupFilter struct {
	Name   string `yaml:"name" json:"name"`
	Config any    `yaml:"config,omitempty" json:"config,omitempty"`
}

// PluginGroup is the canonical persisted representation of an AdminPluginGroup.
type PluginGroup struct {
	Name        string              `yaml:"name" json:"name"`
	Description string              `yaml:"description,omitempty" json:"description,omitempty"`
	HTTPFilters []PluginGroupFilter `yaml:"http_filters" json:"http_filters"`
}

func adminPluginGroupSchema() ObjectSchema {
	return ObjectSchema{
		Kind:        KindAdminPluginGroup,
		Description: "Reusable HTTP filter catalog group whose plugins can be picked into gateway Listeners",
		Fields: map[string]*FieldSchema{
			"description": {
				Type:        FieldTypeString,
				Description: "Optional summary of when to pick this plugin group",
				UI:          UIHints{Component: "text", Group: "identity", Order: 10, Placeholder: "CORS, rate limiting, and OPA authorization chain"},
			},
			"httpFilters": {
				Type:        FieldTypeArray,
				Default:     []any{},
				Description: "Ordered HTTP filters that Listeners can pick individually or as a whole group",
				Items:       adminHTTPFilterItemSchema(constant.HTTPCorsFilter),
				UI:          UIHints{Group: "httpFilters", Order: 20},
			},
		},
	}
}

func validateAdminPluginGroup(object AdminObject) []ValidationIssue {
	var issues []ValidationIssue
	issues = append(issues, validateAdminObjectName(object.Metadata.Name, "plugin group")...)
	issues = append(issues, validateAdminHTTPFilters(object.Spec["httpFilters"], true)...)
	return issues
}

// AdminPluginGroupFromPersisted converts a stored PluginGroup into the
// schema-backed AdminObject shape. Invalid stored values remain representable
// as drafts; compilation validates them.
func AdminPluginGroupFromPersisted(group PluginGroup) AdminObject {
	httpFilters := make([]any, 0, len(group.HTTPFilters))
	for _, filter := range group.HTTPFilters {
		httpFilters = append(httpFilters, httpFilterToSpecMap(filter.Name, filter.Config))
	}
	spec := map[string]any{
		"httpFilters": httpFilters,
	}
	if group.Description != "" {
		spec["description"] = group.Description
	}
	return AdminObject{
		Kind:     KindAdminPluginGroup,
		Metadata: ObjectMetadata{Name: group.Name},
		Spec:     spec,
	}
}

// DecodePluginGroupYAML decodes a single persisted PluginGroup YAML document
// into AdminPluginGroup form data. Unknown fields fail instead of being dropped.
func DecodePluginGroupYAML(data []byte) (AdminObject, error) {
	group, err := decodeSingleDocumentYAML[PluginGroup](data, "PluginGroup YAML")
	if err != nil {
		return AdminObject{}, err
	}
	return AdminPluginGroupFromPersisted(group), nil
}

// CompiledPluginGroup is a validated AdminPluginGroup object and its persisted
// PluginGroup YAML representation.
type CompiledPluginGroup struct {
	Source AdminObject
	Group  PluginGroup
}

func CompileAdminPluginGroup(registry *Registry, object AdminObject) (CompiledPluginGroup, error) {
	normalized, err := normalizeAdminObject(registry, object, KindAdminPluginGroup)
	if err != nil {
		return CompiledPluginGroup{}, err
	}

	group := buildPersistedPluginGroup(normalized)
	return CompiledPluginGroup{
		Source: AdminPluginGroupFromPersisted(group),
		Group:  group,
	}, nil
}

func buildPersistedPluginGroup(normalized AdminObject) PluginGroup {
	group := PluginGroup{
		Name: normalized.Metadata.Name,
	}
	if desc, ok := normalized.Spec["description"].(string); ok {
		group.Description = strings.TrimSpace(desc)
	}
	rawFilters := normalized.Spec["httpFilters"].([]any)
	group.HTTPFilters = make([]PluginGroupFilter, 0, len(rawFilters))
	for _, item := range rawFilters {
		entry := item.(map[string]any)
		filter := PluginGroupFilter{
			Name: entry["name"].(string),
		}
		if cfg, exists := entry["config"]; exists && cfg != nil {
			filter.Config = copyutil.CloneJSONLike(cfg)
		}
		group.HTTPFilters = append(group.HTTPFilters, filter)
	}
	return group
}

// PreviewYAML renders the persisted PluginGroup YAML stored in etcd.
func (c CompiledPluginGroup) PreviewYAML() ([]byte, error) {
	return yaml.Marshal(c.Group)
}
