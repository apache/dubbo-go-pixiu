# Backend API Documentation

**English** | [中文](API_CN.md)

This API documentation describes the backend operations of the Pixiu management platform, including APIs for managing API route bindings (AdminRouteBinding), plugin groups (PluginGroup), and OPA policies. Pixiu provides APIs to help users manage API gateway route mappings, plugin configurations, and request handling. The examples in this document cover common request and response formats and show how to test the APIs using Postman.

Whether you are creating new API routes, modifying existing configurations, or managing plugin groups, this document provides clear steps and necessary API details, making it easier for developers to get started and integrate quickly.

More detailed API descriptions can be found in the [Swagger documentation](./doc/swagger.json).

## Response Codes

* **code**:

    * `10001`: Success
    * `10002`: Data not found
    * `10003`: Concurrent operation, please refresh the page and try again

* **data**: Typically, data will be in YAML format.

## Account APIs

Account APIs use the JWT returned at login in the `token` request header. `POST /register` is available only to administrators and creates another administrator account. Configuration and OPA policy APIs under `/config/api/*` also require an administrator role. Usernames must contain 1–255 characters; passwords must contain 8–128 characters.

```http
POST /register HTTP/1.1
Host: 127.0.0.1:8081
Content-Type: application/x-www-form-urlencoded
token: <JWT returned at login>

username=operator&password=change-me-123
```

On a new installation, the backend initializes `admin` / `pixiuadmin` if the `admin` account does not exist. Change the default password from the Admin v2 Account page after signing in.

At startup, the backend adds a unique username index to existing `pixiu_user` tables when needed. If duplicate usernames already exist, startup stops and leaves the data unchanged; resolve those duplicates manually before restarting. On the first startup after this account update, only the `admin` account remains an administrator: existing accounts and passwords are preserved, while other legacy administrator accounts are demoted to users. This migration runs once; accounts registered afterward remain administrators.

## I. Basic Information

### 1.1 Get Basic Information

**Request**:

```http
GET /config/api/base HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

**Response**:

```json
{
  "code": "10001",
  "data": "name: pixiu\ndescription: pixiu111 sample\npluginFilePath: \"\"\n"
}
```

### 1.2 Create or Modify Basic Information

**Request**:

```http
POST /config/api/base HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
cache-control: no-cache
```

**Form Data**:

```text
Content-Disposition: form-data; name="content"
name: pixiu
description: pixiu111 sample
```

## II. API Routes

New API routes are managed through AdminRouteBinding objects and compiled to the existing Resource/Method runtime format. The legacy Resource/Method Admin CRUD and publish endpoints remain available for older clients and continue to use the old etcd keys. Existing legacy records are not imported into AdminRouteBinding drafts; use the new API to manage new routes, and use the compatibility endpoints to manage old records.

### 2.1 Get API Route Schema

**Request**:

```http
GET /config/api/route/schema HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

The response data is an array containing only the AdminRouteBinding schema used by the editor.

The current route model keeps the backend reference, service selection, and
invocation policy separate. A registry-backed draft has this shape:

```yaml
kind: AdminRouteBinding
metadata:
  name: user-get
spec:
  entry:
    protocol: http
    path: /api/v1/users/:id
    method: GET
  backendRef:
    type: registry
  serviceSelection:
    application: UserProvider
    interface: com.example.user.UserService
    group: stable
    version: 1.0.0
  invocation:
    method: GetUser
    timeout: 750ms
    parameters:
      - from: uri.id
        to: 0
        type: java.lang.String
  enabled: true
```

`timeout` is a positive Go duration. URI mappings must correspond one-to-one
with `:name` path segments. `backendRef.type` is currently fixed to `registry`;
services are resolved from the registry set configured on the listener's
`dgp.filter.http.dubboproxy` filter. `serviceSelection.application` and
`interface` identify the service. The legacy `target.cluster` value is migrated
to `integrationRequest.clusterName`; it does not choose a registry.
See the [Dubbo registry configuration example](../docs/sample/dubbo/dubbo-registry.md)
for the runtime registry setup. Objects written by PR #1046 using `target` and
`params` are normalized on read/validation and migrate when saved.

### 2.2 Get API Route List

**Request**:

```http
GET /config/api/route/list?scope=draft HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

Use scope=draft (the default) to list drafts or scope=published to list published routes. The legacy unpublished query parameter is also accepted: 1 selects drafts and 0 selects published routes. The draft list includes backend-calculated publication status.

### 2.3 Get API Route Details

**Request**:

```http
GET /config/api/route/detail?name=<route-name>&scope=draft HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

The name parameter is the immutable route identity. Set scope=published to read the published version.

### 2.4 Create API Route Draft

**Request**:

```http
POST /config/api/route HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: application/json
cache-control: no-cache
```

Send an AdminRouteBinding object as JSON. The endpoint also accepts the object wrapped as {"object": <AdminRouteBinding>, "expectedRevision": <revision>}, or YAML in the content form field.

### 2.5 Modify API Route Draft

**Request**:

```http
PUT /config/api/route?name=<route-name> HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: application/json
cache-control: no-cache
```

Send the updated AdminRouteBinding object. The name query parameter must match metadata.name and cannot be changed. expectedRevision may be supplied in the wrapped JSON body, as a query parameter, or through the If-Match header to reject stale updates.

### 2.6 Validate or Preview an API Route

**Request**:

```http
POST /config/api/route/validate HTTP/1.1
POST /config/api/route/preview HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: application/json
cache-control: no-cache
```

Both endpoints accept an AdminRouteBinding object and do not write to etcd. Validation returns the normalized object with schema defaults. Preview returns the normalized object and the generated legacy Pixiu YAML.

### 2.7 Get API Route Status or Diff

**Request**:

```http
GET /config/api/route/status?name=<route-name> HTTP/1.1
GET /config/api/route/diff?name=<route-name> HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

Status reports the draft and published state for one route. Diff returns the field-level differences between its draft and published objects.

### 2.8 Query Published History

**Request**:

```http
GET /config/api/route/history?name=<route-name> HTTP/1.1
Host: 127.0.0.1:8080
```

Each successful publish and delete stores an immutable snapshot in the same
etcd transaction as the runtime update. History entries expose a monotonically
increasing revision, publish time, and the binding object; a deletion entry has
no object. History revisions are decimal strings so clients can preserve their
exact value when existing installations have large revision markers.

`GET /config/api/route/history/list` returns the latest revision summary for
every route, including tombstones. The Admin UI uses this endpoint to expose
history-only routes and restore a previously published object after deletion.
History is retained without automatic pruning so earlier revisions remain
available for rollback.

### 2.9 Publish One API Route

**Request**:

```http
PUT /config/api/route/publish?name=<route-name>&expectedRevision=<revision> HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

Publishing validates the route and atomically updates its published AdminRouteBinding and generated runtime configuration in one etcd transaction. expectedRevision is optional and can be used to reject a stale draft. There is no full API-route publish endpoint.

Before publishing, Admin checks for conflicts with legacy runtime Resource/Method records. A conflicting HTTP method and path must be removed from the old runtime configuration before the new route can be published.

### 2.10 Roll Back to a Published Revision

**Request**:

```http
PUT /config/api/route/rollback?name=<route-name>&revision=<history-revision>&expectedRevision=<current-draft-revision> HTTP/1.1
Host: 127.0.0.1:8080
```

Rollback stages the selected immutable snapshot and publishes it through the
normal atomic Resource/Method publisher. If a concurrent change prevents
publish, the snapshot remains a draft and the active runtime remains unchanged.
Provide exactly one concurrency precondition: `expectedRevision` must be the
current draft revision, or use `expectedAbsent=true` when the route is absent
from both draft and published scopes. History-only rollback uses the latter.
For an absent route, the request is:

```http
PUT /config/api/route/rollback?name=<route-name>&revision=<history-revision>&expectedAbsent=true HTTP/1.1
Host: 127.0.0.1:8080
```

Rolling back to a deletion snapshot removes the route.

### 2.11 Delete One API Route

**Request**:

```http
DELETE /config/api/route?name=<route-name>&expectedRevision=<revision> HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

Deletion immediately removes the route draft and its published runtime configuration in one etcd transaction. The client should ask for confirmation before sending this request.
expectedRevision is optional; when supplied, it prevents deleting a draft that changed after it was read.

### 2.12 Legacy Resource/Method API Compatibility

Older Admin clients can continue using the original endpoints:

- `/config/api/resource/list`, `/detail`, and `/resource` (POST/PUT/DELETE)
- `/config/api/resource/method/list`, `/detail`, and `/resource/method` (POST/PUT/DELETE)
- `/config/api/resource/publish` and `/config/api/resource/method/publish`

These endpoints keep the legacy etcd key layout and YAML shapes. New
AdminRouteBinding publication checks for conflicts with those runtime routes;
remove or migrate a conflicting old route before publishing its replacement.
The legacy Method update endpoint accepts `methodId` as an optional query
parameter; when omitted, the method ID in the YAML body is preserved. Published
legacy Resource creation writes the runtime and draft copies atomically. Legacy
deletes reject runtime IDs owned by a published AdminRouteBinding, and path
updates that race with another Resource/Method write return a retryable conflict.
Legacy handlers retain their HTTP 200 response envelope for compatibility; the
`code` and `data` fields carry the result. RouteBinding endpoints use the same
HTTP status convention but may return structured validation details.

## III. PluginGroup and Plugin Related

PluginGroups store reusable Pixiu HTTP filter chains (`http_filters`) that Listeners can pick from. See also [PluginGroup drafts and lifecycle](#plugingroup-drafts-and-lifecycle) for draft, validation, preview, diff, history, and rollback endpoints.

### 3.1 Get PluginGroup List

**Request**:

```http
GET /config/api/plugin_group/list HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

### 3.2 Get PluginGroup Details

**Request**:

```http
GET /config/api/plugin_group/detail?name=security-core HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

### 3.3 Create PluginGroup

**Request**:

```http
POST /config/api/plugin_group HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
```

**Form Data**:

```text
Content-Disposition: form-data; name="content"
name: "security-core"
description: "CORS and rate limiting filter chain"
http_filters:
  - name: "dgp.filter.http.cors"
    config:
      allow_origin:
        - "*"
  - name: "dgp.filter.http.ratelimit"
```

### 3.4 Modify PluginGroup

**Request**:

```http
PUT /config/api/plugin_group HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
```

**Form Data**:

```text
Content-Disposition: form-data; name="content"
name: "security-core"
description: "CORS, rate limiting, and OPA authorization"
http_filters:
  - name: "dgp.filter.http.cors"
    config:
      allow_origin:
        - "*"
  - name: "dgp.filter.http.ratelimit"
  - name: "dgp.filter.http.opa"
```

### 3.5 Delete PluginGroup

**Request**:

```http
DELETE /config/api/plugin_group?name=security-core HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

### 3.6 Publish PluginGroup

**Request**:

```http
PUT /config/api/plugin_group/publish HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

When called with `?id=<draftId>&expectedRevision=<revision>`, this endpoint atomically publishes a PluginGroup draft. When called without draft parameters, it preserves the legacy batch publication of staged PluginGroup configuration.

## IV. OPA Policy

OPA policy APIs proxy requests to the OPA server. If `server_url` or `policy_id` is not provided, defaults are used (`http://opa:8181` and `pixiu-authz`).

### 4.1 Get OPA Policy

**Request**:

```http
GET /config/api/opa/policy?policy_id=pixiu-authz HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

**Query Params**:

* `policy_id`: OPA policy id (optional)
* `server_url`: OPA server URL (optional)
* `bearer_token`: OPA bearer token (optional)

**Response**:

```json
{
  "code": "10001",
  "data": "package pixiu.authz\n\ndefault allow := false\n"
}
```

If the policy does not exist, `data` will be an empty string.

### 4.2 Create or Update OPA Policy

**Request**:

```http
PUT /config/api/opa/policy HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
cache-control: no-cache
```

**Form Data**:

```text
Content-Disposition: form-data; name="policy_id"
pixiu-authz

Content-Disposition: form-data; name="content"
package pixiu.authz

default allow := false
```

Optional form fields:

* `server_url`
* `bearer_token`

### 4.3 Delete OPA Policy

**Request**:

```http
DELETE /config/api/opa/policy?policy_id=pixiu-authz HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

**Query Params**:

* `policy_id`: OPA policy id (optional)
* `server_url`: OPA server URL (optional)
* `bearer_token`: OPA bearer token (optional)

## V. xDS Diagnostics

### 5.1 Get xDS Publication Status

This authenticated endpoint returns xDS listener availability, the last-good
snapshot version, resource counts, publication timestamps, the latest listener
or rejected-candidate error, and the explicit support status of each xDS
resource path.

```http
GET /config/api/xds/status HTTP/1.1
Host: 127.0.0.1:8080
token: <admin-jwt>
```

`ready` requires both a bound xDS listener and a published snapshot. `degraded`
indicates that listener startup or a newer snapshot candidate failed.

**Response**:

```json
{
  "code": "10001",
  "data": {
    "node_id": "test-id",
    "snapshot_version": "42",
    "listener_count": 1,
    "cluster_count": 2,
    "listen_port": 18000,
    "listening": true,
    "ready": true,
    "degraded": false,
    "resource_support": {
      "extension_config_listener": "supported",
      "extension_config_cluster": "supported",
      "standard_cds": "experimental",
      "standard_eds": "experimental",
      "standard_lds": "unsupported"
    }
  }
}
```

## Cluster drafts and preview

The legacy `/config/api/cluster` CRUD endpoints keep their existing request and
response formats. The draft endpoints use a separate, opaque draft ID, so a
draft may have an empty `metadata.name`. `sourceId` links a draft to an existing
runtime Cluster by its server-owned numeric key; it is not an editable field in
the AdminCluster object.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/config/api/cluster/schema` | Return an array containing only the AdminCluster schema |
| POST | `/config/api/cluster/draft` | Create a draft from an AdminCluster JSON/YAML object, including an incomplete one |
| POST | `/config/api/cluster/draft?sourceId=17` | Seed a draft from runtime Cluster 17; no request body |
| PUT | `/config/api/cluster/draft?id=<draftId>&expectedRevision=<revision>` | Replace a draft if its etcd revision still matches |
| GET | `/config/api/cluster/draft/detail?id=<draftId>` | Read one draft |
| GET | `/config/api/cluster/draft/list` | List drafts |
| POST | `/config/api/cluster/validate` | Strictly validate an AdminCluster object without saving |
| POST | `/config/api/cluster/preview` | Validate and return flat legacy Cluster YAML without a runtime ID |
| GET | `/config/api/cluster/status?id=<draftId>` | Read draft and linked runtime revisions and dirty state |
| GET | `/config/api/cluster/diff?id=<draftId>` | Compare draft fields with its linked runtime Cluster |
| PUT | `/config/api/cluster/publish?id=<draftId>&expectedRevision=<revision>` | Atomically publish the validated draft to the existing runtime Cluster key |
| GET | `/config/api/cluster/history?id=<draftId>` | List immutable published revisions for the draft's runtime Cluster, oldest first |
| PUT | `/config/api/cluster/rollback?id=<draftId>&revision=<historyRevision>&expectedRevision=<draftRevision>` | Restore and publish a historical object if the current draft revision matches |
| DELETE | `/config/api/cluster/draft?id=<draftId>&expectedRevision=<revision>` | Remove only the draft; leave the published runtime Cluster intact |

The update revision is required and may also be passed in `If-Match` or in a
JSON wrapper `{ "object": <AdminCluster>, "expectedRevision": 7 }`. Conflicts
return code `10003`; validation failures return code `10002` with field paths
in `data.issues`. A new draft has no published side until it is explicitly
linked or published. Save, validate, preview, status, diff, and history never
write runtime keys. Publish and rollback update the runtime key, draft source
identity, history entry, and concurrency marker in one etcd transaction. A
published Cluster cannot be renamed or deleted while a published Listener
references its old name. The legacy Cluster and Listener CRUD endpoints use
the same mutation guard, so they cannot race past this protection. A direct
legacy edit makes a previously seeded draft stale; delete that draft and seed a
new one from the current runtime Cluster before publishing. Direct legacy CRUD
writes do not append to lifecycle history. History is keyed by the stable
runtime Cluster ID: deleting a draft keeps its history, and a new draft seeded
from the same runtime Cluster can query and roll back those revisions. Preview
and validate check runtime name availability; an optional `id=<draftId>` lets
an existing Cluster keep its own name. Publish checks uniqueness again in its
transaction. Runtime application still follows xDS propagation.

## PluginGroup drafts and lifecycle

PluginGroups store reusable Pixiu HTTP filter chains (`http_filters`, using the
same `name` and xDS `structpb`-compatible `config` format as Listener
`httpFilters`) so Listeners can pick individual filters or import an entire
group into their filter chain.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/config/api/plugin_group/schema` | Return an array containing only the AdminPluginGroup schema (including built-in HTTP filter suggestions) |
| GET | `/config/api/plugin_group/list` | List all published PluginGroups sorted by name |
| GET | `/config/api/plugin_group/detail?name=<name>` | Read persisted YAML for one published PluginGroup |
| POST | `/config/api/plugin_group` | Validate and create a published PluginGroup directly |
| PUT | `/config/api/plugin_group` | Validate and replace a published PluginGroup directly |
| DELETE | `/config/api/plugin_group?name=<name>` | Delete a published PluginGroup by name |
| POST | `/config/api/plugin_group/draft` | Create a draft from an AdminPluginGroup JSON/YAML object, including an incomplete one |
| POST | `/config/api/plugin_group/draft?sourceName=security-core` | Seed a draft from published PluginGroup `security-core`; no request body |
| PUT | `/config/api/plugin_group/draft?id=<draftId>&expectedRevision=<revision>` | Replace a draft if its etcd revision still matches |
| GET | `/config/api/plugin_group/draft/detail?id=<draftId>` | Read one draft |
| GET | `/config/api/plugin_group/draft/list` | List drafts |
| POST | `/config/api/plugin_group/validate` | Strictly validate schema, xDS filter config compatibility, and name uniqueness without saving |
| POST | `/config/api/plugin_group/preview` | Validate and return persisted PluginGroup YAML (`http_filters`) |
| GET | `/config/api/plugin_group/status?id=<draftId>` | Read draft and linked published revisions and dirty state |
| GET | `/config/api/plugin_group/diff?id=<draftId>` | Compare draft fields with its linked published PluginGroup |
| PUT | `/config/api/plugin_group/publish?id=<draftId>&expectedRevision=<revision>` | Atomically publish the validated draft to `<root>/pluginGroup/<name>` (omitting `id`/`expectedRevision` preserves legacy batch release) |
| GET | `/config/api/plugin_group/history?id=<draftId>` | List immutable published revisions for the draft's PluginGroup, oldest first |
| PUT | `/config/api/plugin_group/rollback?id=<draftId>&revision=<historyRevision>&expectedRevision=<draftRevision>` | Restore and publish a historical object if the current draft revision matches |
| DELETE | `/config/api/plugin_group/draft?id=<draftId>&expectedRevision=<revision>` | Remove only the draft; leave the published PluginGroup intact |

Updates require a positive `expectedRevision`, which may also be passed in
`If-Match` or in a JSON wrapper `{ "object": <AdminPluginGroup>, "expectedRevision": 7 }`.
Conflicts return code `10003`; validation failures return code `10002` with
field paths in `data.issues`. Published PluginGroups are stored under
`<root>/pluginGroup/<name>` and immutable history under
`<root>/history/plugin-groups/<name>/<rev>`, serialized with
`<root>/unpublished/plugin-group-generation`.

**Legacy migration note**: Pre-existing published entries written in the old
Go-plugin YAML format (`groupName` / `plugins` / `externalLookupName` without
`http_filters`) are explicitly marked with `"legacyFormat": true` in
`GET /config/api/plugin_group/list` while preserving their raw YAML in
`GET /config/api/plugin_group/detail`. Migrate a legacy entry by overwriting it
with a valid `http_filters` chain via `PUT /config/api/plugin_group` or by
seeding a draft with `POST /config/api/plugin_group/draft?sourceName=<name>`,
populating `spec.httpFilters`, and publishing it (or remove obsolete entries
with `DELETE /config/api/plugin_group?name=<name>`). Legacy staged batch
releases (`PUT /config/api/plugin_group/publish` without draft parameters)
likewise validate against the `http_filters` schema and advance
`<root>/unpublished/plugin-group-generation`.
