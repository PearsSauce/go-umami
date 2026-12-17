# AGENTS.md

本项目是以 Go + Echo v5 + PostgreSQL 18.7 / TimescaleDB 2.32.3 与 Bun + Vite 8 + React 19 + HeroUI v3 构建的 Umami v3.5.1 全量自托管分析系统复刻仓库。

## 强制遵循的开发规范（改动代码前必读）

1. **通用工程判据**：[docs/standards/服务端工程通则-1.1.md](docs/standards/服务端工程通则-1.1.md)（判据、理由与违约表现的唯一母本，条款编号只增不改）。
2. **本项目实施卷**：[docs/standards/服务端开发规范-1.0.md](docs/standards/服务端开发规范-1.0.md)（五域二十座边界、十二角色映射、事务与高吞吐采集/副本适配、SQL 双轨、安全基线、四大构建期自检与十二道门禁；其中 `platform/mcp` 为现行第 20 座，`ingest/recording`（Replay/Heatmap）延后规划）。

## 不可交易红线（违反即打回）

1. **边界与依赖**：服务端代码严格落在 `internal/<域>/<座>/{domain,application,infrastructure,interfaces}`（五域二十座：`iam`、`workspace`、`ingest`、`analytics`、`platform`）；跨域仅经消费方 `domain` 窄口与 `cmd/fx/adapters.go`；`module.go` 是座内唯一允许出现 `fx.` 的文件；控制台执行四层同形（源码 / `/v1/<域>/<座>/{admin|me}` / 权限码 / `apps/web/src/feature/<域>/<座>`）。
2. **统一事务与守卫**：仓储方法首行必须调用 `inTx(ctx)`（内部走 `database.MustTx`），严禁静默回落连接池；写用例走 `database.RunTx`，读用例走 `database.RunReadTx` / `database.RunReplicaReadTx`；失败记账、重放全会话撤销、`BlobStore` 读写、缓存清理、外部投递与事件发布必须在事务外。采集入口（`/api/send`、`/api/batch`、`/api/record`）禁止同步开库事务，经本地环形 WAL 异步成批进入 `RunTx`。
3. **注释与文案纪律**：代码注释、提交信息、日志与对外文案严禁口语化、第一人称、情绪词、比喻堆叠、对话原文与感叹号；注释写"为什么"（陈述句 + 判据 + 违约表现）；决策写 `YYYY-MM-DD 定案：...`；`TODO` 必须采用 `// TODO(owner, YYYY-MM-DD): 当 <条件> 成立时，<做什么>，因为 <为什么现在不做>。`；客户答复严禁泄露表名/字段名/SQLSTATE，日志严禁出现凭据与明文隐私。
4. **SQL 与精确 UV 红线**：OLTP 与固定结构聚合 100% 使用 `sqlc`（生成物在 `db/` 禁止手改）；仅 `analytics/{overview,report,experience}` 允许受控动态构造器（白名单列 + 占位符 + 显式列 + RE2 + `COALESCE` 负向 + `testcontainers-go` 黄金测试）；严禁 `SELECT *` 与字符串拼接；严禁使用 HLL 替代全周期全时区 100% 精确 UV。
5. **安全基线**：口令使用 Argon2id（`m=64M, t=3, p=4, keyLen=32`）+ 全早退分支 `burnPasswordCycle`；令牌使用 ES256 + `kid` 轮换 + refresh CAS；会话验票只走三元归属 `IsActiveSessionFor`（禁存活缓存）；已登录复用内核码强制 `apperr.DemoteLoginGrade`；新增自定义头同步 `cmd/fx/http.go` 的 `corsAllowHeaders`；公开验凭据端点同步 `authSurfacePrefixes`；浏览器原样交回载荷使用 `json.RawMessage`；Cookie 强制 Host-Only；Replay 与 Heatmap 执行双向 XSS 隔离。
6. **前端与工具链红线**：Bun 仅用于包管理、脚本、双采集脚本打包与纯逻辑单测（CI 锁定 `oven/bun:1.4-debian`）；SPA 构建强制 Vite 8，生产零 Bun/Node 运行时；UI 使用 `@heroui/react 3.2.9`（Apache-2.0）并允许在经用户授权的环境接入 `@heroui-pro/react 1.1.0`（图表、KPI 与代码块组件）。

## 提交前门禁顺序

服务端与全栈提交须按 [服务端开发规范-1.0.md §10.2](docs/standards/服务端开发规范-1.0.md) 顺序执行门禁：`go build ./...` → `go vet` & `golangci-lint` → `sqlc generate && git diff --exit-code` → OpenAPI 零漂移 → `cmd/ddlcheck` → `cmd/routecheck` → `cmd/proccheck` → `cmd/txcheck` → 领域/应用单测 → 全时区精确 UV 黄金测试 → 前端体积与构建检查 → 安全与对拍门禁。
