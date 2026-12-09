# Pixiu Admin 使用与配置文档

[English](README.md) | **中文**

**Pixiu Admin（v2）** 是 Apache Dubbo-Go-Pixiu 网关的可视化控制平面，前端基于 React + TypeScript + Vite 构建，Go 后端基于 `AdminRouteBinding` 模型提供校验、草稿保存、Diff 预览、原子发布、历史回滚以及 xDS 快照推送能力。

- 后端 API 参考：[API_CN.md](API_CN.md)（Swagger 地址：`http://127.0.0.1:8081/swagger/index.html`）
- 前端开发说明：[web/README.md](web/README.md)
- 开发者文档目录：[docs/developer/README.md](../docs/developer/README.md)（含 [xds-operations.md](../docs/developer/xds-operations.md)）
- 一键可复现 HTTP -> Dubbo 示例：待合入 [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190)（`admin/http-to-dubbo`）

---

## 一、快速部署

### 1.1 使用 Docker Compose 启动

在仓库根目录执行：

```bash
docker compose up -d
docker compose ps
```

完整的 HTTP -> Dubbo 端到端示例（含 Dubbo Provider、`dubboproxy` 网关配置与一键脚本）见待合入的 [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190)（目标路径 `admin/http-to-dubbo`）。

| 服务 | 端口 | 用途 |
| --- | ---: | --- |
| Admin Web | 8088 | React 管理控制台（`http://127.0.0.1:8088/login`） |
| Admin API | 8081 | REST API 与 Swagger |
| Admin xDS | 18000 | gRPC Delta ECDS 管理端口 |
| Pixiu Gateway | 8888 | 网关数据面监听端口 |
| etcd | 2379 / 2380 | 配置中心（与示例注册中心） |
| MySQL | 3306 | Admin 账号数据库 |
| OPA | 8181 | 策略服务 |

> **提示**：Compose 配置面向本地开发与演示。首次以空 etcd 启动 Pixiu 网关时，需先确保 etcd 中存在 `/pixiu/config/api/base` 键（例如通过 Admin 接口 `POST /config/api/base/` 或 `etcdctl put /pixiu/config/api/base 'name: pixiu'`）。

### 1.2 Admin JWT 签名密钥

如果未设置 `DUBBOGO_PIXIU_JWT_SIGN_KEY` 或将其设为空值，Pixiu Admin 会在进程内生成随机签名密钥。单实例可以直接启动，但重启会使已有的管理端 JWT 失效。若需要重启后保持会话有效，或运行多个副本，应向每个实例提供同一把至少 32 字节的独立随机密钥（可用 `openssl rand -hex 32` 生成并放入本地 `.env`，切勿提交到仓库）。显式配置过短密钥或旧默认值将导致启动失败。

### 1.3 从源码运行

1. 确保本地已启动 MySQL（导入 [pixiu_demo.sql](resources/sql/pixiu_demo.sql)）与 etcd（参考 [configs/admin_config.yaml](../configs/admin_config.yaml)）。
2. 启动 Admin 后端（同时通过 `-c` 与 `-a` 指定配置文件）：

```bash
go run ./cmd/admin/admin.go -c ./configs/admin_config.yaml -a ./configs/admin_config.yaml
```

3. 启动 Web 前端（开发服务器默认监听 `8088` 并将接口代理至 `http://127.0.0.1:8081`，可通过 `VITE_BACKEND_URL` 覆盖）：

```bash
cd admin/web
npm ci
npm run dev -- --host 0.0.0.0
```

4. 如需一键启动 **Dubbo Provider + etcd + Admin + Pixiu** 验证完整链路，可关注待合入的 [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190)（`admin/http-to-dubbo`）。

---

## 二、登录与控制台总览

打开浏览器访问 [http://127.0.0.1:8088/login](http://127.0.0.1:8088/login)，使用默认管理员账号 **`admin` / `pixiuadmin`** 登录（后端启动时若表中无 `admin` 账号会自动初始化）。首次登录后建议前往左下角 **个人中心** 修改密码，管理员也可在个人中心创建其他账号。

![Admin v2 登录页](../docs/images/admin/v2-login.png)

登录后进入 **总览（Overview）** 页面，可查看网关 API 路由、集群、监听器数量与最近配置变更：

![Admin v2 总览页](../docs/images/admin/v2-overview.png)

---

## 三、API 路由全生命周期管理（HTTP -> Dubbo）

新版控制台通过 **`AdminRouteBinding`** 模型管理 API 路由，实现“表单 / YAML 双向编辑 -> 服务端校验 -> 草稿保存 -> Diff 预览 -> 原子发布 -> 历史回滚”闭环，并将发布后的路由编译写入 etcd `resources/*` 下发至 Pixiu。

### 3.1 新建路由与结构化表单校验

1. 点击左侧导航 **API 路由** -> 右上角 **+ 新建 API 路由**。
2. 在 **表单** 标签页填写 HTTP 入口与 Dubbo 泛化调用目标（对应 [admin_route_binding.yaml](../pkg/config/schema/testdata/admin_route_binding.yaml) 示例结构）：
   - **路由名称**（`metadata.name`）：`user-get`
   - **入口协议 / 路径 / 请求方法**：`HTTP`、`/api/v1/users/:id`、`GET`
   - **后端目标**：`Application=UserProvider`、`Interface=com.example.UserService`、`Method=GetUser`、`Group=stable`、`Version=1.0.0`、`Timeout=750ms`
   - **入站请求参数映射**：点击 **+ 添加参数**，填写 `from=uri.id`、`参数位置=0`、`Dubbo 类型=java.lang.String`
3. 点击右上角 **校验**，确认服务端返回“配置校验通过，默认值已补齐”，然后点击 **保存草稿**（页面右上角显示 `草稿 rev` 版本号）。

![API 路由结构化表单](../docs/images/admin/v2-route-form.png)

### 3.2 YAML 源配置双向同步

切换到 **YAML** 标签页，可直接编辑标准 `AdminRouteBinding` YAML 源配置，语法与 Schema 有效的改动会实时同步回结构化表单：

![AdminRouteBinding YAML 源编辑](../docs/images/admin/v2-route-yaml.png)

### 3.3 发布差异（Diff）与运行时编译预览

- 点击 **Diff** 标签页，可在发布前查看当前草稿与线上已发布版本的字段级差异：

![发布前字段级 Diff 对比](../docs/images/admin/v2-route-diff.png)

- 点击 **预览** 标签页，可实时查看 `AdminRouteBinding` 编译生成的传统 Pixiu `api_config.yaml` 运行时配置，确认无误后再提交发布：

![运行时配置编译预览](../docs/images/admin/v2-route-preview.png)

### 3.4 原子发布、历史记录与回滚

点击右上角 **发布** 按钮，Admin 会通过单次 etcd 事务原子更新已发布区、运行时 `resources/*` 键以及不可变历史快照。发布后可在 **历史** 标签页查看每次发布的版本记录，并支持点击 **回滚到此版本** 恢复任意历史版本（包括已删除路由的恢复）：

![发布历史与版本回滚](../docs/images/admin/v2-route-history.png)

返回 **API 路由** 列表，可以看到 `user-get` 状态已更新为 **已发布 / 已启用**：

![API 路由列表](../docs/images/admin/v2-routes-list.png)

### 3.5 验证网关真实转发

在运行暴露 `com.example.UserService#GetUser` 的 Dubbo Provider 与启用 `dubboproxy` 的 Pixiu Gateway 后（对应示例见待合入的 [apache/dubbo-go-pixiu-samples#190](https://github.com/apache/dubbo-go-pixiu-samples/pull/190)），执行 `curl` 测试请求转发：

```bash
curl -i http://127.0.0.1:8888/api/v1/users/42
```

预期返回真实 Dubbo Provider 响应：

```json
{"application":"UserProvider","group":"stable","id":"42","name":"pixiu-demo-user-42","version":"1.0.0"}
```

---

## 四、其他控制台模块说明

| 模块 | 当前能力与交互方式 |
| --- | --- |
| **集群（Clusters）** | 通过列表与 YAML 抽屉进行创建、编辑与删除，写入 etcd `clusters/*` 并由 Admin xDS 同步至 Pixiu `ClusterManager`（`AdminCluster` 统一 Schema 见 `pkg/config/schema/cluster.go`，结构化页面待后续 PR 接入） |
| **监听器（Listeners）** | 通过列表与 YAML 抽屉管理监听配置，写入 etcd `listeners/*` 并由 Admin xDS 推送至 Pixiu `ListenerManager` |
| **OPA 策略（OPA Policies）** | 代理查询、更新与删除 OPA Rego 策略（`/config/api/opa/policy`） |
| **xDS 诊断** | 通过 `GET /config/api/xds/status` 查看 xDS 端口监听状态、最新快照版本与就绪/降级状态，详见 [xds-operations.md](../docs/developer/xds-operations.md) |
| **插件组 / 限流** | 前端已提供界面框架；当前后端未注册通用插件组 CRUD 与限流配置路由（仅保留旧版 `/config/api/plugin_group/publish`） |
| **旧版 Resource / Method API** | 后端保留 `/config/api/resource*` 与 `/config/api/resource/method*` 接口以兼容旧客户端，详见 [API_CN.md](API_CN.md) |

---

## 许可证

本项目采用 [Apache License 2.0](../LICENSE) 开源许可。
