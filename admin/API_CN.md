# 后端API接口文档

[English](API.md) | **中文**

本接口文档详细描述 Pixiu 管理平台的后端 API 操作，包括 API 路由绑定（AdminRouteBinding）、插件组（PluginGroup）和 OPA 策略等接口。Pixiu 平台提供相关 API 来管理 API 网关路由映射、插件配置和请求处理。文档中的示例涵盖常见的请求与响应格式，并介绍如何使用 Postman 测试接口。

无论是创建新的 API 路由、修改现有配置，还是管理插件组，本文档都提供清晰的步骤和必要的 API 细节，方便开发者快速上手并进行集成。

更多的 API 具体介绍请参考 [Swagger 文档](./doc/swagger.json)

## 返回值说明

* **code**：

    * `10001`: 成功
    * `10002`: 未找到对应数据
    * `10003`: 并发操作，请刷新页面重试

* **data**：一般为 YAML 格式的数据

## 账号接口

所有账号接口都使用请求头 `token` 传递登录后获取的 JWT。`POST /register` 仅允许管理员调用，创建的新账号也具有管理员角色；`/config/api/*` 下的配置与 OPA 策略接口也仅允许管理员调用。用户名需要为 1 到 255 个字符，密码需要为 8 到 128 个字符。

```http
POST /register HTTP/1.1
Host: 127.0.0.1:8081
Content-Type: application/x-www-form-urlencoded
token: <登录后获取的 JWT>

username=operator&password=change-me-123
```

新部署在没有 `admin` 账号时会初始化默认账号 `admin` / `pixiuadmin`。首次登录后请在 Admin v2 的个人中心修改默认密码。

服务启动时会为已有的 `pixiu_user` 表补充用户名唯一索引。若表中已经存在重名账号，服务会停止启动且不会修改数据；请先手动处理重名账号后再重启。此次账号升级后首次启动时，仅保留 `admin` 为管理员：其他既有管理员账号会降为普通用户，账号和密码均保留。该迁移只执行一次，之后注册的新账号仍具有管理员角色。

## 一、基础信息

### 1.1 获取基础信息

**请求**：

```http
GET /config/api/base HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

**返回值**：

```json
{
  "code": "10001",
  "data": "name: pixiu\ndescription: pixiu111 sample\npluginFilePath: \"\"\n"
}
```

### 1.2 创建或修改基础信息

**请求**：

```http
POST /config/api/base HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
cache-control: no-cache
```

**表单数据**：

```text
Content-Disposition: form-data; name="content"
name: pixiu
description: pixiu111 sample
```

## 二、API 路由

API Router 配置使用 AdminRouteBinding 对象管理，并编译为 Pixiu 现有的 Resource/Method 运行时格式。旧 Resource/Method Admin CRUD 和发布接口仍保留，用于兼容旧客户端；旧运行时记录不会自动导入 AdminRouteBinding 草稿，需要迁移到新模型管理的路由应通过新接口重新创建。

新模型将 HTTP 入口、后端引用、Dubbo 服务选择和调用策略分开描述。例如：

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

`timeout` 必须是正数时长；路径中的每个 `:参数` 都必须且只能映射一次到对应的 `uri.参数`。当前 `backendRef.type` 固定为 `registry`，服务通过 Listener 的 `dgp.filter.http.dubboproxy` 中配置的注册中心集合发现；`serviceSelection.application` 和 `interface` 用于定位服务。旧 `target.cluster` 会迁移为 `integrationRequest.clusterName`，但不用于选择注册中心。运行时示例参见[Dubbo 注册中心配置](../docs/sample/dubbo/dubbo-registry.md)。PR #1046 生成的 `target`/`params` 对象会在读取和校验时迁移为当前模型，保存时写入新格式。

### 2.1 获取 API 路由 Schema

**请求**：

```http
GET /config/api/route/schema HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

返回数据是仅包含编辑器所用 AdminRouteBinding Schema 的数组。

### 2.2 获取 API 路由列表

**请求**：

```http
GET /config/api/route/list?scope=draft HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

scope=draft（默认值）查询草稿，scope=published 查询已发布路由。接口同时兼容旧的 unpublished 参数：1 表示草稿，0 表示已发布路由。草稿列表包含由后端计算的发布状态。

### 2.3 获取 API 路由详情

**请求**：

```http
GET /config/api/route/detail?name=<路由名>&scope=draft HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

name 是不可变的路由标识。查询已发布版本时将 scope 设为 published。

### 2.4 创建 API 路由草稿

**请求**：

```http
POST /config/api/route HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: application/json
cache-control: no-cache
```

请求体为 AdminRouteBinding JSON 对象。也可使用 {"object": <AdminRouteBinding>, "expectedRevision": <revision>} 包装对象，或通过表单字段 content 提交 YAML。

### 2.5 修改 API 路由草稿

**请求**：

```http
PUT /config/api/route?name=<路由名> HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: application/json
cache-control: no-cache
```

请求体为更新后的 AdminRouteBinding 对象。name 查询参数必须与 metadata.name 一致且不可修改。expectedRevision 可放在包装后的 JSON 请求体、查询参数或 If-Match 请求头中，用于拒绝过期更新。

### 2.6 校验或预览 API 路由

**请求**：

```http
POST /config/api/route/validate HTTP/1.1
POST /config/api/route/preview HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: application/json
cache-control: no-cache
```

两个接口都接收 AdminRouteBinding 对象，不会写入 etcd。校验接口返回包含 Schema 默认值的规范化对象；预览接口返回规范化对象以及生成的 Pixiu 旧格式 YAML。

### 2.7 获取 API 路由状态或 Diff

**请求**：

```http
GET /config/api/route/status?name=<路由名> HTTP/1.1
GET /config/api/route/diff?name=<路由名> HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

状态接口返回单条路由的草稿和已发布状态；Diff 接口返回草稿与已发布对象之间的字段差异。

### 2.8 查询已发布历史

**请求**：

```http
GET /config/api/route/history?name=<路由名> HTTP/1.1
Host: 127.0.0.1:8080
```

每次成功发布或删除都会在与运行时配置相同的 etcd 事务中保存不可变快照。历史记录包含单调递增 revision、发布时间和对象；删除记录不含对象。revision 以十进制字符串返回，以便旧安装中较大的 revision 标记可以被客户端精确保留。

`GET /config/api/route/history/list` 返回所有路由的最近历史摘要，包括删除记录。Admin 页面通过它展示已从草稿和已发布列表中消失的路由，并允许恢复之前发布过的版本。
历史记录不会自动清理，以保留旧版本回滚能力。

### 2.9 发布单条 API 路由

**请求**：

```http
PUT /config/api/route/publish?name=<路由名>&expectedRevision=<revision> HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

发布前会校验路由，并通过一个 etcd 事务原子更新该路由的已发布 AdminRouteBinding 和生成的运行时配置。expectedRevision 为可选项，可用于拒绝过期草稿。系统不提供 API 路由全量发布接口。

发布前还会检查旧运行时 Resource/Method 配置冲突。若 HTTP 方法和路径冲突，应先从旧运行时配置中移除对应路由。

### 2.10 回滚到已发布历史版本

**请求**：

```http
PUT /config/api/route/rollback?name=<路由名>&revision=<history-revision>&expectedRevision=<当前草稿版本> HTTP/1.1
Host: 127.0.0.1:8080
```

回滚会将选定快照写入草稿，再通过正常的原子发布流程生效。若并发修改导致发布冲突，快照会保留为草稿，当前运行时配置不变。请求必须且只能提供一个并发前置条件：`expectedRevision` 传入当前草稿版本；当路由在草稿和已发布范围都不存在时，使用 `expectedAbsent=true`。仅历史记录页面的回滚使用后一种条件，例如：

```http
PUT /config/api/route/rollback?name=<路由名>&revision=<history-revision>&expectedAbsent=true HTTP/1.1
Host: 127.0.0.1:8080
```

回滚到删除快照会删除该路由。

### 2.11 删除单条 API 路由

**请求**：

```http
DELETE /config/api/route?name=<路由名>&expectedRevision=<revision> HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

删除会通过一个 etcd 事务立即移除路由草稿和对应的已发布运行时配置。客户端发送请求前应先向用户确认删除。
expectedRevision 为可选项；如果提供，可避免删除读取后已被其他请求修改的草稿。

### 2.12 旧版 Resource/Method API 兼容

旧 Admin 客户端仍可使用以下接口：

- `/config/api/resource/list`、`/detail` 和 `/resource`（POST/PUT/DELETE）
- `/config/api/resource/method/list`、`/detail` 和 `/resource/method`（POST/PUT/DELETE）
- `/config/api/resource/publish` 和 `/config/api/resource/method/publish`

这些接口继续读写旧 etcd key 和 YAML 结构。AdminRouteBinding 发布前会检查与旧运行时路由的冲突；替换冲突路由前，应先通过旧接口或旧配置清理对应路由。
旧版 Method 更新接口的 `methodId` 查询参数为可选项；省略时保留 YAML 请求体中的 Method ID。通过旧接口创建已发布 Resource 时，运行时和草稿副本会在同一个事务中写入。旧版删除接口会拒绝删除已发布 AdminRouteBinding 所属的运行时 ID；路径更新若与其他 Resource/Method 写入竞争，会返回可重试冲突。

旧接口为兼容性保留 HTTP 200 响应信封，并在 `code` 和 `data` 字段中返回结果。RouteBinding 接口也使用 HTTP 200，但可能在响应中返回结构化校验详情。

## 三、PluginGroup 和 Plugin 相关

PluginGroup 用于维护可复用的 Pixiu HTTP Filter 插件组（`http_filters`），供 Listener 自由挑选。草稿、校验、预览、Diff、历史与回滚接口详见文末 [PluginGroup 草稿与生命周期](#plugingroup-草稿与生命周期)。

### 3.1 查看 PluginGroup 列表

**请求**：

```http
GET /config/api/plugin_group/list HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

### 3.2 查看 PluginGroup 详情

**请求**：

```http
GET /config/api/plugin_group/detail?name=security-core HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

### 3.3 创建 PluginGroup

**请求**：

```http
POST /config/api/plugin_group HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
```

**表单数据**：

```text
Content-Disposition: form-data; name="content"
name: "security-core"
description: "CORS 与限流插件链"
http_filters:
  - name: "dgp.filter.http.cors"
    config:
      allow_origin:
        - "*"
  - name: "dgp.filter.http.ratelimit"
```

### 3.4 修改 PluginGroup

**请求**：

```http
PUT /config/api/plugin_group HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
```

**表单数据**：

```text
Content-Disposition: form-data; name="content"
name: "security-core"
description: "CORS、限流与 OPA 鉴权插件链"
http_filters:
  - name: "dgp.filter.http.cors"
    config:
      allow_origin:
        - "*"
  - name: "dgp.filter.http.ratelimit"
  - name: "dgp.filter.http.opa"
```

### 3.5 删除 PluginGroup

**请求**：

```http
DELETE /config/api/plugin_group?name=security-core HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

### 3.6 发布 PluginGroup

**请求**：

```http
PUT /config/api/plugin_group/publish HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

携带 `?id=<draftId>&expectedRevision=<revision>` 时执行草稿原子发布；不带草稿参数时保留旧版暂存空间批量发布兼容。

## 四、OPA 策略

OPA 策略接口会代理请求到 OPA 服务端。未提供 `server_url` 或 `policy_id` 时，会使用默认值（`http://opa:8181` 和 `pixiu-authz`）。

### 4.1 获取 OPA 策略

**请求**：

```http
GET /config/api/opa/policy?policy_id=pixiu-authz HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

**Query 参数**：

* `policy_id`: OPA policy id（可选）
* `server_url`: OPA 服务地址（可选）
* `bearer_token`: OPA Bearer Token（可选）

**返回**：

```json
{
  "code": "10001",
  "data": "package pixiu.authz\n\ndefault allow := false\n"
}
```

若策略不存在，`data` 返回空字符串。

### 4.2 新增或更新 OPA 策略

**请求**：

```http
PUT /config/api/opa/policy HTTP/1.1
Host: 127.0.0.1:8080
Content-Type: multipart/form-data; boundary=-WebKitFormBoundary7MA4YWxkTrZu0gW
cache-control: no-cache
```

**表单数据**：

```text
Content-Disposition: form-data; name="policy_id"
pixiu-authz

Content-Disposition: form-data; name="content"
package pixiu.authz

default allow := false
```

可选表单字段：

* `server_url`
* `bearer_token`

### 4.3 删除 OPA 策略

**请求**：

```http
DELETE /config/api/opa/policy?policy_id=pixiu-authz HTTP/1.1
Host: 127.0.0.1:8080
cache-control: no-cache
```

**Query 参数**：

* `policy_id`: OPA policy id（可选）
* `server_url`: OPA 服务地址（可选）
* `bearer_token`: OPA Bearer Token（可选）

## 五、xDS 诊断

### 5.1 获取 xDS 发布状态

**请求**：

```http
GET /config/api/xds/status HTTP/1.1
Host: 127.0.0.1:8080
token: <admin-jwt>
```

该认证接口返回 xDS 监听状态、最近一次成功发布的快照版本、资源数量、发布时间、最近一次监听或候选配置错误，以及各条 xDS 资源链路的支持状态。

ready 只有在 xDS 端口已监听且至少一个快照成功发布时为 true；degraded 表示监听启动或新候选配置失败。

**返回**：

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

## Cluster 草稿与预览

旧 `/config/api/cluster` CRUD 接口的请求、响应格式保持不变。新草稿使用独立的随机 ID，故可保存 `metadata.name` 为空或字段不完整的对象。`sourceId` 通过服务端已有的 runtime Cluster key 关联已发布配置，不属于可编辑的 AdminCluster 对象。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | `/config/api/cluster/schema` | 返回只包含 AdminCluster 的 Schema 数组 |
| POST | `/config/api/cluster/draft` | 从 AdminCluster JSON/YAML 创建草稿，允许业务校验失败 |
| POST | `/config/api/cluster/draft?sourceId=17` | 从 runtime Cluster 17 建立草稿；请求体为空 |
| PUT | `/config/api/cluster/draft?id=<draftId>&expectedRevision=<revision>` | 按 etcd revision 条件更新草稿 |
| GET | `/config/api/cluster/draft/detail?id=<draftId>` | 读取草稿 |
| GET | `/config/api/cluster/draft/list` | 列出草稿 |
| POST | `/config/api/cluster/validate` | 严格校验对象，不保存 |
| POST | `/config/api/cluster/preview` | 严格校验并预览不含 runtime ID 的旧 Cluster YAML |
| GET | `/config/api/cluster/status?id=<draftId>` | 查看草稿、已发布 revision 和脏状态 |
| GET | `/config/api/cluster/diff?id=<draftId>` | 比较草稿与关联的 runtime Cluster |
| PUT | `/config/api/cluster/publish?id=<draftId>&expectedRevision=<revision>` | 校验后在一次 etcd 事务中发布到现有 runtime Cluster 键 |
| GET | `/config/api/cluster/history?id=<draftId>` | 按时间顺序列出不可变的已发布版本 |
| PUT | `/config/api/cluster/rollback?id=<draftId>&revision=<historyRevision>&expectedRevision=<draftRevision>` | 按草稿 revision 校验后恢复并发布历史版本 |
| DELETE | `/config/api/cluster/draft?id=<draftId>&expectedRevision=<revision>` | 只删除草稿，保留已发布 Cluster |

更新时必须提供正数 `expectedRevision`，也可通过 `If-Match` 或 JSON 包装对象 `{ "object": <AdminCluster>, "expectedRevision": 7 }` 传递。并发冲突返回 `10003`；校验失败返回 `10002`，字段路径位于 `data.issues`。保存、校验、预览、状态、diff 和历史查询不会写 runtime 键；发布和回滚在一次 etcd 事务中更新 runtime、草稿来源、历史和并发标记。已发布 Listener 引用的 Cluster 不允许改名或删除；旧 Cluster/Listener CRUD 也使用同一并发标记。旧接口直接修改后，先前建立的草稿会变为过期；需要删除该草稿，并从当前 runtime Cluster 重新建立草稿后再发布。旧 CRUD 写入不追加生命周期历史。etcd 发布成功后仍需等待 xDS 传播至网关。

发布历史按稳定的 runtime Cluster ID 存储。删除草稿不会删除历史，从同一个已发布 Cluster 重新建立草稿后仍可查询和回滚旧版本。`validate` 和 `preview` 会检查 runtime 名称是否重复；编辑现有 Cluster 时可通过可选的 `id=<draftId>` 参数，让服务端识别它自己的名称。发布事务会再次检查唯一性。

## PluginGroup 草稿与生命周期

PluginGroup 用于维护可复用的 Pixiu HTTP Filter 插件组合（`http_filters`，与 Listener `httpFilters` 使用完全一致的 `name` 与可编码为 xDS `structpb` 的 `config` 格式），供 Listener 按需挑选单个插件或整组导入。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | `/config/api/plugin_group/schema` | 返回只包含 AdminPluginGroup 的 Schema 数组（附带内置 HTTP Filter 候选名单） |
| GET | `/config/api/plugin_group/list` | 按名称顺序列出所有已发布 PluginGroup |
| GET | `/config/api/plugin_group/detail?name=<name>` | 读取单个已发布 PluginGroup 的持久化 YAML |
| POST | `/config/api/plugin_group` | 校验并直接创建已发布 PluginGroup |
| PUT | `/config/api/plugin_group` | 校验并直接更新已发布 PluginGroup |
| DELETE | `/config/api/plugin_group?name=<name>` | 按名称删除已发布 PluginGroup |
| POST | `/config/api/plugin_group/draft` | 从 AdminPluginGroup JSON/YAML 创建草稿，允许业务校验失败 |
| POST | `/config/api/plugin_group/draft?sourceName=security-core` | 从已发布 PluginGroup `security-core` 建立草稿；请求体为空 |
| PUT | `/config/api/plugin_group/draft?id=<draftId>&expectedRevision=<revision>` | 按 etcd revision 条件更新草稿 |
| GET | `/config/api/plugin_group/draft/detail?id=<draftId>` | 读取草稿 |
| GET | `/config/api/plugin_group/draft/list` | 列出草稿 |
| POST | `/config/api/plugin_group/validate` | 严格校验 Schema、xDS 过滤器配置兼容性与名称唯一性，不保存 |
| POST | `/config/api/plugin_group/preview` | 严格校验并预览持久化 PluginGroup YAML（`http_filters`） |
| GET | `/config/api/plugin_group/status?id=<draftId>` | 查看草稿、已发布 revision 和脏状态 |
| GET | `/config/api/plugin_group/diff?id=<draftId>` | 比较草稿与关联的已发布 PluginGroup |
| PUT | `/config/api/plugin_group/publish?id=<draftId>&expectedRevision=<revision>` | 校验后在一次 etcd 事务中发布到 `<root>/pluginGroup/<name>`（不带 `id`/`expectedRevision` 时保持旧版批量发布兼容） |
| GET | `/config/api/plugin_group/history?id=<draftId>` | 按时间顺序列出不可变的已发布版本 |
| PUT | `/config/api/plugin_group/rollback?id=<draftId>&revision=<historyRevision>&expectedRevision=<draftRevision>` | 按草稿 revision 校验后恢复并发布历史版本 |
| DELETE | `/config/api/plugin_group/draft?id=<draftId>&expectedRevision=<revision>` | 只删除草稿，保留已发布 PluginGroup |

更新时必须提供正数 `expectedRevision`，也可通过 `If-Match` 或 JSON 包装对象 `{ "object": <AdminPluginGroup>, "expectedRevision": 7 }` 传递。并发冲突返回 `10003`；校验失败返回 `10002`，字段路径位于 `data.issues`。已发布配置存于 `<root>/pluginGroup/<name>`，历史快照存于 `<root>/history/plugin-groups/<name>/<rev>`，通过 `<root>/unpublished/plugin-group-generation` 串行化并发写入。

**旧格式升级迁移说明**：升级前按旧 Go 插件模型（包含 `groupName` / `plugins` / `externalLookupName` 且不含 `http_filters`）写入的已发布配置，会在 `GET /config/api/plugin_group/list` 中显式标记 `"legacyFormat": true`，同时 `GET /config/api/plugin_group/detail` 仍保留其原始 YAML。可通过 `PUT /config/api/plugin_group` 直接提交新的 `http_filters` 覆盖迁移，或通过 `POST /config/api/plugin_group/draft?sourceName=<name>` 生成草稿并补充 `spec.httpFilters` 后发布迁移（废弃条目也可直接 `DELETE /config/api/plugin_group?name=<name>` 删除）。无参数的旧批量发布接口 `PUT /config/api/plugin_group/publish` 同样会按 `http_filters` Schema 校验并通过 `<root>/unpublished/plugin-group-generation` 原子推进版本号。
