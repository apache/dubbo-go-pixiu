# Pixiu Admin 配置模型设计与现状分析

**中文** | [English](admin-config-model.md)

本文档说明 Pixiu Admin（v2）当前的配置对象模型、前后端职责边界、etcd 存储布局（草稿区 / 发布区 / 历史版本 / 运行态产物）以及配置从控制台下发至 Pixiu Gateway 生效的完整链路。

---

## 1. 现状分析

### 1.1 问题背景

在配置模型重构之前，Pixiu Admin 偏向“直接编辑底层 YAML”：
- 前端（原 Vue 2）直接编辑 `pkg/config.Resource`、`Method`、`Cluster`、`Listener` 等运行时结构体 YAML；
- 协议枚举、默认值和字段校验分散在前端模板与多个后端 handler 中；
- 缺少统一的高层对象抽象、发布前校验、字段级 Diff 预览、单路由原子发布、历史快照和回滚能力；
- 传统 `Resource` 与 `Method` 存在父子嵌套 key，独立修改或局部发布容易引发半发布或路由冲突。

### 1.2 当前各模块实现现状与边界

| 对象 / 模块 | Schema 定义（`pkg/config/schema`） | Admin 存储与 REST API（`admin/`） | Web 前端（`admin/web`） | Pixiu 生效链路 |
| :--- | :--- | :--- | :--- | :--- |
| **API 路由（`AdminRouteBinding`）** | **已实现**（`builtin.go` / `compiler.go`） | **已实现**（`/config/api/route/*`，`RouteBindingStore`） | **已实现**（结构化表单、YAML 同步、校验、Diff、预览、历史回滚） | 编译为 `Resource` + `Method` 写入 etcd `resources/*`，由 `dgp.filter.http.apiconfig` 监听生效 |
| **集群（`AdminCluster`）** | **已实现 Schema 与编译器**（`cluster.go`） | 仍沿用 `/config/api/cluster*` 直写运行态 YAML，未接入草稿/历史存储 | 仍使用 YAML 抽屉编辑（`ConfigPages.tsx`） | 写入 etcd `clusters/*`，经 Admin xDS 推给 Pixiu `ClusterManager` |
| **监听器（`Listener`）** | 暂未注册为 Schema 对象 | `/config/api/listener*` 直写运行态 YAML | 使用 YAML 抽屉编辑（`ConfigPages.tsx`） | 写入 etcd `listeners/*`，经 Admin xDS 推给 Pixiu `ListenerManager` |
| **传统 `Resource` / `Method`** | 作为 `AdminRouteBinding` 的编译输出目标 | 保留 `/config/api/resource*`（`legacy_resource.go`）兼容旧客户端，共享路由冲突与原子事务保护 | 不再暴露旧版独立编辑入口 | 直接读写 etcd `resources/*` 与 `unpublished/resources/*` |
| **插件组 / 限流** | 暂未接入 `schema` | `/config/api/plugin_group/publish` 已保留；通用 CRUD 与限流路由未注册 | 前端页面已预留入口与提示边界 | — |
| **OPA 策略** | 独立 Rego 文本代理 | `/config/api/opa/policy` 代理到 OPA Server | 独立策略编辑页面 | OPA 服务实时生效 |

---

## 2. 统一配置对象模型（`pkg/config/schema`）

为了在不破坏 Pixiu 现有运行时执行模型（`pkg/config`）的前提下提供结构化表单与统一校验，`pkg/config/schema` 定义了轻量级的控制面对象信封 `AdminObject`：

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

### 2.1 Schema 注册表与默认值

- `Registry`（`pkg/config/schema/registry.go`）集中管理 `ObjectSchema`（字段类型、默认值、`enum`、正则 `pattern`、数值范围 `minimum/maximum`、`UIHints`）以及自定义语义校验器 `ObjectValidator`。
- 进程启动时通过 `DefaultRegistry()` / `NewBuiltinRegistry()` 注册内置对象（`AdminRouteBinding` 与 `AdminCluster`）。
- 前端路由编辑器通过 `GET /config/api/route/schema` 动态拉取 `AdminRouteBinding` 的 `ObjectSchema`，自动渲染入口协议、HTTP Method 选项和 Dubbo 参数类型选项（`supportedDubboParamTypes`），避免前后端各自硬编码选项表。
- `Registry.Normalize(object)` 在统一入口执行两件事：
  1. 递归补全 `FieldSchema.Default` 默认值（并执行兼容迁移）；
  2. 执行结构校验与语义校验器，返回带字段路径的可定位错误列表 `ValidationErrors`（每项包含 `path`、`code`、`message`）。

---

## 3. `AdminRouteBinding` 模型与编译规则

### 3.1 分层设计

`AdminRouteBinding`（`pkg/config/schema/builtin.go`）将一条 HTTP -> Dubbo 路由拆分为五个关注点：

- `spec.entry`：HTTP 入口（`protocol` 当前固定 `http`、`path` 必须以 `/` 开头、`method` 枚举）。
- `spec.backendRef`：后端引用（`type` 当前固定为 `registry`，实际服务发现配置位于 Listener 的 `dgp.filter.http.dubboproxy`；迁移旧配置时保留可选 `clusterName`）。
- `spec.serviceSelection`：Dubbo 服务标识（`application`、`interface`、`group`、`version`）。
- `spec.invocation`：调用定义（`method`、正时长 `timeout` 如 `1s` / `750ms`、有序参数映射 `parameters`：`from` / `to` / `type`）。
- `spec.enabled`：路由是否接收流量（默认 `true`）。

### 3.2 语义校验与旧版迁移

`validateAdminRouteBinding` 与 `validate.go` 确保：
- 缺失 `metadata.name` 或必填字段、非法 `path`（不以 `/` 开头）、非法 HTTP Method、非正数 `timeout`、不支持的参数来源前缀或 Dubbo 参数类型都会返回精准的 `path`（如 `spec.entry.path`、`spec.invocation.parameters[0].from`）。
- 路径中的每个 `:param` 参数段必须且只能映射一次到 `uri.<param>`；映射位置 `to` 必须是从 `0` 开始连续的整数索引，防止编译后 `parameterTypes` 出现空洞。
- 对早期格式（PR #1046 的 `target` / `params` 结构）在 `Normalize` 阶段自动迁移为新结构，同时拒绝新旧混写或未知字段。

### 3.3 编译为 Pixiu 运行时结构

`CompileAdminRouteBinding`（`pkg/config/schema/compiler.go`）将校验后的 `AdminObject` 转换为 Pixiu 现有运行时所需的：
- `config.Resource`（`type: "restful"`、`path`、`timeout`）
- `config.Method`（`httpVerb`、`enable`、`timeout`、`inboundRequest.requestType: "http"`、`integrationRequest.requestType: "dubbo"`、`applicationName`、`interface`、`method`、`group`、`version`、`mappingParams`、`parameterTypes`）

---

## 4. `AdminCluster` 模型边界

`pkg/config/schema/cluster.go` 定义了 `AdminCluster` Schema（支持 `Static`、`StrictDNS`、`LogicalDns`、`EDS`、`OriginalDst` 五种发现类型，校验 `metadata.name` 非空、`spec.endpoint.address` 非空、`spec.endpoint.port` 位于 `1-65535`）。

`CompileAdminCluster` 负责校验并生成 `pkg/config.Cluster`，同时**刻意将运行时数字 `ID` 剥离到存储/发布层管理**，以便未填完整名称的草稿可以拥有独立于 `metadata.name` 的稳定标识。目前 `AdminCluster` 已完成 Schema 与编译器实现，后端存储与前端表单接入将按独立 PR 推进。

---

## 5. etcd 存储布局与发布生命周期（`admin/logic/route_binding.go`）

在配置根路径 `<root>`（由 `admin_config.yaml` 中 `etcd.path` 指定，默认 `/pixiu/config/api`）下，`RouteBindingStore` 与传统逻辑共用如下 etcd key 空间：

| etcd Key 路径 | 所属区 | 用途说明 |
| :--- | :--- | :--- |
| `<root>/unpublished/route-bindings/<name>` | **未发布（草稿）区** | 存储 `AdminRouteBinding` 草稿及分配的稳定 `resourceId` / `methodId` |
| `<root>/route-bindings/<name>` | **已发布区** | 存储已发布的 `AdminRouteBinding` 快照 |
| `<root>/route-bindings-revision` | **发布序号** | 单调递增的全局发布版本计数器，用于历史版本号与并发事务防护 |
| `<root>/route-bindings-history/<name>/<rev>` | **历史快照区** | 每次成功发布或删除（`binding: nil` 墓碑）生成的不可变历史记录，支持跨删除回滚 |
| `<root>/resources/<resourceId>` 与 `.../method/<methodId>` | **Pixiu 运行时消费区** | 由单路由发布事务同步编译生成的传统 `Resource` / `Method` YAML，直接被网关监听 |
| `<root>/unpublished/resources/<resourceId>` | **旧版草稿区** | 保留供 `/config/api/resource*` 旧客户端使用 |
| `<root>/clusters/<id>`、`<root>/listeners/<name>`、`<root>/base` | **运行态控制面区** | 集群、监听器与网关基础信息（`base`） |

### 5.1 关键生命周期保障

1. **草稿保存与并发乐观锁**：`SaveDraft` / `UpdateDraft` 支持通过 `expectedRevision`（或 `If-Match` 请求头）校验 etcd `ModRevision`，拒绝覆盖过期草稿；编辑时禁止修改 `metadata.name`。
2. **Diff 与预览**：`GET /config/api/route/diff` 对规范化后的草稿与已发布对象做字段级对比；`POST /config/api/route/preview` 编译输出完整 `api_config.yaml` 预览而不写入 etcd。
3. **单路由原子发布**：`PUT /config/api/route/publish` 先通过 `checkRuntimeRouteConflict` 检测与现有运行态路由（含旧版接口写入的路由）的规范化路径/Method 冲突，再在**单次 etcd `Txn` 事务**中原子写入：
   - `<root>/route-bindings/<name>`
   - `<root>/resources/<resourceId>` 与 `<root>/resources/<resourceId>/method/<methodId>`
   - `<root>/route-bindings-history/<name>/<rev>`
   - `<root>/route-bindings-revision`
4. **回滚（Rollback）**：`PUT /config/api/route/rollback` 从历史快照读取指定版本（包括删除前的快照），先恢复为草稿，再复用同一原子发布事务同步到已发布区与运行态 `resources/*`。

---

## 6. 配置下发到 Pixiu 生效的双链路架构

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

1. **API 路由数据面链路（HTTP -> Dubbo）**：
   - Admin 发布 `AdminRouteBinding` 时，将编译后的 `Resource` 与 `Method` 写入 etcd `<root>/resources/*`。
   - Pixiu 的 `dgp.filter.http.apiconfig` 过滤器通过 `api_meta_config` 持续 Watch `<root>` 下的键变更（注意：首次启动时 etcd `<root>` 前缀下需至少存在一个键；在全新的 etcd 环境中，需先通过 `POST/PUT /config/api/base/` 接口——例如在 Admin 控制台首次保存基础信息——显式初始化 `<root>/base` 后再启动网关），实时更新内存路由表 `LocalMemoryAPIDiscoveryService`。
   - 流量命中路由后，交由 `dgp.filter.http.dubboproxy` 根据路由上的 `applicationName`、`interface`、`method`、`group`、`version` 与 `mappingParams` 提取 HTTP 参数，并通过 Listener 上配置的注册中心（如 `etcdv3`）发现 Dubbo Provider 实例完成泛化调用。
2. **控制面 xDS 链路（Listener / Cluster）**：
   - `admin/core/xds.go` 监听 `<root>` 变更并触发 `SnapshotPublisher`，在内存构造并校验完整快照后，通过 gRPC Delta ECDS（默认端口 `18000`）推送到相同 `node_id` 的 Pixiu 网关；若候选配置校验失败，xDS 保留上一个可用快照并在 `/config/api/xds/status` 中标记 `degraded: true`。
