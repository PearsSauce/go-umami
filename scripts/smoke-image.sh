#!/bin/sh
# 对待发布的本地镜像执行真实启动检查。网络不映射宿主机端口，测试完成即删除。
set -eu
image=${1:?expected local image}
platform=${2:-}
random_hex() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
name=umami-smoke-$(random_hex | cut -c1-12)
db=$name-pg
cleanup() {
  docker rm -fv "$name" "$db" >/dev/null 2>&1 || :
  docker network rm "$name" >/dev/null 2>&1 || :
}
trap cleanup EXIT
trap 'exit 1' INT TERM
docker network create "$name" >/dev/null
export POSTGRES_PASSWORD="$(random_hex)"
docker run -d --name "$db" --network "$name" -e POSTGRES_PASSWORD -e POSTGRES_DB=umami postgres:18-bookworm >/dev/null
attempt=0
until docker exec "$db" pg_isready -h 127.0.0.1 -U postgres -d umami >/dev/null; do
  attempt=$((attempt+1))
  [ "$attempt" -lt 45 ] || { echo 'PostgreSQL startup timed out' >&2; exit 1; }
  sleep 2
done
export DATABASE_URL="postgres://postgres:$POSTGRES_PASSWORD@$db:5432/umami?sslmode=disable"
export FIELD_ENCRYPTION_KEY="$(random_hex)"
export INGEST_SALT="$(random_hex)"
set --
if [ -n "$platform" ]; then set -- --platform "$platform"; fi
docker run -d "$@" --name "$name" --network "$name" -e DATABASE_URL -e FIELD_ENCRYPTION_KEY -e INGEST_SALT \
  -e SPOOL_DIR=/data/spool -e INGEST_WAL_SYNC_ON_APPEND=true "$image" >/dev/null
attempt=0
until docker exec "$name" curl --connect-timeout 2 --max-time 4 -fsS http://127.0.0.1:8080/v1/health/drain >/dev/null 2>&1; do
  attempt=$((attempt+1))
  if [ "$attempt" -ge 60 ] || [ "$(docker inspect --format '{{.State.Running}}' "$name")" != true ]; then
    docker inspect --format 'Startup failed: status={{.State.Status}} exit={{.State.ExitCode}}' "$name" >&2
    exit 1
  fi
  sleep 2
done
docker exec "$name" curl -fsS http://127.0.0.1:8080/script.js >/dev/null
echo "smoke-image: $image ready"
