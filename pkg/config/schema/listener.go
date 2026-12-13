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
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

import (
	"google.golang.org/protobuf/types/known/structpb"

	"gopkg.in/yaml.v3"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/common/copyutil"
	legacyconfig "github.com/apache/dubbo-go-pixiu/pkg/config"
)

func adminListenerSchema() ObjectSchema {
	return ObjectSchema{
		Kind:        KindAdminListener,
		Description: "HTTP listener, static routes, and HTTP filter chain published to the Pixiu runtime",
		Fields: map[string]*FieldSchema{
			"address": {
				Type:     FieldTypeObject,
				Required: true,
				Properties: map[string]*FieldSchema{
					"address": {
						Type:     FieldTypeString,
						Required: true,
						UI:       UIHints{Component: "text", Order: 10, Placeholder: "0.0.0.0"},
					},
					"port": {
						Type:     FieldTypeInteger,
						Required: true,
						Minimum:  floatPointer(1),
						Maximum:  floatPointer(65535),
						UI:       UIHints{Component: "number", Order: 20},
					},
					"name": {
						Type: FieldTypeString,
						UI:   UIHints{Component: "text", Order: 30, Placeholder: "http", Advanced: true},
					},
				},
				UI: UIHints{Group: "address", Order: 10},
			},
			"routes": {
				Type:    FieldTypeArray,
				Default: []any{},
				Items: &FieldSchema{
					Type: FieldTypeObject,
					Properties: map[string]*FieldSchema{
						"match": {
							Type:     FieldTypeObject,
							Required: true,
							Properties: map[string]*FieldSchema{
								"prefix": {
									Type:     FieldTypeString,
									Required: true,
									Pattern:  `^/`,
									UI:       UIHints{Component: "text", Order: 10, Placeholder: "/"},
								},
							},
						},
						"route": {
							Type:     FieldTypeObject,
							Required: true,
							Properties: map[string]*FieldSchema{
								"cluster": {
									Type:     FieldTypeString,
									Required: true,
									UI:       UIHints{Component: "text", Order: 10, Placeholder: "user-cluster"},
								},
								"clusterNotFoundResponseCode": {
									Type:    FieldTypeInteger,
									Minimum: floatPointer(100),
									Maximum: floatPointer(599),
									UI:      UIHints{Component: "number", Order: 20, Placeholder: "503", Advanced: true},
								},
							},
						},
					},
				},
				UI: UIHints{Group: "routes", Order: 20},
			},
			"httpFilters": {
				Type:    FieldTypeArray,
				Default: []any{},
				Items: &FieldSchema{
					Type: FieldTypeObject,
					Properties: map[string]*FieldSchema{
						"name": {
							Type:     FieldTypeString,
							Required: true,
							UI:       UIHints{Component: "text", Order: 10, Placeholder: "dgp.filter.http.httpproxy"},
						},
						"config": {
							Type:         FieldTypeObject,
							AllowUnknown: true,
							UI:           UIHints{Component: "yaml", Order: 20, Advanced: true},
						},
					},
				},
				UI: UIHints{Group: "httpFilters", Order: 30},
			},
		},
	}
}

func validateAdminListener(object AdminObject) []ValidationIssue {
	var issues []ValidationIssue
	issues = append(issues, validateAdminListenerName(object.Metadata.Name)...)
	issues = append(issues, validateAdminListenerAddress(object.Spec["address"])...)
	issues = append(issues, validateAdminListenerRoutes(object.Spec["routes"])...)
	issues = append(issues, validateAdminListenerHTTPFilters(object.Spec["httpFilters"])...)
	return issues
}

func validateAdminListenerName(name string) []ValidationIssue {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil // validateEnvelope already reports missing metadata.name.
	}
	if strings.Contains(name, "/") {
		return []ValidationIssue{issue("metadata.name", "invalid", "listener name must not contain '/'")}
	}
	if trimmed != name {
		return []ValidationIssue{issue("metadata.name", "invalid", "listener name must not have leading or trailing whitespace")}
	}
	return nil
}

func validateAdminListenerAddress(raw any) []ValidationIssue {
	addressObj, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	const addressPath = "spec.address.address"
	var issues []ValidationIssue
	if address, ok := addressObj["address"].(string); ok {
		trimmed := strings.TrimSpace(address)
		switch {
		case trimmed == "":
			issues = append(issues, issue(addressPath, "required", "address is required"))
		case trimmed != address:
			issues = append(issues, issue(addressPath, "invalid", "address must not have leading or trailing whitespace"))
		case !isValidListenerAddress(address):
			issues = append(issues, issue(addressPath, "invalid", "address must be a valid IP address or hostname"))
		}
	}
	if name, ok := addressObj["name"].(string); ok && strings.TrimSpace(name) != name {
		issues = append(issues, issue("spec.address.name", "invalid", "address name must not have leading or trailing whitespace"))
	}
	return issues
}

func isValidListenerAddress(address string) bool {
	if net.ParseIP(address) != nil {
		return true
	}
	if strings.Contains(address, ":") {
		return false
	}
	return isValidListenerHostname(address)
}

func isValidListenerHostname(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !isValidHostnameLabel(label) {
			return false
		}
	}
	return !isAllDigits(labels[len(labels)-1])
}

func isValidHostnameLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 {
		return false
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		ch := label[i]
		isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isDigit := ch >= '0' && ch <= '9'
		if !isAlpha && !isDigit && ch != '-' {
			return false
		}
	}
	return true
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

func validateAdminListenerRoutes(raw any) []ValidationIssue {
	routes, ok := raw.([]any)
	if !ok {
		return nil
	}
	var issues []ValidationIssue
	for index, item := range routes {
		routeItem, ok := item.(map[string]any)
		if !ok {
			continue
		}
		routeTarget, ok := routeItem["route"].(map[string]any)
		if !ok {
			continue
		}
		cluster, ok := routeTarget["cluster"].(string)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(cluster)
		path := fmt.Sprintf("spec.routes[%d].route.cluster", index)
		switch {
		case trimmed == "":
			issues = append(issues, issue(path, "required", "cluster is required"))
		case trimmed != cluster:
			issues = append(issues, issue(path, "invalid", "cluster must not have leading or trailing whitespace"))
		}
	}
	return issues
}

func validateAdminListenerHTTPFilters(raw any) []ValidationIssue {
	filters, ok := raw.([]any)
	if !ok {
		return nil
	}
	var issues []ValidationIssue
	for index, item := range filters {
		issues = append(issues, validateAdminListenerHTTPFilter(index, item)...)
	}
	return issues
}

func validateAdminListenerHTTPFilter(index int, item any) []ValidationIssue {
	filterItem, ok := item.(map[string]any)
	if !ok {
		return nil
	}
	var issues []ValidationIssue
	if name, ok := filterItem["name"].(string); ok {
		trimmed := strings.TrimSpace(name)
		path := fmt.Sprintf("spec.httpFilters[%d].name", index)
		switch {
		case trimmed == "":
			issues = append(issues, issue(path, "required", "filter name is required"))
		case trimmed != name:
			issues = append(issues, issue(path, "invalid", "filter name must not have leading or trailing whitespace"))
		}
	}
	cfg, exists := filterItem["config"]
	if !exists || cfg == nil {
		return issues
	}
	cfgMap, ok := cfg.(map[string]any)
	if !ok {
		return issues // schema type validation already reports non-object configs.
	}
	if _, err := structpb.NewStruct(cfgMap); err != nil {
		path := fmt.Sprintf("spec.httpFilters[%d].config", index)
		issues = append(issues, issue(path, "invalid", fmt.Sprintf("filter config is not xDS struct compatible: %v", err)))
	}
	return issues
}

// AdminListenerFromLegacy converts the legacy runtime Listener representation
// into the schema-backed AdminObject shape. Invalid legacy values remain
// representable as drafts; compilation validates them.
func AdminListenerFromLegacy(listener legacyconfig.Listener) AdminObject {
	address := map[string]any{
		"address": listener.Address.SocketAddress.Address,
		"port":    listener.Address.SocketAddress.Port,
	}
	if listener.Address.Name != "" {
		address["name"] = listener.Address.Name
	}

	routes := make([]any, 0, len(listener.RouteConfig.Routes))
	for _, entry := range listener.RouteConfig.Routes {
		routeTarget := map[string]any{
			"cluster": entry.Route.Cluster,
		}
		if entry.Route.ClusterNotFoundResponseCode != 0 {
			routeTarget["clusterNotFoundResponseCode"] = entry.Route.ClusterNotFoundResponseCode
		}
		routes = append(routes, map[string]any{
			"match": map[string]any{
				"prefix": entry.Match.Prefix,
			},
			"route": routeTarget,
		})
	}

	httpFilters := make([]any, 0, len(listener.HTTPFilters))
	for _, filter := range listener.HTTPFilters {
		filterMap := map[string]any{
			"name": filter.Name,
		}
		if filter.Config != nil {
			filterMap["config"] = copyutil.CloneJSONLike(filter.Config)
		}
		httpFilters = append(httpFilters, filterMap)
	}

	return AdminObject{
		Kind:     KindAdminListener,
		Metadata: ObjectMetadata{Name: listener.Name},
		Spec: map[string]any{
			"address":     address,
			"routes":      routes,
			"httpFilters": httpFilters,
		},
	}
}

// decodeLegacyListenerYAML decodes a single legacy runtime Listener YAML
// document into AdminListener form data. Unknown fields fail instead of being
// silently dropped.
func decodeLegacyListenerYAML(data []byte) (AdminObject, error) {
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	var listener legacyconfig.Listener
	if err := decoder.Decode(&listener); err != nil {
		return AdminObject{}, fmt.Errorf("decode legacy Listener YAML: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return AdminObject{}, errors.New("legacy Listener YAML must contain one document")
		}
		return AdminObject{}, fmt.Errorf("decode legacy Listener YAML: %w", err)
	}
	return AdminListenerFromLegacy(listener), nil
}

// CompiledListener is a validated AdminListener object and its legacy runtime
// Listener representation.
type CompiledListener struct {
	Source   AdminObject
	Listener legacyconfig.Listener
}

func CompileAdminListener(registry *Registry, object AdminObject) (CompiledListener, error) {
	if registry == nil {
		return CompiledListener{}, errors.New("admin object schema registry is nil")
	}
	normalized, err := registry.Normalize(object)
	if err != nil {
		return CompiledListener{}, err
	}
	if normalized.Kind != KindAdminListener {
		return CompiledListener{}, fmt.Errorf("cannot compile kind %q", normalized.Kind)
	}

	listener := buildRuntimeListener(normalized)
	return CompiledListener{
		Source:   AdminListenerFromLegacy(listener),
		Listener: listener,
	}, nil
}

func buildRuntimeListener(normalized AdminObject) legacyconfig.Listener {
	address := normalized.Spec["address"].(map[string]any)
	port, _ := numericValue(address["port"])
	var listener legacyconfig.Listener
	listener.Name = normalized.Metadata.Name
	listener.Address.SocketAddress.Address = address["address"].(string)
	listener.Address.SocketAddress.Port = int(port)
	if name, ok := address["name"].(string); ok {
		listener.Address.Name = name
	}
	listener.RouteConfig = compileListenerRoutes(normalized.Spec["routes"].([]any))
	listener.HTTPFilters = compileListenerHTTPFilters(normalized.Spec["httpFilters"].([]any))
	return listener
}

func compileListenerRoutes(rawRoutes []any) legacyconfig.RouteConfig {
	var routeConfig legacyconfig.RouteConfig
	for _, item := range rawRoutes {
		entry := item.(map[string]any)
		matchMap := entry["match"].(map[string]any)
		routeMap := entry["route"].(map[string]any)
		var compiled struct {
			Match struct {
				Prefix string `yaml:"prefix" json:"prefix"`
			} `yaml:"match" json:"match"`
			Route struct {
				Cluster                     string `yaml:"cluster" json:"cluster"`
				ClusterNotFoundResponseCode int    `yaml:"cluster_not_found_response_code" json:"cluster_not_found_response_code"`
			} `yaml:"route" json:"route"`
		}
		compiled.Match.Prefix = matchMap["prefix"].(string)
		compiled.Route.Cluster = routeMap["cluster"].(string)
		if codeRaw, exists := routeMap["clusterNotFoundResponseCode"]; exists && codeRaw != nil {
			code, _ := numericValue(codeRaw)
			compiled.Route.ClusterNotFoundResponseCode = int(code)
		}
		routeConfig.Routes = append(routeConfig.Routes, compiled)
	}
	return routeConfig
}

func compileListenerHTTPFilters(rawFilters []any) legacyconfig.HTTPFilters {
	if len(rawFilters) == 0 {
		return nil
	}
	filters := make(legacyconfig.HTTPFilters, 0, len(rawFilters))
	for _, item := range rawFilters {
		entry := item.(map[string]any)
		var filter struct {
			Name   string `yaml:"name" json:"name"`
			Config any    `yaml:"config" json:"config"`
		}
		filter.Name = entry["name"].(string)
		if cfg, exists := entry["config"]; exists && cfg != nil {
			filter.Config = copyutil.CloneJSONLike(cfg)
		}
		filters = append(filters, filter)
	}
	return filters
}

// PreviewYAML renders the exact runtime Listener YAML published to etcd.
func (c CompiledListener) PreviewYAML() ([]byte, error) {
	return yaml.Marshal(c.Listener)
}
