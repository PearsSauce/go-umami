# 统一构建与门禁顺序遵循 docs/standards/服务端开发规范-1.0.md §10.2。
SHELL := /bin/zsh
GOPATH_BIN := $(shell go env GOPATH)/bin
GOLANGCI_LINT := $(shell command -v golangci-lint 2>/dev/null || echo $(GOPATH_BIN)/golangci-lint)
SQLC := $(shell command -v sqlc 2>/dev/null || echo $(HOME)/.local/bin/sqlc)

.PHONY: build vet lint sqlc-check sql-scan ddlcheck routecheck proccheck txcheck test-unit test-golden test-timescale test-poc-pg18 test-e2e frontend-check webembed-check build-single-binary build-migrate-cli gates ci

build:
	go build ./...

vet:
	go vet ./...

lint:
	$(GOLANGCI_LINT) run ./...

# 拦截裸 SELECT * 与 fmt.Sprintf 拼接 SQL（规范 §8.3）。
sql-scan:
	@if grep -rnE 'SELECT[[:space:]]+\*' internal/ shared/ --include='*.go' --include='*.sql' | grep -v '_test\.go'; then \
		echo "SQL_SCAN_FAIL: 检测到禁止的 SELECT * 查询"; exit 1; \
	fi
	@if grep -rnE 'fmt\.Sprintf\([^)]*(SELECT|INSERT|UPDATE|DELETE)[[:space:]]' internal/ shared/ --include='*.go' | grep -v '_test\.go'; then \
		echo "SQL_SCAN_FAIL: 检测到禁止的 fmt.Sprintf SQL 拼接"; exit 1; \
	fi
	@echo "sql-scan: OK"

sqlc-gen:
	$(SQLC) generate

sqlc-check:
	$(SQLC) generate
	git diff --exit-code -- 'internal/*/infrastructure/repository/db' 'internal/*/*/infrastructure/repository/db'

ddlcheck:
	go run ./cmd/ddlcheck

routecheck:
	go run ./cmd/routecheck

proccheck:
	go run ./cmd/proccheck

txcheck:
	go run ./cmd/txcheck

test-unit:
	go test -race ./shared/... ./internal/... ./cmd/...

# 在本机或指定 PostgreSQL 18 实例上验证三时区 100% 精确 UV、窗口留存、负向 NULL 与 xmin 热点行。
test-poc-pg18:
	go run ./bench/poc/backend --mode=pg18-verify

webembed-check:
	bun run webembed-check

frontend-check:
	bun run --cwd packages/tracker build
	bun run --cwd packages/tracker check:size
	bun run --cwd packages/tracker test
	bun run --cwd apps/web typecheck
	bun run --cwd apps/web lint
	bun run --cwd apps/web build
	bun run --cwd apps/web test

# 构建前端 SPA 与采集脚本并嵌入 Go 单二进制（运行时零 Bun/Node 依赖，规范 §11.2）。
build-single-binary: frontend-check
	mkdir -p bin internal/platform/webembed/assets/dist internal/platform/webembed/assets/scripts
	find internal/platform/webembed/assets/dist -mindepth 1 ! -name '.gitkeep' -delete
	find internal/platform/webembed/assets/scripts -mindepth 1 ! -name '.gitkeep' -delete
	cp -R apps/web/dist/. internal/platform/webembed/assets/dist/
	cp packages/tracker/dist/script.js internal/platform/webembed/assets/scripts/script.js
	go build -trimpath -ldflags="-s -w" -o bin/umami-server ./cmd/server
	ls -lh bin/umami-server

build-migrate-cli:
	mkdir -p bin
	go build -trimpath -ldflags="-s -w" -o bin/umami-migrate ./cmd/migrate-umami
	ls -lh bin/umami-migrate

test-golden:
	go test -v -race ./tests/golden/...

# 独立入口必须提供专用测试库，避免因跳过实库用例而误判成功。
test-timescale:
	@test -n "$$TEST_TIMESCALE_DATABASE_URL" || { echo "TEST_TIMESCALE_DATABASE_URL is required"; exit 1; }
	go test -v -race -count=1 -run '^TestPhase[0-9]+Timescale' ./tests/golden

# 面向本地运行中的单二进制服务执行真实浏览器端到端冒烟巡检（含深色模式与右侧抽屉定位断言）。
test-e2e:
	bun run --cwd apps/web test:e2e

# 按规范 §10.2 顺序执行后端门禁。
gates: build vet lint sql-scan ddlcheck routecheck proccheck txcheck test-unit

# 全栈 CI 一键验收入口（十二道门禁 + 黄金测试 + 双二进制构建）。
ci: gates sqlc-check test-golden webembed-check build-single-binary build-migrate-cli
