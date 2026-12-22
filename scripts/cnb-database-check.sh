#!/bin/sh
# 临时网络只以 Docker 内部别名访问两个实例，不将端口或口令写入发布配置。
set +x
set -eu
unset HEROUI_AUTH_TOKEN CNB_TOKEN
random_hex() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
network=umami-check-$(random_hex | cut -c1-12)
pg=$network-pg
ts=$network-ts
runner=$network-go
cleanup() {
  docker rm -fv "$runner" "$ts" "$pg" >/dev/null 2>&1 || :
  docker network rm "$network" >/dev/null 2>&1 || :
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

docker network create "$network" >/dev/null
POSTGRES_PASSWORD=$(random_hex)
test "${#POSTGRES_PASSWORD}" -eq 64
export POSTGRES_PASSWORD
docker run -d --name "$pg" --network "$network" --network-alias pg \
  -e POSTGRES_PASSWORD -e POSTGRES_DB=umami_ci postgres:18-bookworm >/dev/null
docker run -d --name "$ts" --network "$network" --network-alias ts \
  -e POSTGRES_PASSWORD -e POSTGRES_DB=umami_ci -e TIMESCALEDB_TELEMETRY=off \
  timescale/timescaledb:2.32.3-pg18 >/dev/null

for db in "$pg" "$ts"; do
  attempt=0
  until docker exec "$db" pg_isready -h 127.0.0.1 -U postgres -d umami_ci >/dev/null 2>&1; do
    attempt=$((attempt+1))
    if [ "$attempt" -ge 60 ] || [ "$(docker inspect --format '{{.State.Running}}' "$db")" != true ]; then
      docker inspect --format 'Database startup failed: status={{.State.Status}} exit={{.State.ExitCode}}' "$db" >&2
      exit 1
    fi
    sleep 2
  done
done
docker exec -i "$ts" psql -X -v ON_ERROR_STOP=1 -U postgres -d umami_ci <deploy/postgres/init-timescaledb.sql

# DinD 不保证能挂载流水线的工作区。仅复制编译和测试输入，不传递 .git、.env 或前端授权信息。
docker run -d --name "$runner" --network "$network" -w /workspace -e GOPROXY=https://goproxy.cn,direct \
  golang:1.27-bookworm sleep 1800 >/dev/null
for src in go.mod go.sum Makefile api bench cmd internal shared tests; do
  docker cp "$src" "$runner:/workspace/$src"
done
export PGPASSWORD="$POSTGRES_PASSWORD"
export DATABASE_URL='postgres://postgres@pg:5432/umami_ci?sslmode=disable'
export TEST_TIMESCALE_DATABASE_URL='postgres://postgres@ts:5432/umami_ci?sslmode=disable'
# 顺序运行，避免其他测试持有的旧快照延迟汇总水位。TimescaleDB 必须显式提供实库。
docker exec -e PGPASSWORD -e DATABASE_URL "$runner" sh -ec '
  go test -p 1 -race -count=1 ./shared/infrastructure/database ./cmd/server ./cmd/migrate-umami ./tests/golden
  make SHELL=/bin/bash test-poc-pg18
'
docker exec -e PGPASSWORD -e TEST_TIMESCALE_DATABASE_URL "$runner" sh -ec '
  DATABASE_URL="$TEST_TIMESCALE_DATABASE_URL" go test -p 1 -race -count=1 ./cmd/server ./shared/infrastructure/database
  make SHELL=/bin/bash test-timescale
'
