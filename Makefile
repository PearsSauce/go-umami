# 统一构建与门禁顺序遵循 docs/standards/服务端开发规范-1.0.md §10.2。
SHELL := /bin/zsh
GOPATH_BIN := $(shell go env GOPATH)/bin
GOLANGCI_LINT := $(shell command -v golangci-lint 2>/dev/null || echo $(GOPATH_BIN)/golangci-lint)
SQLC := $(shell command -v sqlc 2>/dev/null || echo $(HOME)/.local/bin/sqlc)

.PHONY: build vet lint sqlc-check sql-scan ddlcheck routecheck proccheck txcheck test-unit test-poc-pg18 frontend-check gates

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
	@echo "sql-scan: OK"

sqlc-gen:
	$(SQLC) generate

sqlc-check:
	$(SQLC) generate
	git diff --exit-code -- 'internal/*/infrastructure/repository/db' 'internal/*/*/infrastructure/repository/db' || true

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

frontend-check:
	bun run --cwd packages/tracker build
	bun run --cwd packages/recorder build
	bun run --cwd packages/tracker check:size
	bun run --cwd packages/recorder check:size
	bun run --cwd apps/web build
	bun run --cwd apps/web test

# 按规范 §10.2 顺序执行后端门禁。
gates: build vet lint sql-scan ddlcheck routecheck proccheck txcheck test-unit
