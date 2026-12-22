# Umami Go

[English](./README.md) | **简体中文** · [GitHub](https://github.com/PearsSauce/go-umami) · [CNB 国内仓库](https://cnb.cool/nsuuu/go-umami) · [MIT 许可](./LICENSE)

Umami Go 是面向自托管场景构建的 Umami v3.5.1 全量复刻分析系统，后端采用 **Go 1.27 + Echo v5 + PostgreSQL 18 / TimescaleDB**，前端采用 **Bun + Vite 8 + React 19 + HeroUI v3**。管理控制台 SPA 与零依赖采集脚本（`script.js`，gzip <= 2.2 KB）均内嵌至单个 Go 可执行文件，生产环境零 Bun/Node.js 运行时依赖。

---

## 核心特性

- **单二进制自托管**：将后端 API、后台工作协程、内嵌数据库迁移脚本、React 19 SPA 与 `script.js` 采集脚本编译为单个独立可执行文件 `umami-server`。
- **全周期全时区 100% 精确 UV**：基于 PostgreSQL 18 + TimescaleDB 与 `xid8` 事务水位驱动的增量 RoaringBitmap 汇总，确保任意时间范围与 IANA 时区下独立访客数 100% 精确，不使用 HyperLogLog 近似估算。
- **高吞吐非阻塞采集**：公开采集入口（`/api/send`、`/api/batch`）不在请求路径同步开启数据库事务；事件先经单站点令牌桶限流与本地环形 WAL 缓冲，补充 IP 归属地解析后由后台批量异步落库。
- **完整分析能力与可视化**：
  - 站点概览（含环比变化）、实时访客流、会话列表与右侧访问轨迹抽屉、事件流与事件属性（Event Data）聚合分析。
  - 概览页与公开分享页均支持三态零气泡访客分布地图（**2D 世界**、**2D 中国省级热力**与 **3D 飞线地球**）。
  - 高级报表工作台：漏斗（Funnel）、全时区精确留存（Retention）、归因（Attribution）、转化目标（Goals）与用户路径流向（Journey）。
  - 前端体验监控：错误问题聚类（RE2 堆栈去重）与 Core Web Vitals（`LCP`、`INP`、`CLS`、`FCP`、`TTFB`）服务端评级及精确分位数。
  - 工作区资产：自定义多组件看板（Board）、分段与时间线标注（Segment / Annotation）、短链（`/q/:slug`）与二维码生成、1x1 GIF 追踪像素（`/p/:slug`）、站点数据重置（Reset）及带动态 OG Meta 的公开分享页（`/share/:slug`）。
- **企业级 IAM 与安全基线**：
  - 全业务实体统一采用 UUID v7 主键；口令采用 Argon2id（`m=64 MiB, t=3, p=4, keyLen=32`），所有早退分支执行恒定耗时伪验证。
  - ES256 JWT 访问令牌（支持 `kid` 轮换）、原子 refresh CAS、Host-Only Cookie 及实时三元会话归属核验（`IsActiveSessionFor`）。
  - 多用户管理、四角色团队 RBAC、开放 API Key（`Bearer umk_*`）、RFC 6238 SHA-256 TOTP 双因素认证（含恢复码与敏感操作 Step-Up）以及 OpenID Connect / OAuth 2.0 单点登录（PKCE `S256` + Back-Channel Logout 1.0 + 资料同步）。
- **可选扩展组件**：支持接入 Redis 7/8 实现分布式限流与共享缓存（未配置 `REDIS_URL` 时自动回落本地内存模式），并支持可选 PostgreSQL 只读副本分流分析查询。
- **生产级历史数据迁移工具**：内置 `umami-migrate`，支持从原版 Umami v2/v3 在线 PostgreSQL、在线 MySQL/MariaDB 或离线 `.sql` / `.dump` / `.sql.gz` 备份（含 `pg_dump -Fc` `PGDMP` 自定义归档与 `mysqldump`）迁移数据，具备断点续传、自动重建精确 Rollup 汇总与按站点对账能力。

---

## 系统架构

```mermaid
flowchart LR
    Browser["被采集站点 (script.js <= 2.2 KB)"] -->|"POST /api/send, /api/batch, /api/vitals, /api/error"| Ingest["采集域 ingest (环形 WAL + 令牌桶 + IP 归属地)"]
    Admin["控制台 SPA / 公开分享页 (内嵌 React 19 + HeroUI v3)"] -->|"REST /v1/* 与 /api/share/*"| API["Echo v5 HTTP 入口 + IAM 鉴权/RBAC"]
    API --> Workspace["工作区域 workspace (站点、分段、短链、看板)"]
    API --> Analytics["分析域 analytics (概览、报表、体验监控)"]
    Ingest -->|"异步批量 RunTx"| PG[("PostgreSQL 18 / TimescaleDB")]
    PG -->|"xid8 增量水位"| Rollup["精确汇总协程 rollup (RoaringBitmap 精确 UV)"]
    Rollup --> PG
    Workspace --> PG
    Analytics -->|"主库或只读副本"| PG
    API -. "可选接入" .-> Redis[("Redis 7/8 (分布式限流与共享缓存)")]
```

### 领域边界（5 域 20 座模块）

服务端严格遵循分层边界（`internal/<域>/<座>/{domain,application,infrastructure,interfaces}`），在源码目录、HTTP 路由（`/v1/<域>/<座>/{admin|me}`）、权限码与前端功能目录（`apps/web/src/feature/<域>/<座>`）之间执行四层同形。跨域协作仅通过消费方领域窄口与 [cmd/fx/adapters.go](./cmd/fx/adapters.go) 装配。（`ingest/recording` 回放/热图座延后至后续版本规划。）

| 域 | 座模块 | 核心职责 |
| --- | --- | --- |
| **`iam`** | `user`, `team`, `security`, `authn`, `apikey` | 用户管理、四角色团队 RBAC、认证面限流、TOTP 2FA 与 Step-Up、Argon2id/ES256/OIDC SSO 鉴权、开放 API Key（`umk_*`） |
| **`workspace`** | `website`, `segment`, `link`, `board` | 站点与主报表时区管理、数据重置与公开分享、分段/群体/标注、短链（`/q/:slug`）与追踪像素（`/p/:slug`）、自定义看板 |
| **`ingest`** | `event`, `vitals`, `telemetry` | 泳道 1 本地环形 WAL 采集管道、1:1 `session_seq`、单站点限流、IP 归属地解析、Core Web Vitals 评级、前端错误采集与 RE2 堆栈去重 |
| **`analytics`** | `rollup`, `overview`, `report`, `experience` | `xid8` 水位 RoaringBitmap 汇总、三层全时区精确 UV 概览/实时/会话/事件、漏斗/留存/归因/目标/路径报表、错误与 CWV 分析 |
| **`platform`** | `settings`, `health`, `mcp`, `webembed` | 动态运行时配置（`config.Source` 15 秒刷新）与数据保留期 GC 协程、就绪/摘流探针（`/v1/health/drain`）、只读 MCP Streamable HTTP 宿主（`/mcp`）、`embed.FS` 前端脚本宿主与 `/share/:slug` OG Meta |

---

## 技术栈

| 层级 | 技术选型 |
| --- | --- |
| **后端** | Go 1.27、Echo v5、Uber Fx、`pgx/v5`、`sqlc`、`RoaringBitmap/roaring/v2`、`golang.org/x/crypto`（Argon2id） |
| **存储与缓存** | PostgreSQL 18，启用超表与压缩需要 TimescaleDB 2.x。可选 PostgreSQL 只读副本与 Redis 7/8 `go-redis/v9` |
| **前端** | Bun 1.4（仅构建与测试工具链）、Vite 8、React 19、TypeScript 6、Tailwind CSS v4、`@heroui/react 3.2.9`、`@heroui-pro/react 1.1.0`、Recharts、MapLibre GL 6 |
| **采集脚本** | 零依赖 TypeScript IIFE 产物（`packages/tracker`），gzip 体积门禁 <= 2,252 字节（`2.2 KB`） |

---

## 快速开始

### 方式一：Docker Compose（推荐）

```bash
# GitHub
git clone https://github.com/PearsSauce/go-umami.git
# 国内镜像仓库（CNB）
# git clone https://cnb.cool/nsuuu/go-umami.git

cd go-umami
cp .env.example .env
# 编辑 .env，替换 5 项必需密钥与初始口令即可
docker compose up -d
# 如需从本地源码构建：docker compose up -d --build
```

[docker-compose.yml](./docker-compose.yml) 启动的服务包括：
- `timescaledb`：内置 TimescaleDB 扩展初始化的 PostgreSQL 18 实例
- `redis`：Redis 7 LRU 共享缓存与分布式限流存储
- `umami`：生产镜像（Debian bookworm-slim，零 Bun/Node 运行时），监听 `http://localhost:8080`：
  - GitHub 容器仓库（`linux/amd64`、`linux/arm64`）：`ghcr.io/pearssauce/go-umami:latest`
  - CNB 国内镜像仓库（国内服务器推荐）：`docker.cnb.cool/nsuuu/go-umami:latest`

若已有外部 PostgreSQL 18 实例，只需 5 个必需环境变量即可直接运行容器（国内环境可将镜像替换为 `docker.cnb.cool/nsuuu/go-umami:latest` 加速拉取）：

```bash
docker run -d --name go-umami -p 8080:8080 -v umami_data:/data \
  -e DATABASE_URL="postgres://umami:password@pg-host:5432/umami?sslmode=disable" \
  -e INGEST_SALT="replace-with-32byte-random-ingest-salt" \
  -e FIELD_ENCRYPTION_KEY="replace-with-32byte-random-master-key" \
  -e BOOTSTRAP_ADMIN_USERNAME="admin" \
  -e BOOTSTRAP_ADMIN_PASSWORD="ChangeMeStrongPass2026" \
  ghcr.io/pearssauce/go-umami:latest
```

健康检查：

```bash
curl -fsS http://localhost:8080/v1/health/drain
```

### 方式二：本地构建并运行单二进制

前置依赖：Go 1.27+、Bun 1.4+ 与可访问的 PostgreSQL 18 实例。

```bash
# 安装前端依赖并编译内嵌 SPA 与采集脚本的单二进制
bun install --frozen-lockfile
make build-single-binary

# 启动 umami-server（启动时自动按序执行内嵌建表迁移）
LISTEN_ADDR=":8080" \
DATABASE_URL="postgres://umami:password@localhost:5432/umami?sslmode=disable" \
INGEST_SALT="replace-with-random-ingest-salt" \
FIELD_ENCRYPTION_KEY="replace-with-32byte-random-key" \
BOOTSTRAP_ADMIN_USERNAME="admin" \
BOOTSTRAP_ADMIN_PASSWORD="ChangeMeStrongPass2026" \
./bin/umami-server
```

启动后访问 `http://localhost:8080/`，使用引导初始化的管理员账号登录。

### 数据库升级与存量超表补迁

将 `DATABASE_URL` 指向 PostgreSQL 18 主库，使用新版本二进制和表所有者账号直连。先执行只读预检，核对输出中的目标库、schema、版本、待迁移清单和逐表状态。Compose 用户可执行 `docker compose run --rm --no-deps umami db check`，后续命令同样替换二进制路径。

```bash
./bin/umami-server db check
```

预检输出 JSON，退出码 0 表示就绪，1 表示待处理或检查失败，2 表示参数或连接配置无效。普通 PostgreSQL 可独立运行。严格验收时加 `--require-timescale`。若 `timescale_preloaded` 为 `null`，当前角色看不到预加载配置，请由管理员核对。迁移记录丢失、同模块版本断档、校验和不符或存在未知版本时，应先核对备份和应用版本，避免手工删除记录重跑。

**写入前先验证备份可恢复，评估剩余磁盘和 WAL 空间，停掉所有写入实例。** 在维护窗口内按需逐步执行。命令不会升级 PostgreSQL 或安装扩展。

1. 若存在待执行的结构迁移，运行 `./bin/umami-server db migrate --apply --timeout 30m`。每份迁移独立提交。大表升级建议在启动服务前完成，服务启动迁移仍限时 60 秒。
2. 若启用 TimescaleDB，由管理员预加载扩展、按需重启并在目标库执行 `CREATE EXTENSION IF NOT EXISTS timescaledb;`。普通库后装扩展时，历史条件迁移已登记，重启不会补转存量表。执行 `./bin/umami-server db check --require-timescale` 查看待转换表和大小。
3. 运行 `./bin/umami-server db timescale --apply --timeout 30m`。可加 `--table ingest_website_events` 先处理单表。命令逐表加锁、转换、复查并提交，等待其他升级任务最多 15 秒，单次表锁等待最多 2 秒。超时后先检查锁占用，再次预检并重试。已提交的表会保留，整体回退需恢复备份。发现不兼容的索引、分区或策略时，先人工核对。
4. 再次执行 `./bin/umami-server db check --require-timescale`，确认 6 张超表和 3 条 7 天压缩策略就绪，再恢复写入。普通 PostgreSQL 只需执行 `db check`。

实库回归使用 `make test-timescale`。请将 `TEST_TIMESCALE_DATABASE_URL` 指向已安装 TimescaleDB 的独立 PostgreSQL 18 测试实例，账号需能创建临时数据库、schema 和扩展。测试会清理自己创建的对象。请勿使用生产库。

---

服务启动、显式迁移与离线导入共用目标库预检。输出中的 `status` 分为 `ready`、`degraded` 和 `blocked`。普通 PostgreSQL 或后装扩展尚未补迁时可降级运行。只读目标、迁移历史损坏、不可兼容的结构和绕过业务水位的自动清理策略会阻止写入。启动时会自动应用安全的待执行迁移，离线导入使用 `--apply-schema=false` 时要求迁移已经完成。历史回填等待时间由新增迁移 007 记录，存量任务从升级时开始计时。

### 运行状态与数据覆盖

管理员在“设置 → 运行状态”查看四路队列、数据库连接占用、复制延迟、汇总与回填积压、清理及压缩任务告警。每 15 秒采样，队列计数从进程启动开始。主事件容量按字节统计，其他队列按记录数统计。运行状态与恢复写入结构化日志，公开的 `/v1/health/drain` 仅用于连通性和摘流探测。

`GET /v1/platform/health/admin/runtime` 仅接受管理员会话。Prometheus 使用独立的 `METRICS_BEARER_TOKEN` 抓取 `/v1/platform/health/admin/metrics`，通过 HTTPS 传输。每个实例分别抓取。可将 [告警规则](deploy/prometheus/umami.rules.yml) 加入 Prometheus 的 `rule_files`，由现有 Alertmanager 根据 `severity` 分发通知。

```yaml
scrape_configs:
  - job_name: umami
    scheme: https
    metrics_path: /v1/platform/health/admin/metrics
    authorization:
      type: Bearer
      credentials_file: /run/secrets/umami_metrics
    static_configs:
      - targets: ["analytics.example.com"]
```

留存、漏斗、归因、转化目标和路径流向会返回 `coverage`。出现 `history_gap` 时，控制台提示历史缺口并禁用当前报表导出。仅归因回溯期缺失时，已确认的转化总数仍可使用。此时 `lookback_coverage` 为 `history_gap`，CSV 和 MCP 按 `source_status` 区分已知来源、直接访问和来源未知。

### 发布前检查

使用 Bun 1.4.5 执行 `bun install --frozen-lockfile` 和 `make webembed-check`，重建并核对每个嵌入文件。发现差异时执行 `make build-single-binary` 并纳入更新的嵌入产物。GitHub 与 CNB 需要在可信的依赖安装阶段提供 HeroUI Pro 的 `HEROUI_AUTH_TOKEN`，缺少授权的外部 PR 需要在受信任环境复核。发布前会运行 PostgreSQL 18、TimescaleDB 和容器启动检查，生产镜像仍只包含 Go 程序与静态资源。

## 采集脚本与接口集成

### 引入 `script.js`

在需要统计的站点 `<head>` 中加入以下标签（站点 ID 可在 **网站 -> 设置** 获取）：

```html
<script
  defer
  src="https://analytics.example.com/script.js"
  data-website-id="01950000-0000-7000-8000-000000000001"
></script>
```

支持的脚本属性与客户端 API：
- 标签属性：`data-host-url`、`data-auto-track="false"`、`data-domains="a.com,b.com"`、`data-do-not-track="true"`、`data-exclude-search="true"`、`data-exclude-hash="true"`、`data-tag="prod"`、`data-before-send="myHook"`。
- 声明式点击埋点：`data-umami-event="signup"` 与 `data-umami-event-<key>="<value>"`。
- 编程式 API：`window.umami.track(eventName, props)`、`window.umami.track((props) => ({ ...props, url }))` 与 `window.umami.identify(distinctId, traits)`。

### HTTP 接口与兼容层

- **控制台原生接口**：`/v1/<域>/<座>/{admin|me}/*`（支持 Host-Only Cookie、ES256 Bearer 令牌与 `Bearer umk_*` API Key）。
- **公开采集与访问面**：`POST /api/send`、`POST /api/batch`、`POST /api/vitals`、`POST /api/error`、`GET /share/:slug`、`GET /api/share/:slug/overview`、`GET /q/:slug`、`GET /p/:slug`。
- **可选 Umami 只读兼容层**（`UMAMI_COMPAT_API_ENABLED=true` 时启用，供既有 Umami 生态工具零改动直连）：
  - `GET /api/me`
  - `GET /api/websites`
  - `GET /api/websites/:website_id/active`
  - `GET /api/websites/:website_id/stats`
  - `GET /api/websites/:website_id/pageviews`
  - `GET /api/websites/:website_id/metrics`
  - `GET /api/websites/:website_id/event-data/events`

### AI Agent 运营分析接入（MCP Server）

Umami Go 内置基于官方 Go MCP SDK 的无状态 **Streamable HTTP MCP** 入口（`POST /mcp`，默认由 `MCP_ENABLED=true` 开启），直接复用现有只读 `Bearer umk_*` API 密钥（零数据库改动、严格租户隔离、单 Key 令牌桶限流与外部采集文本防提示词注入清洗）。

在 Claude、Cursor、Kettu、Dify、Cherry Studio 等支持远程 MCP 的客户端中填入 1 段配置即可解锁全部运营分析能力（也可在控制台 **设置 -> API 密钥** 页面一键复制）：

```json
{
  "mcpServers": {
    "go-umami": {
      "url": "https://analytics.example.com/mcp",
      "headers": {
        "Authorization": "Bearer umk_你的只读API密钥"
      }
    }
  }
}
```

内置只读运营分析能力（勾选 `analytics:read` 即可解锁全部 10 个只读运营工具及精简站点目录；支持创建密钥时可选限定指定 `website_ids`，平台管理员亦可显式勾选 `admin:analytics:read` 执行跨租户全平台只读巡检）：
- **10 个运营分析工具**：`list_websites`、`compare_websites_summary`（多站横向排行与环比增幅）、`get_operations_brief`（单站一键运营体检：环比 KPI、异常波动日、核心维度排行、时间线标注与体验健康度）、`get_dimension_breakdown`、`get_realtime_traffic`、`get_lifetime_totals`、`get_campaign_links`（短链与像素投放表现）、`get_event_data`、`analyze_conversion`（`goals` / `funnel` / `attribution` / `retention` / `journey`）、`get_experience_health`（前端报错与 Core Web Vitals）。
- **3 个内置运营复盘 Prompts**：`ops_weekly_report`（周期运营复盘）、`ops_anomaly_diagnosis`（异常波动根因诊断）、`ops_campaign_review`（推广活动与渠道 ROI 复盘）。

---

## 环境变量配置

部署期配置通过环境变量加载（解析逻辑见 [shared/infrastructure/config/config.go](./shared/infrastructure/config/config.go)）。运营期动态策略（注册开关、单站点每分钟采集限流、默认数据保留天数、站点名称/Logo/底部文案）可在控制台 **系统设置** 中实时修改，15 秒内免重启生效。

### 必需环境变量

精简模板见 [.env.example](./.env.example)。生产启动仅需以下变量（使用 [docker-compose.yml](./docker-compose.yml) 时，`DATABASE_URL` 会由 `POSTGRES_PASSWORD` 自动拼装）：

| 变量名 | 何时必需 | 说明 |
| --- | --- | --- |
| `DATABASE_URL` | 始终必填（直跑镜像/二进制） | 主库 PostgreSQL 18 / TimescaleDB 连接串（Compose 模式下由 `POSTGRES_PASSWORD` 自动生成） |
| `INGEST_SALT` | `prod` 模式必填 | 隐私会话散列高熵盐值（生产模式拒绝默认值与占位符） |
| `FIELD_ENCRYPTION_KEY` | `prod` 模式必填 | TOTP 密钥与外部 SSO 凭据加密主密钥（至少 16 位；生产模式拒绝默认值与占位符） |
| `BOOTSTRAP_ADMIN_USERNAME` | 空库首次启动 | 首任管理员用户名（幂等初始化，不覆盖已有账号） |
| `BOOTSTRAP_ADMIN_PASSWORD` | 空库首次启动 | 首任管理员初始口令（管理员创建完成后可移除） |

### 可选环境变量（按需启用）

完整可复制清单见 [.env.optional.example](./.env.optional.example)。以下变量均有安全默认值或默认关闭；使用 Docker Compose 时，按需复制对应行到 `.env` 即可自动注入生效。

<details>
<summary>展开查看全部可选环境变量（按场景分类）</summary>

#### 1. 基础运行与端口

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `APP_ENV` | `prod` | 运行模式：`prod`（强校验密钥并禁用演示种子）或 `dev`（本地联调） |
| `LISTEN_ADDR` | `:8080` | 宿主机直跑二进制时的监听地址（容器内固定 `:8080`） |
| `INGEST_WAL_PATH` | `./data/lane1.wal` | 主事件 WAL 路径（容器内默认 `/data/lane1.wal`）。每个实例使用独立持久卷或路径，运行时请勿删除同目录的 `.lock` 文件。 |
| `INGEST_WAL_SYNC_ON_APPEND` | `false` | 启用后，主事件每批写入均在返回成功前执行一次磁盘同步。可降低掉电风险，代价是增加请求延迟。默认使用系统缓冲写入。 |
| `SPOOL_DIR` | 空 | Vitals、前端错误及短链队列默认使用内存。设置独占的持久目录（容器可用 `/data/spool`）后，每路以本地事务同步写入独立文件。重启时重试未确认记录。请限制目录权限，预留峰值磁盘空间，同步写入会增加延迟。 |
| `VITALS_SPOOL_CAPACITY`、`TELEMETRY_SPOOL_CAPACITY`、`LINK_HITS_SPOOL_CAPACITY` | 各 `4096` | 各队列容量为 1～65536 条。缩容会保留旧积压，满载时短链仍跳转并累计丢弃数。 |
| `METRICS_BEARER_TOKEN` | 空 | Prometheus 专用随机令牌，至少 32 字节。未配置或不足时拒绝抓取。 |
| `UMAMI_COMPAT_API_ENABLED` | `true` | 是否开启只读 `/api/websites/*` Umami 生态兼容接口 |
| `MCP_ENABLED` | `true` | 是否开启面向 AI Agent 的只读无状态 MCP 入口（`POST /mcp`） |
| `MCP_RATE_LIMIT_PER_MIN` | `60` | `/mcp` 端点单 API Key 每分钟请求限流上限（`10`..`600`） |
| `UMAMI_PORT` | `8080` | Docker Compose 宿主机端口映射 |

#### 2. 数据库调优与只读副本

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `DATABASE_REPLICA_URL` | *（空）* | 可选 PostgreSQL 只读副本连接串，用于分流分析读查询 |
| `POSTGRES_USER` / `POSTGRES_DB` / `POSTGRES_PORT` | `umami` / `umami` / `5432` | Docker Compose 中 PostgreSQL 容器参数 |
| `PG_SHARED_BUFFERS` / `PG_EFFECTIVE_CACHE_SIZE` | `1GB` / `3GB` | Docker Compose 中 PostgreSQL 内存调优参数 |

#### 3. Redis 共享缓存与分布式限流

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `REDIS_URL` | *（空）* | 可选 Redis/DragonflyDB 连接串（`redis://host:6379/0`），留空自动回落本地内存模式 |
| `REDIS_KEY_PREFIX` | `umami` | Redis 键名前缀 |
| `REDIS_PORT` / `REDIS_MAXMEMORY` | `6379` / `256mb` | Docker Compose 中 Redis 容器参数 |

#### 4. 反向代理、CDN 真实 IP 与跨域

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `TRUSTED_PROXY_CIDRS` | 环回 + RFC1918 / Docker 网段 | 可信代理网段；公网直连无反代部署请设为 `none` |
| `TRUSTED_CLIENT_IP_HEADER` | *（空）* | 可信 CDN/WAF 透传真实客户端 IP 请求头（如阿里云 ESA 填 `True-Client-IP`，Cloudflare 填 `CF-Connecting-IP`） |
| `CORS_ALLOWED_ORIGINS` | *（空）* | 管理端 `/v1/*` 逗号分隔跨域允许源（公开采集 `/api/send` 已默认允许跨站） |

#### 5. IP 地理归属地

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `IP_LOCATION_URL` | `https://v1.tqq.me/v1/ipLocation` | 可选 IP 归属地查询接口；设为 `off` 或 `disabled` 可完全关闭外联 |
| `IP_LOCATION_TIMEOUT_MS` | `1200` | IP 归属地 HTTP 查询超时时间（毫秒，`100`..`10000`） |

#### 6. OIDC / OAuth 2.0 单点登录（默认关闭）

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `BOOTSTRAP_ADMIN_EMAIL` | *（空）* | 可选首任管理员已验证邮箱，便于首次 SSO 登录按邮箱自动认领本地管理员账号 |
| `TQQ_SSO_ENABLED` | `false` | 是否启用 OpenID Connect / OAuth 2.0 单点登录（PKCE `S256` + Back-Channel Logout 1.0） |
| `TQQ_SSO_DISPLAY_NAME` | `青桔通行证` | 登录页与账号绑定界面展示的 SSO 名称 |
| `TQQ_SSO_ISSUER` | `https://accounts.tqq.me` | OIDC Issuer 基础地址（兼容任意标准 OIDC 提供方） |
| `TQQ_SSO_CLIENT_ID` | *（空）* | OIDC Client ID |
| `TQQ_SSO_CLIENT_SECRET` | *（空）* | 可选 OIDC Client Secret（公开 PKCE 客户端留空即可） |
| `TQQ_SSO_REDIRECT_URI` | *（空）* | 固定 OIDC 回调地址，须与上游白名单完全一致 |
| `TQQ_SSO_SCOPES` | `openid profile email offline_access` | 空格分隔的 OIDC Scope 列表 |
| `TQQ_SSO_LOCAL_LOGIN_ENABLED` | `true` | 启用 SSO 时是否保留本地账号口令登录 |
| `TQQ_SSO_AUTO_PROVISION` | `true` | 首次通过 SSO 登录时是否自动创建本地账号 |
| `TQQ_SSO_ADMIN_EMAILS` | *（空）* | 逗号分隔的已验证邮箱清单，匹配时授予管理员权限 |
| `TQQ_SSO_ADMIN_SUBJECTS` | *（空）* | 逗号分隔的 OIDC `sub` 清单，匹配时授予管理员权限 |

#### 7. 仅本地开发与离线迁移使用

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `BOOTSTRAP_DEMO_SEED` | `false` | 空库初始化时写入演示站点与样本事件（仅 `APP_ENV=dev` 生效，`prod` 模式下忽略） |
| `SOURCE_DATABASE_URL` / `SOURCE_SQL_FILE` / `TARGET_DATABASE_URL` | *（空）* | 仅 `umami-migrate` 迁移 CLI 读取，主服务不读取 |

</details>

---

## 从原版 Umami v2 / v3 迁移历史数据

仓库内置独立迁移 CLI（`cmd/migrate-umami`），通过运行时动态探测表与列兼容原版 Umami v2.0 至 v3.5+ 结构演进（涵盖 `session.subdivision1` 与 `session.region`、`website.share_id` 与 v3.5+ `public.share`、`event_data` JSONB 折叠以及 v3 资产 `team`、`link`、`pixel`、`segment`、`board`）。

### 支持的数据源

1. **在线源库（`--source-dsn`）**：支持 PostgreSQL 与 MySQL / MariaDB（兼容 Prisma `mysql://` 连接串与 Go MySQL DSN）。
2. **离线备份文件（`--source-sql`）**：
   - `pg_dump` 纯文本 SQL（`COPY` / `INSERT`），支持 `.sql` 与 `.sql.gz`
   - `pg_dump -Fc` 自定义二进制归档（`PGDMP`），支持裸 `.dump` 及外层 gzip 的 `.sql.gz`（经 `pg_restore` 透明流式解包）
   - `mysqldump` 多元组 `INSERT` 备份，支持 `.sql` 与 `.sql.gz`

### 本地二进制执行

```bash
make build-migrate-cli

# 1. 先执行只读干跑预检（不向目标库写入任何数据）
./bin/umami-migrate \
  --source-sql "/path/to/umami_backup.sql.gz" \
  --target-dsn "postgres://umami:password@localhost:5432/umami?sslmode=disable" \
  --dry-run

# 2. 执行全量迁移（启用断点续传、自动重建精确 Rollup 汇总并按站点对账）
./bin/umami-migrate \
  --source-sql "/path/to/umami_backup.sql.gz" \
  --target-dsn "postgres://umami:password@localhost:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai" \
  --merge-users=true \
  --batch-size 5000 \
  --checkpoint-file "./data/migrate.checkpoint.json" \
  --verify=true
```

直接连接在线 PostgreSQL 或 MySQL 源库迁移时，将 `--source-sql` 替换为 `--source-dsn` 即可：

```bash
./bin/umami-migrate \
  --source-dsn "mysql://umami:password@legacy-host:3306/umami" \
  --target-dsn "postgres://umami:password@localhost:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai" \
  --verify=true
```

### Docker Compose Profile 执行

```bash
docker compose --profile migrate run --rm migrate \
  --source-dsn "postgres://umami:password@legacy-host:5432/umami?sslmode=disable" \
  --target-dsn "postgres://umami:umami_change_me@timescaledb:5432/umami?sslmode=disable" \
  --default-tz "Asia/Shanghai" \
  --verify=true
```

> **口令与重名账号策略**：原版 Umami 使用 `bcrypt` 口令散列，Umami Go 强制采用 `Argon2id`。新迁入的历史用户将写入由 `--temp-password` 派生的临时 Argon2id 口令（未指定时自动生成不可猜随机占位散列），切流后应引导用户重设口令。默认 `--merge-users=true` 下，目标库已存在的重名账号（例如 `admin`）会自动复用目标用户 ID，完整保留其现有口令与单点登录绑定。

---

## 目录结构

```text
.
├── api/                    # OpenAPI 接口契约定义
├── apps/web/               # React 19 + Vite 8 + HeroUI v3 控制台 SPA 与 E2E 冒烟测试
├── bench/                  # PostgreSQL 18 精确 UV 与负载验证 PoC
├── cmd/
│   ├── server/             # 单二进制服务端入口（umami-server）
│   ├── migrate-umami/      # Umami v2/v3 在线与离线 SQL/PGDMP 迁移 CLI（umami-migrate）
│   └── fx/                 # 模块总装、HTTP 生命周期与跨座窄口适配器
├── deploy/postgres/        # TimescaleDB 初始化 SQL
├── internal/               # 五域（iam、workspace、ingest、analytics、platform）十九座业务模块
├── packages/tracker/       # 零依赖 script.js 采集脚本（gzip <= 2.2 KB）
├── shared/                 # 公共配置、数据库事务守卫、缓存、鉴权与错误类型
└── tests/golden/           # PostgreSQL 18 集成测试与全时区精确 UV 黄金测试
```

---

## 开源许可

本项目（[GitHub: PearsSauce/go-umami](https://github.com/PearsSauce/go-umami) · [CNB 国内仓库: nsuuu/go-umami](https://cnb.cool/nsuuu/go-umami)）基于 [MIT License](./LICENSE) 协议开源。

- 功能设计与兼容接口对标 [Umami](https://github.com/umami-software/umami)（MIT 许可）。
- 各第三方依赖遵循其各自原有许可协议。其中 `apps/web` 中引用的 `@heroui-pro/react` 属于商业组件包，受 HeroUI Pro 商业许可约束，安装需具备有效的 HeroUI Pro 授权。
