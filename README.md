# Umami Go

以 Go 1.27 + Echo v5 + PostgreSQL 18 / TimescaleDB 与 Bun + Vite 8 + React 19 + HeroUI v3（纯开源 `@heroui/react 3.2.9`）构建的 Umami v3.5.1 全量自托管分析系统。前端 SPA 与双采集脚本内嵌进单个 Go 二进制，生产环境零 Bun/Node 运行时依赖。

## 架构概览（五域十八座）

- **`iam`**：`authn`（Argon2id + ES256 `kid` 轮换 + refresh CAS + 三元会话归属）、`user`、`team`（四角色 RBAC）、`security`（认证面限流 + RFC 6238 SHA-256 TOTP + 独立恢复码 + Step-Up）、`apikey`（开放 Bearer `umk_*`）。
- **`workspace`**：`website`（主报表时区 + 公开分享）、`segment`（分段 / Cohort / 时间线标注）、`link`（短链 `/q/:slug` + 1×1 GIF 像素 `/p/:slug`）、`board`（18 类组件自定义看板）。
- **`ingest`**：`event`（泳道 1 本地环形 WAL + 1:1 `session_seq` + `xid8` 水位）、`vitals`（Core Web Vitals 服务端评级）、`recording`（泳道 2 `/api/record` 1 MiB 硬限 + 按站独立 `.pack` 对象存储）、`telemetry`（泳道 3 `/api/error` 令牌桶防风暴 + RE2 堆栈去重）。
- **`analytics`**：`rollup`（`xid8` 安全水位增量推进）、`overview`（三层全时区 100% 精确 UV 路由）、`report`（漏斗 / 全时区留存 / 归因）、`experience`（鉴权零解压录屏流 / 零脚本热图沙箱 / 错误聚类 / CWV 精确分位数）。
- **`platform`**：`settings`（`config.Source` 动态配置 + 15 秒周期刷新）、`health`（`/v1/health/drain`）、`webembed`（SPA 与采集脚本 `embed.FS` 宿主 + `/share/:slug` 动态 OG Meta）。

开发红线与工程判据详见 [AGENTS.md](AGENTS.md)、[docs/standards/服务端工程通则-1.1.md](docs/standards/服务端工程通则-1.1.md) 与 [docs/standards/服务端开发规范-1.0.md](docs/standards/服务端开发规范-1.0.md)。

## 快速启动（Docker Compose）

```bash
cp .env.example .env
# 编辑 .env 替换数据库密码、INGEST_SALT、FIELD_ENCRYPTION_KEY 与管理员口令
docker compose up -d --build
```

服务启动后访问 `http://localhost:8080/`，探针地址 `GET /v1/health/drain`。

## 从原版 Umami v2/v3 离线迁移历史数据

仓库提供独立离线迁移 CLI `cmd/migrate-umami`，支持只读预检（`--dry-run`）、游标分批流式导入、幂等重跑以及自动推进 `analytics.rollup` 精确 UV 位图汇总。

### 本地二进制执行

```bash
make build-migrate-cli

# 1. 先执行干跑预检，核对源库记录量
./bin/umami-migrate \
  --source-dsn "postgres://umami:pass@legacy-host:5432/umami?sslmode=disable" \
  --target-dsn "postgres://umami:pass@localhost:5432/umami?sslmode=disable" \
  --dry-run

# 2. 执行正式迁移（自动建表、分批导入事件并重建精确 UV 与会话汇总）
./bin/umami-migrate \
  --source-dsn "postgres://umami:pass@legacy-host:5432/umami?sslmode=disable" \
  --target-dsn "postgres://umami:pass@localhost:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai" \
  --temp-password "ChangeAfterMigration2026!" \
  --batch-size 2000
```

### Docker Compose Profile 执行

```bash
docker compose --profile migrate run --rm migrate \
  --source-dsn "postgres://umami:pass@legacy-host:5432/umami?sslmode=disable" \
  --target-dsn "postgres://umami:umami_change_me@timescaledb:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai"
```

> 说明：原版 Umami 使用 bcrypt 口令散列，本仓锁定 Argon2id（`m=64M, t=3, p=4, keyLen=32`）。迁移时为历史用户写入通过 `--temp-password` 派生的 Argon2id 口令（未指定时自动生成不可猜随机占位散列），迁移完成后请引导用户重设口令。

## 本地开发与全量十二道门禁

```bash
# 仅跑后端静态分析、四大自检与单测
make gates

# 全栈 CI 门禁（含 sqlc 零漂移、PG 18 黄金测试、前端体积门禁与双二进制构建）
make ci
```
