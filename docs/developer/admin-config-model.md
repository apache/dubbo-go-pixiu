# Pixiu Admin Configuration Model & Architecture

[中文](admin-config-model_CN.md) | **English**

This document describes the configuration object model, component boundaries, etcd storage layout (draft, published, history, and runtime namespaces), and end-to-end propagation paths from Pixiu Admin v2 to Pixiu Gateway.

---

## 1. Current State Analysis

### 1.1 Background

Before the configuration model refactor, Pixiu Admin was coupled to raw runtime YAML editing (`pkg/config.Resource`, `Method`, `Cluster`, and `Listener`):
- Protocol choices, defaults, and validation rules were duplicated across frontend templates and backend handlers.
- Draft/publish isolation, pre-publish validation, field-level diffing, atomic single-route publishing, and versioned rollback were incomplete.
- Legacy `Resource` and `Method` entries shared parent/child etcd keys, making independent updates error-prone.

### 1.2 Implementation Status & Boundaries

| Object / Area | Schema (`pkg/config/schema`) | Admin Store & REST API (`admin/`) | Web UI (`admin/web`) | Pixiu Runtime Path |
| :--- | :--- | :--- | :--- | :--- |
| **API Routes (`AdminRouteBinding`)** | **Implemented** (`builtin.go`, `compiler.go`) | **Implemented** (`/config/api/route/*`, `RouteBindingStore`) | **Implemented** (structured form, YAML sync, validate, diff, preview, history & rollback) | Compiled to `Resource` + `Method` under etcd `resources/*`; watched by `dgp.filter.http.apiconfig` |
| **Clusters (`AdminCluster`)** | **Schema & compiler implemented** (`cluster.go`) | Currently uses `/config/api/cluster*` writing runtime YAML directly | YAML drawer editor (`ConfigPages.tsx`) | Stored under `clusters/*`; delivered via Admin xDS to `ClusterManager` |
| **Listeners (`Listener`)** | Not yet registered as an Admin schema | `/config/api/listener*` writes runtime YAML directly | YAML drawer editor (`ConfigPages.tsx`) | Stored under `listeners/*`; delivered via Admin xDS to `ListenerManager` |
| **Legacy `Resource` / `Method`** | Compilation target for `AdminRouteBinding` | Retained under `/config/api/resource*` (`legacy_resource.go`) with route conflict guards | Not exposed in the new UI | Directly reads/writes `resources/*` and `unpublished/resources/*` |
| **Plugin Groups / Rate Limit** | Not yet modeled | `/config/api/plugin_group/publish` retained; generic CRUD/rate-limit routes unregistered | UI surfaces boundary notice | — |
| **OPA Policies** | Rego policy proxy | `/config/api/opa/policy` proxies to OPA Server | Policy editor page | Applied directly on OPA |

---

## 2. Unified Configuration Object Model (`pkg/config/schema`)

To introduce structured forms and centralized validation without altering Pixiu's runtime execution structs (`pkg/config`), `pkg/config/schema` defines a minimal object envelope `AdminObject`:

```go
type AdminObject struct {
    Kind     string         `json:"kind" yaml:"kind"`
    Metadata ObjectMetadata `json:"metadata" yaml:"metadata"`
    Spec     map[string]any `json:"spec" yaml:"spec"`
}

type ObjectMetadata struct {
    Name string `json:"name" yaml:"name"`
}
```

### 2.1 Registry & Defaults

- `Registry` (`pkg/config/schema/registry.go`) stores `ObjectSchema` definitions (field types, defaults, enums, regex `pattern`, numeric bounds, `UIHints`) and semantic `ObjectValidator` functions.
- `DefaultRegistry()` / `NewBuiltinRegistry()` registers the built-in schemas (`AdminRouteBinding` and `AdminCluster`).
- The web UI fetches `GET /config/api/route/schema` so protocol enums, HTTP methods, and `supportedDubboParamTypes` stay driven by one backend source of truth.
- `Registry.Normalize(object)` applies `FieldSchema.Default` values, migrates supported legacy fields, and runs both structural and semantic validators, returning path-annotated `ValidationErrors` (`path`, `code`, `message`).

---

## 3. `AdminRouteBinding` & Compilation

### 3.1 Concerns

`AdminRouteBinding` (`pkg/config/schema/builtin.go`) separates an HTTP -> Dubbo route into five sections:
- `spec.entry`: HTTP entry (`protocol` currently `http`, `path` starting with `/`, and HTTP `method`).
- `spec.backendRef`: backend reference (`type` fixed to `registry`, relying on registries configured in the listener's `dgp.filter.http.dubboproxy`; optional migrated `clusterName`).
- `spec.serviceSelection`: Dubbo target (`application`, `interface`, `group`, `version`).
- `spec.invocation`: Dubbo `method`, positive duration `timeout` (e.g. `1s`, `750ms`), and ordered `parameters` (`from`, `to`, `type`).
- `spec.enabled`: whether requests are accepted (`true` by default).

### 3.2 Semantic Validation & Compilation

- `validateAdminRouteBinding` enforces that every `:param` segment in `spec.entry.path` is mapped exactly once via `uri.<param>`, and that `to` indices form a contiguous `0..N-1` sequence.
- Legacy PR #1046 `target` / `params` shapes are migrated automatically during `Normalize`, while mixed old/new fields and unknown fields are rejected.
- `CompileAdminRouteBinding` (`pkg/config/schema/compiler.go`) translates the normalized object into `pkg/config.Resource` and `pkg/config.Method` for Pixiu runtime consumption.

---

## 4. `AdminCluster` Schema Boundary

`pkg/config/schema/cluster.go` defines `AdminCluster` supporting `Static`, `StrictDNS`, `LogicalDns`, `EDS`, and `OriginalDst`, validating non-empty `metadata.name`, non-empty `spec.endpoint.address`, and `spec.endpoint.port` within `1-65535`. `CompileAdminCluster` produces `pkg/config.Cluster` while intentionally keeping runtime integer `ID` ownership in the storage/publishing layer. Integration into Admin storage and UI forms is tracked as a follow-up step.

---

## 5. etcd Storage Layout & Lifecycle (`admin/logic/route_binding.go`)

Under the configured etcd root `<root>` (default `/pixiu/config/api`), `RouteBindingStore` and legacy handlers organize keys as follows:

| etcd Key Pattern | Scope | Purpose |
| :--- | :--- | :--- |
| `<root>/unpublished/route-bindings/<name>` | **Draft** | Stores draft `AdminRouteBinding` and its stable runtime `resourceId` / `methodId` |
| `<root>/route-bindings/<name>` | **Published** | Stores the currently published `AdminRouteBinding` snapshot |
| `<root>/route-bindings-revision` | **Generation** | Monotonic revision counter for history entries and optimistic concurrency |
| `<root>/route-bindings-history/<name>/<rev>` | **History** | Immutable snapshots on publish and delete (`binding: nil` tombstone) for rollback |
| `<root>/resources/<resourceId>` & `.../method/<methodId>` | **Pixiu Runtime** | Compiled `Resource` / `Method` YAML watched by Pixiu Gateway |
| `<root>/unpublished/resources/<resourceId>` | **Legacy Draft** | Retained for `/config/api/resource*` compatibility |
| `<root>/clusters/<id>`, `<root>/listeners/<name>`, `<root>/base` | **Control Plane** | Clusters, listeners, and gateway base metadata (`base`) |

### 5.1 Lifecycle Guarantees

1. **Optimistic Concurrency**: `SaveDraft` and `UpdateDraft` honor `expectedRevision` / `If-Match` against etcd `ModRevision`; `metadata.name` is immutable after creation.
2. **Diff & Preview**: `GET /config/api/route/diff` computes field-level differences between normalized draft and published objects; `POST /config/api/route/preview` returns compiled `api_config.yaml` without writing to etcd.
3. **Atomic Single-Route Publish**: `PUT /config/api/route/publish` checks runtime route conflicts (`checkRuntimeRouteConflict`) and updates `<root>/route-bindings/<name>`, `<root>/resources/<resourceId>`, `<root>/resources/<resourceId>/method/<methodId>`, history, and generation marker in a single etcd `Txn`.
4. **History & Rollback**: `PUT /config/api/route/rollback` restores any historical snapshot (including pre-deletion snapshots) to draft and drives it through the same atomic publish transaction.

---

## 6. End-to-End Propagation to Pixiu Gateway

```mermaid
flowchart LR
    UI["Admin Web (React)"] -->|REST + JWT| API["Admin Backend (:8081)"]
    API -->|Draft / Publish Txn| ETCD["etcd (/pixiu/config/api)"]

    ETCD -->|"Watch resources/*"| APICONFIG["Pixiu: dgp.filter.http.apiconfig"]
    APICONFIG -->|"Update Route Table"| DUBBO["Pixiu: dgp.filter.http.dubboproxy"]
    DUBBO -->|"Service Discovery (etcdv3/nacos/zk)"| PROVIDER["Dubbo Provider"]

    ETCD -->|"Watch listeners/* & clusters/*"| XDS_PUB["Admin: xDS SnapshotPublisher"]
    XDS_PUB -->|"Delta ECDS (:18000)"| PIXIU_XDS["Pixiu: ListenerManager / ClusterManager"]
```

1. **API Route Data Plane (HTTP -> Dubbo)**:
   - Publishing an `AdminRouteBinding` atomically writes compiled `Resource` and `Method` keys to `<root>/resources/*`.
   - Pixiu's `dgp.filter.http.apiconfig` watches `<root>` (etcd `<root>` must contain at least one key on startup; on a fresh etcd prefix, initialize `<root>/base` explicitly via `POST/PUT /config/api/base/`—for example, by saving base info in the Admin UI—before starting the gateway) and updates `LocalMemoryAPIDiscoveryService` in place.
   - Matched requests flow into `dgp.filter.http.dubboproxy`, which maps HTTP parameters via `mappingParams` and invokes the Dubbo provider discovered through the listener's configured registry.
2. **xDS Control Plane (Listeners / Clusters)**:
   - `admin/core/xds.go` watches `<root>`, rebuilds and validates snapshots via `SnapshotPublisher`, and serves Delta ECDS on port `18000`. Failed candidate snapshots preserve the last-good version and report `degraded: true` on `GET /config/api/xds/status`.
