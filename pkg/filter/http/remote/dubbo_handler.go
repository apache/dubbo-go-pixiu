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

package remote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

import (
	"github.com/pkg/errors"
)

import (
	clientdubbo "github.com/apache/dubbo-go-pixiu/pkg/client/dubbo"
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/config"
	"github.com/apache/dubbo-go-pixiu/pkg/router"
)

var mapSourcePattern = regexp.MustCompile(`^(uri|queryStrings|headers|requestBody)\.([\w\d.-]+)$`)

type DubboHandler struct{}

type outboundBuildState struct {
	service       string
	method        string
	group         string
	version       string
	address       string
	protocol      string
	serialization string
	generic       string
	arguments     []any
	fields        []string
	paramTypes    []string
	optValues     []any
	optField      string
	optTypes      []string
	hasPositional bool
	body          map[string]any
}

func (h *DubboHandler) BuildOutbound(req *http.Request, api router.API) (*clientdubbo.DubboOutboundRequest, error) {
	state, err := h.newState(req, api)
	if err != nil {
		return nil, err
	}

	// First map HTTP sources into invocation state, then validate direct mode and types.
	for _, mp := range api.IntegrationRequest.MappingParams {
		if err := h.applyMapping(state, req, api, mp); err != nil {
			return nil, err
		}
	}

	if err := h.finalizeDirectAddress(state, api.IntegrationRequest); err != nil {
		return nil, err
	}
	if err := h.finalizeArgumentsAndTypes(state, api.IntegrationRequest); err != nil {
		return nil, err
	}

	return &clientdubbo.DubboOutboundRequest{
		Service:       state.service,
		Method:        state.method,
		Group:         state.group,
		Version:       state.version,
		Address:       state.address,
		Protocol:      state.protocol,
		Serialization: state.serialization,
		Generic:       state.generic,
		Arguments:     append([]any(nil), state.arguments...),
		ParamTypes:    append([]string(nil), state.paramTypes...),
	}, nil
}

func (h *DubboHandler) newState(req *http.Request, api router.API) (*outboundBuildState, error) {
	ir := api.IntegrationRequest
	generic, err := clientdubbo.NormalizeGenericMode(string(ir.Generic))
	if err != nil {
		return nil, err
	}

	body, err := h.readRequestBody(req)
	if err != nil {
		return nil, err
	}

	return &outboundBuildState{
		service:       ir.Interface,
		method:        ir.Method,
		group:         ir.Group,
		version:       ir.Version,
		protocol:      h.resolveDeclaredProtocol(ir),
		serialization: strings.TrimSpace(ir.Serialization),
		generic:       generic,
		body:          body,
	}, nil
}

// readRequestBody decodes the request body and puts it back because this handler
// only inspects it. Keep numbers exact until the argument types are known.
func (h *DubboHandler) readRequestBody(req *http.Request) (map[string]any, error) {
	body := map[string]any{}
	if req == nil || req.Body == nil {
		return body, nil
	}

	rawBody, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(rawBody))
	if len(bytes.TrimSpace(rawBody)) == 0 {
		return body, nil
	}

	decoder := json.NewDecoder(bytes.NewReader(rawBody))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			err = errors.New("request body must contain a single JSON object")
		}
		return nil, err
	}
	return body, nil
}

func (h *DubboHandler) resolveDeclaredProtocol(ir config.IntegrationRequest) string {
	if protocol := clientdubbo.NormalizeReferenceProtocol(ir.Protocol); protocol != "" {
		return protocol
	}
	if protocol := clientdubbo.NormalizeReferenceProtocol(ir.RequestType); protocol != "" {
		return protocol
	}
	return "dubbo"
}

func (h *DubboHandler) applyMapping(state *outboundBuildState, req *http.Request, api router.API, mp config.MappingParam) error {
	value, err := h.readSourceValue(state, req, api, mp.Name)
	if err != nil {
		return err
	}

	// opt.* rewrites invoke metadata; numeric MapTo fills positional arguments.
	if strings.HasPrefix(mp.MapTo, "opt.") {
		return h.applyOptMapping(state, mp, value)
	}

	pos, err := strconv.Atoi(strings.TrimSpace(mp.MapTo))
	if err != nil || pos < 0 {
		return errors.Errorf("Parameter mapping %v incorrect", mp)
	}

	mapType := strings.TrimSpace(mp.MapType)
	if mapType != "" && !clientdubbo.IsJSONTextGenericMode(state.generic) && !clientdubbo.IsSupportedMapType(mapType) {
		return errors.Errorf("Invalid parameter type: %s", mapType)
	}

	if pos >= len(state.arguments) {
		state.arguments = append(state.arguments, make([]any, pos+1-len(state.arguments))...)
		state.paramTypes = append(state.paramTypes, make([]string, pos+1-len(state.paramTypes))...)
		state.fields = append(state.fields, make([]string, pos+1-len(state.fields))...)
	}
	state.arguments[pos] = value
	state.fields[pos] = strings.TrimPrefix(mp.Name, "requestBody.")
	state.paramTypes[pos] = mapType
	state.hasPositional = true
	return nil
}

func (h *DubboHandler) readSourceValue(state *outboundBuildState, req *http.Request, api router.API, source string) (any, error) {
	from, keys, err := h.parseMapSource(source)
	if err != nil {
		return nil, err
	}

	switch from {
	case constant.QueryStrings:
		return h.readQueryValue(req, keys)
	case constant.Headers:
		return h.readHeaderValue(req, keys)
	case constant.RequestBody:
		return h.readBodyValue(state.body, keys)
	case constant.RequestURI:
		return h.readURIValue(req, api, keys)
	default:
		return nil, errors.Errorf("unsupported mapping source %q", from)
	}
}

func (h *DubboHandler) applyOptMapping(state *outboundBuildState, mp config.MappingParam, value any) error {
	optKey := strings.TrimSpace(strings.TrimPrefix(mp.MapTo, "opt."))
	switch optKey {
	case "group":
		return applyStringOptValue(&state.group, "Group", value)
	case "version":
		return applyStringOptValue(&state.version, "Version", value)
	case "interface":
		return applyStringOptValue(&state.service, "Interface", value)
	case "method":
		return applyStringOptValue(&state.method, "Method", value)
	case "values":
		values, err := h.normalizeOptValues(value)
		if err != nil {
			return err
		}
		state.optValues = values
		state.optField = strings.TrimPrefix(mp.Name, "requestBody.")
		if state.optTypes == nil && strings.TrimSpace(mp.MapType) != "" {
			types, err := h.normalizeOptTypes(mp.MapType)
			if err != nil {
				return err
			}
			state.optTypes = types
		}
		return nil
	case "types":
		types, err := h.normalizeOptTypes(value)
		if err != nil {
			return err
		}
		state.optTypes = types
		return nil
	case "application":
		return errors.Errorf("deprecated opt mapping: %s", mp.MapTo)
	default:
		return errors.Errorf("unknown opt mapping: %s", mp.MapTo)
	}
}

func applyStringOptValue(target *string, name string, value any) error {
	v, ok := value.(string)
	if !ok {
		return errors.Errorf("%s value is not string", name)
	}
	*target = v
	return nil
}

func (h *DubboHandler) parseMapSource(source string) (string, []string, error) {
	matches := mapSourcePattern.FindStringSubmatch(source)
	if matches == nil {
		return "", nil, errors.New("Parameter mapping config incorrect. Please fix it")
	}
	return matches[1], strings.Split(matches[2], "."), nil
}

func (h *DubboHandler) readQueryValue(req *http.Request, keys []string) (any, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("request url is nil")
	}
	value := req.URL.Query().Get(keys[0])
	if value == "" {
		return nil, errors.Errorf("Query parameter %v does not exist", keys)
	}
	return value, nil
}

func (h *DubboHandler) readHeaderValue(req *http.Request, keys []string) (any, error) {
	if req == nil {
		return nil, errors.New("request is nil")
	}
	value := req.Header.Get(keys[0])
	if value == "" {
		return nil, errors.Errorf("Header %s not found", keys[0])
	}
	return value, nil
}

func (h *DubboHandler) readBodyValue(body map[string]any, keys []string) (any, error) {
	if len(keys) > 0 && keys[0] == constant.DefaultBodyAll {
		return body, nil
	}
	if len(keys) == 0 {
		return nil, errors.New("request body mapping keys are empty")
	}

	current, ok := body[keys[0]]
	if !ok {
		return nil, errors.Errorf("%s does not exist in request body", keys[0])
	}
	if len(keys) == 1 {
		return current, nil
	}

	next, ok := current.(map[string]any)
	if !ok {
		return nil, errors.Errorf("%s is not a map structure. It contains %v", keys[0], current)
	}
	return h.readBodyValue(next, keys[1:])
}

func (h *DubboHandler) readURIValue(req *http.Request, api router.API, keys []string) (any, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("request url is nil")
	}
	values := router.GetURIParams(&api, *req.URL)
	if values == nil {
		return nil, errors.Errorf("URI parameter %s not found", strings.Join(keys, "."))
	}
	name := strings.Join(keys, ".")
	value := values.Get(name)
	if value == "" {
		return nil, errors.Errorf("URI parameter %s not found", name)
	}
	return value, nil
}

func (h *DubboHandler) normalizeOptTypes(value any) ([]string, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case string:
		if strings.TrimSpace(v) == "" {
			return []string{}, nil
		}
		parts := strings.Split(v, ",")
		types := make([]string, len(parts))
		for i, part := range parts {
			types[i] = strings.TrimSpace(part)
		}
		return types, nil
	case []string:
		types := make([]string, len(v))
		for i, item := range v {
			types[i] = strings.TrimSpace(item)
		}
		return types, nil
	case []any:
		types := make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, errors.New("opt.types must be string or string array")
			}
			types[i] = strings.TrimSpace(s)
		}
		return types, nil
	default:
		return nil, errors.New("opt.types must be string or string array")
	}
}

func (h *DubboHandler) normalizeOptValues(value any) ([]any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []any:
		return append([]any(nil), v...), nil
	case []string:
		values := make([]any, len(v))
		for i, item := range v {
			values[i] = item
		}
		return values, nil
	case string:
		if v == "" {
			return []any{}, nil
		}
		return []any{v}, nil
	default:
		return []any{value}, nil
	}
}

func (h *DubboHandler) finalizeDirectAddress(state *outboundBuildState, ir config.IntegrationRequest) error {
	rawURL := strings.TrimSpace(ir.URL)
	if rawURL == "" {
		return nil
	}
	if state.serialization == "" {
		return errors.New("direct generic invoke requires serialization")
	}

	if !strings.Contains(rawURL, "://") {
		if state.protocol == "" {
			return errors.New("direct generic invoke requires protocol")
		}
		state.address = rawURL
		return nil
	}

	// Direct URLs bypass registry lookup and must match the declared protocol.
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}

	directProtocol, err := clientdubbo.DirectURLProtocol(rawURL)
	if err != nil {
		return err
	}
	declaredProtocol := clientdubbo.NormalizeReferenceProtocol(ir.Protocol)
	if declaredProtocol != "" && declaredProtocol != directProtocol {
		return errors.Errorf("direct protocol mismatch: url=%s protocol=%s", directProtocol, declaredProtocol)
	}

	state.protocol = directProtocol
	state.address = u.Host
	return nil
}

func (h *DubboHandler) finalizeArgumentsAndTypes(state *outboundBuildState, ir config.IntegrationRequest) error {
	if state.hasPositional && state.optValues != nil {
		return errors.New("positional mappings and opt.values are mutually exclusive")
	}
	if state.optValues != nil {
		state.arguments = append([]any(nil), state.optValues...)
	}

	// gson and protobuf-json hand the request message to the provider as text,
	// so they take one argument instead of a list of typed arguments.
	if clientdubbo.IsJSONTextGenericMode(state.generic) {
		return h.finalizeJSONTextArguments(state, ir)
	}

	// Generic invoke requires values and Java parameter types to stay aligned.
	if ir.ParameterTypes != nil {
		state.paramTypes = append([]string(nil), ir.ParameterTypes...)
		return h.coerceDeclaredArguments(state)
	}
	if state.optTypes != nil {
		state.paramTypes = append([]string(nil), state.optTypes...)
		return h.coerceDeclaredArguments(state)
	}
	if strings.TrimSpace(ir.URL) != "" {
		return errors.New("direct generic invoke requires parameterTypes")
	}

	// Registry mode applies positional mapType before inferring omitted types.
	if !state.hasPositional {
		state.paramTypes = make([]string, len(state.arguments))
	}
	if err := h.coerceDeclaredArguments(state); err != nil {
		return err
	}
	for i, name := range clientdubbo.InferJavaClassNames(state.arguments) {
		if state.paramTypes[i] == "" {
			state.paramTypes[i] = name
		}
	}
	return nil
}

func (h *DubboHandler) coerceDeclaredArguments(state *outboundBuildState) error {
	if len(state.arguments) != len(state.paramTypes) {
		return errors.New("direct generic invoke requires values to match parameterTypes")
	}

	for i, value := range state.arguments {
		var field string
		if state.hasPositional {
			field = state.fields[i]
		} else {
			field = fmt.Sprintf("%s[%d]", state.optField, i)
		}
		mapped, err := clientdubbo.CoerceArgument(field, state.paramTypes[i], value)
		if err != nil {
			return err
		}
		state.arguments[i] = mapped
	}
	_, err := restoreUntypedNumbers(state.arguments)
	return err
}

// Preserve the previous float64 representation for undeclared numbers, including
// fields inside POJOs. Run after all mappings in case they share a body field.
func restoreUntypedNumbers(value any) (any, error) {
	var err error
	switch v := value.(type) {
	case json.Number:
		return v.Float64()
	case []any:
		for i, item := range v {
			if v[i], err = restoreUntypedNumbers(item); err != nil {
				return nil, errors.Wrapf(err, "[%d]", i)
			}
		}
	case map[string]any:
		for key, item := range v {
			if v[key], err = restoreUntypedNumbers(item); err != nil {
				return nil, errors.Wrap(err, key)
			}
		}
	}
	return value, nil
}

// finalizeJSONTextArguments renders the mapped value as the single JSON text
// argument that the gson and protobuf-json modes send, and keeps the declared
// parameter types describing one message. The type comes from parameterTypes,
// from opt.types, or from the mapType of a positional mapping; the text itself
// never supplies it.
func (h *DubboHandler) finalizeJSONTextArguments(state *outboundBuildState, ir config.IntegrationRequest) error {
	if len(state.arguments) != 1 {
		return errors.Errorf("generic mode %s requires exactly one argument, got %d", state.generic, len(state.arguments))
	}

	payload, err := clientdubbo.EncodeJSONTextArgument(state.arguments[0])
	if err != nil {
		return err
	}
	state.arguments = []any{payload}

	switch {
	case ir.ParameterTypes != nil:
		state.paramTypes = append([]string(nil), ir.ParameterTypes...)
	case state.optTypes != nil:
		state.paramTypes = append([]string(nil), state.optTypes...)
	case state.hasPositional && len(state.paramTypes) == 1 && strings.TrimSpace(state.paramTypes[0]) != "":
		state.paramTypes = []string{strings.TrimSpace(state.paramTypes[0])}
	case strings.TrimSpace(ir.URL) != "":
		return errors.New("direct generic invoke requires parameterTypes")
	default:
		// The declared type names the request message. A Java provider looks the
		// method up by that name, and JSON text cannot tell it which one to use:
		// inferring from the text can only produce java.lang.String.
		return errors.Errorf("generic mode %s requires parameterTypes to name the request message", state.generic)
	}

	if len(state.paramTypes) != 1 {
		return errors.Errorf("generic mode %s requires exactly one parameter type, got %d", state.generic, len(state.paramTypes))
	}
	return nil
}
