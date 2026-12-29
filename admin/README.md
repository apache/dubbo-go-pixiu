# Pixiu Admin

**English** | [中文](README_CN.md)

**Pixiu Admin (v2)** is the visual control plane for Apache Dubbo-Go-Pixiu. The web UI is built with React, TypeScript, and Vite, while the Go backend provides schema-driven validation, draft management, diffing, atomic publishing, versioned rollback over `AdminRouteBinding`, and xDS snapshot delivery.

- Backend API Reference: [API.md](API.md) (Swagger UI: `http://127.0.0.1:8081/swagger/index.html`)
- Frontend Development Guide: [web/README.md](web/README.md)
- Developer Guides: [docs/developer/README.md](../docs/developer/README.md) (including [xds-operations.md](../docs/developer/xds-operations.md))
- Reproducible HTTP -> Dubbo Sample: pending in [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190) (`admin/http-to-dubbo`)

---

## 1. Quick Deployment

### 1.1 Start with Docker Compose

From the repository root:

```bash
docker compose up -d
docker compose ps
```

A complete end-to-end HTTP -> Dubbo walkthrough (including a live Dubbo Provider, `dubboproxy`-enabled Pixiu gateway config, and one-click scripts) is tracked in [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190) (pending merge to `admin/http-to-dubbo`).

| Service | Port | Purpose |
| --- | ---: | --- |
| Admin Web | 8088 | React web console (`http://127.0.0.1:8088/login`) |
| Admin API | 8081 | REST API and Swagger UI |
| Admin xDS | 18000 | gRPC Delta ECDS management server |
| Pixiu Gateway | 8888 | Data-plane HTTP listener |
| etcd | 2379 / 2380 | Configuration store (and demo registry) |
| MySQL | 3306 | Admin account database |
| OPA | 8181 | Policy engine |

> **Note**: Compose is configured for local development and evaluation. When Pixiu starts against an empty etcd store, `/pixiu/config/api/base` must exist (either created via `POST /config/api/base/` or `etcdctl put /pixiu/config/api/base 'name: pixiu'`).

### 1.2 Admin JWT Signing Key

If `DUBBOGO_PIXIU_JWT_SIGN_KEY` is unset or empty, Pixiu Admin generates an in-memory random signing key per process. Single-instance setups start immediately, though restarts invalidate issued JWTs. For persistent sessions or multiple replicas, supply the same random key of at least 32 bytes (e.g. `openssl rand -hex 32` in a private `.env` file; never commit it). Short keys or legacy shared defaults are rejected at startup.

### 1.3 Run from Source

1. Ensure MySQL (initialized with [pixiu_demo.sql](resources/sql/pixiu_demo.sql)) and etcd are running (see [configs/admin_config.yaml](../configs/admin_config.yaml)).
2. Start the Admin backend (pass both `-c` and `-a`):

```bash
go run ./cmd/admin/admin.go -c ./configs/admin_config.yaml -a ./configs/admin_config.yaml
```

3. Start the Web UI (serves on `8088` and proxies API calls to `http://127.0.0.1:8081`, configurable via `VITE_BACKEND_URL`):

```bash
cd admin/web
npm ci
npm run dev -- --host 0.0.0.0
```

4. For a one-click **Dubbo Provider + etcd + Admin + Pixiu** walkthrough, see [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190) (pending merge to `admin/http-to-dubbo`).

---

## 2. Sign In & Overview

Open [http://127.0.0.1:8088/login](http://127.0.0.1:8088/login) and sign in with the default administrator account **`admin` / `pixiuadmin`** (seeded automatically if no `admin` user exists). Update the default password from **Account** in the lower-left sidebar after signing in.

![Admin v2 Login](../docs/images/admin/v2-login.png)

The **Overview** page summarizes API routes, clusters, listeners, and recent configuration changes:

![Admin v2 Overview](../docs/images/admin/v2-overview.png)

---

## 3. API Route Lifecycle (HTTP -> Dubbo)

Pixiu Admin manages routes through **`AdminRouteBinding`**, supporting structured form & YAML bidirectional sync, server-side validation, draft saving, field-level diffing, atomic single-route publishing, and historical rollback.

### 3.1 Create & Validate a Route

1. Go to **API routes** -> **+ New API route**.
2. Fill in the **Form** tab (matching [admin_route_binding.yaml](../pkg/config/schema/testdata/admin_route_binding.yaml)):
   - **Route name** (`metadata.name`): `user-get`
   - **Protocol / Path / Method**: `HTTP`, `/api/v1/users/:id`, `GET`
   - **Backend target**: `Application=UserProvider`, `Interface=com.example.UserService`, `Method=GetUser`, `Group=stable`, `Version=1.0.0`, `Timeout=750ms`
   - **Parameter mapping**: click **+ Add parameter** and enter `from=uri.id`, `position=0`, `Dubbo type=java.lang.String`
3. Click **Validate** to verify schema & semantic checks pass, then click **Save draft** (`Draft rev` updates in the header).

![API Route Structured Form](../docs/images/admin/v2-route-form.png)

### 3.2 Bidirectional YAML Editing

Switch to the **YAML** tab to edit the `AdminRouteBinding` document directly; valid updates sync back to the structured form:

![AdminRouteBinding YAML Editor](../docs/images/admin/v2-route-yaml.png)

### 3.3 Field-Level Diff & Runtime Preview

- Open the **Diff** tab to inspect normalized field-level changes between the current draft and the published snapshot:

![Pre-Publish Field Diff](../docs/images/admin/v2-route-diff.png)

- Open the **Preview** tab to inspect the compiled legacy `api_config.yaml` output before publishing:

![Runtime Config Preview](../docs/images/admin/v2-route-preview.png)

### 3.4 Atomic Publish, History & Rollback

Click **Publish** to atomically commit the published `AdminRouteBinding`, the compiled runtime `resources/*` keys, and an immutable history snapshot in a single etcd transaction. Switch to **History** to inspect revisions or roll back to any previous state (including deleted routes):

![Publish History and Rollback](../docs/images/admin/v2-route-history.png)

Returning to **API routes** lists `user-get` as **Published / Enabled**:

![API Routes List](../docs/images/admin/v2-routes-list.png)

### 3.5 Verify Gateway Forwarding

With a Dubbo Provider exposing `com.example.UserService#GetUser` and a `dubboproxy`-enabled Pixiu Gateway running (sample setup tracked in [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190)), send a request through Pixiu:

```bash
curl -i http://127.0.0.1:8888/api/v1/users/42
```

Expected response from the live Dubbo provider:

```json
{"application":"UserProvider","group":"stable","id":"42","name":"pixiu-demo-user-42","version":"1.0.0"}
```

---

## 4. Other Console Modules

| Module | Current Capability & Boundary |
| --- | --- |
| **Clusters** | Listed and edited via the YAML drawer, stored under etcd `clusters/*`, and pushed via Admin xDS (`AdminCluster` schema exists in `pkg/config/schema/cluster.go`; structured UI/storage integration follows in a separate PR) |
| **Listeners** | Listed and edited via the YAML drawer, stored under etcd `listeners/*`, and delivered via Admin xDS |
| **OPA Policies** | Proxies Rego policy read/put/delete requests via `/config/api/opa/policy` |
| **xDS Diagnostics** | Query `GET /config/api/xds/status` for listener status, snapshot version, and readiness/degradation state (see [xds-operations.md](../docs/developer/xds-operations.md)) |
| **Plugin Groups / Rate Limiting** | UI pages are scaffolded; backend CRUD routes for generic plugin groups and rate limiting are not registered in the current router (`/config/api/plugin_group/publish` remains available) |
| **Legacy Resource / Method APIs** | `/config/api/resource*` and `/config/api/resource/method*` endpoints remain supported for legacy clients; see [API.md](API.md) |

---

## License

This project is licensed under the [Apache License 2.0](../LICENSE).
