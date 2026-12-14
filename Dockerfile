# syntax=docker/dockerfile:1.7
# 生产多阶段构建：遵循 docs/standards/服务端开发规范-1.0.md §10.1–§10.2。
# 1. 前端与双采集脚本锁定 oven/bun:1.4-debian 构建并执行体积与安全单测门禁；
# 2. Go 阶段内置全部四大纯静态构建期自检（ddlcheck/routecheck/proccheck/txcheck）；
# 3. 生产运行镜像零 Bun / 零 Node 依赖，仅携带单二进制 umami-server 与离线迁移工具 umami-migrate。

ARG BUN_IMAGE=oven/bun:1.4-debian
ARG GO_IMAGE=golang:1.27-bookworm

# ---------- Stage 1: 前端 SPA 与双采集脚本构建（Bun + Vite 8） ----------
FROM ${BUN_IMAGE} AS frontend-builder
WORKDIR /src

COPY package.json bun.lock ./
COPY apps/web/package.json ./apps/web/package.json
COPY packages/tracker/package.json ./packages/tracker/package.json
COPY packages/recorder/package.json ./packages/recorder/package.json
RUN bun install --frozen-lockfile

COPY packages ./packages
COPY apps/web ./apps/web

RUN bun run --cwd packages/tracker build \
 && bun run --cwd packages/recorder build \
 && bun run --cwd packages/tracker check:size \
 && bun run --cwd packages/recorder check:size \
 && (cd apps/web && bunx tsc --noEmit) \
 && bun run --cwd apps/web build \
 && bun run --cwd apps/web test

# ---------- Stage 2: Go 静态自检、单测与单二进制编译 ----------
FROM ${GO_IMAGE} AS backend-builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY api ./api
COPY cmd ./cmd
COPY internal ./internal
COPY shared ./shared

# 将 Stage 1 产出的 SPA 与采集脚本注入 embed.FS 静态宿主目录。
RUN mkdir -p internal/platform/webembed/assets/dist internal/platform/webembed/assets/scripts \
 && find internal/platform/webembed/assets/dist -mindepth 1 ! -name '.gitkeep' -delete
COPY --from=frontend-builder /src/apps/web/dist/ ./internal/platform/webembed/assets/dist/
COPY --from=frontend-builder /src/packages/tracker/dist/script.js ./internal/platform/webembed/assets/scripts/script.js
COPY --from=frontend-builder /src/packages/recorder/dist/recorder.js ./internal/platform/webembed/assets/scripts/recorder.js
COPY --from=frontend-builder /src/packages/recorder/dist/recorder-heatmap.js ./internal/platform/webembed/assets/scripts/recorder-heatmap.js

# 构建期强制运行四大静态自检、SELECT * 扫描与领域单测（任一失败中止出包）。
RUN ! grep -rnE 'SELECT[[:space:]]+\*' internal/ shared/ --include='*.go' --include='*.sql' | grep -v '_test\.go' \
 && go vet ./... \
 && go run ./cmd/ddlcheck \
 && go run ./cmd/routecheck \
 && go run ./cmd/proccheck \
 && go run ./cmd/txcheck \
 && go test ./shared/... ./internal/... ./cmd/...

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/umami-server ./cmd/server \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/umami-migrate ./cmd/migrate-umami

# ---------- Stage 3: 最小生产运行镜像（零 Bun / 零 Node） ----------
FROM debian:bookworm-slim AS runtime

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata curl \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 umami \
 && useradd --uid 10001 --gid 10001 --home-dir /data --shell /usr/sbin/nologin umami \
 && mkdir -p /data/blobs \
 && chown -R 10001:10001 /data

COPY --from=backend-builder /out/umami-server /usr/local/bin/umami-server
COPY --from=backend-builder /out/umami-migrate /usr/local/bin/umami-migrate

USER 10001:10001
WORKDIR /data

ENV LISTEN_ADDR=:8080 \
    BLOB_STORE_DIR=/data/blobs \
    INGEST_WAL_PATH=/data/lane1.wal

EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=3s --start-period=15s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/v1/health/drain || exit 1

ENTRYPOINT ["/usr/local/bin/umami-server"]
