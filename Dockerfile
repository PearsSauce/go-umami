# syntax=docker/dockerfile:1.7
# 生产两阶段构建：直接内嵌仓库中已构建同步的前端产物（internal/platform/webembed/assets），跳过容器内前端构建。
# 1. Go 阶段校验内嵌前端产物存在性并编译静态 Linux 单二进制 umami-server 与离线迁移工具 umami-migrate；
# 2. 生产运行镜像零 Bun / 零 Node 依赖，以非 root 用户运行。

ARG GO_IMAGE=golang:1.27-bookworm
ARG GOPROXY=https://proxy.golang.org,direct

# ---------- Stage 1: Go 单二进制与迁移 CLI 编译 ----------
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS backend-builder
WORKDIR /src

ARG TARGETOS=linux
ARG TARGETARCH
ARG GOPROXY
ENV GOPROXY=${GOPROXY}

COPY go.mod go.sum ./
RUN go mod download

COPY api ./api
COPY cmd ./cmd
COPY internal ./internal
COPY shared ./shared

# 校验预构建的前端 SPA 与采集脚本已同步至 embed.FS 目录。
RUN test -f internal/platform/webembed/assets/dist/index.html \
 && test -f internal/platform/webembed/assets/scripts/script.js

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/umami-server ./cmd/server \
 && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/umami-migrate ./cmd/migrate-umami

# ---------- Stage 2: 最小生产运行镜像（零 Bun / 零 Node） ----------
FROM debian:bookworm-slim AS runtime

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata curl \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 umami \
 && useradd --uid 10001 --gid 10001 --home-dir /data --shell /usr/sbin/nologin umami \
 && mkdir -p /data \
 && chown -R 10001:10001 /data

COPY --from=backend-builder /out/umami-server /usr/local/bin/umami-server
COPY --from=backend-builder /out/umami-migrate /usr/local/bin/umami-migrate

USER 10001:10001
WORKDIR /data

ENV LISTEN_ADDR=:8080 \
    INGEST_WAL_PATH=/data/lane1.wal

EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=3s --start-period=15s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/v1/health/drain || exit 1

ENTRYPOINT ["/usr/local/bin/umami-server"]
