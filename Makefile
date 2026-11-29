SHELL := /bin/bash
COMPOSE := docker compose
BACKEND := backend
WEB := web

.PHONY: help up down logs gitea migrate seed build-web dev-web dev run smoke test test-integration build verify

help:
	@echo "make up              启动 PostgreSQL + RustFS"
	@echo "make gitea           启动本地 Gitea 测试源并推送样例 dist"
	@echo "make seed            迁移并写入开发样例（需先 make up）"
	@echo "make dev             一键：up + seed + 构建 Web + 前台启动服务"
	@echo "make run             启动雅集主站 + 独立预览站（需先 up/seed/构建）"
	@echo "make dev-web         仅启动 Vite 开发服务器（代理到 8088）"
	@echo "make smoke           对运行中的实例跑 HTTP+MCP 全链路"
	@echo "make test-integration 用专用 yaji_test 库与 yaji-test bucket 跑集成测试"
	@echo "make verify          格式/静态检查/构建 + Go 单测 + Web 测试与构建"

up:
	$(COMPOSE) up -d
	@echo "等待 PostgreSQL 健康..."
	@for i in $$(seq 1 60); do $(COMPOSE) exec -T postgres pg_isready -U yaji -d yaji >/dev/null 2>&1 && break; sleep 1; done
	@echo "等待 RustFS..."
	@for i in $$(seq 1 60); do code=$$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:59000/ 2>/dev/null || true); if [ -n "$$code" ] && [ "$$code" != "000" ]; then break; fi; sleep 1; done
	@echo "基础设施已启动：PostgreSQL 127.0.0.1:55432，RustFS 127.0.0.1:59000"

gitea:
	docker rm -f yaji-gitea >/dev/null 2>&1 || true
	$(COMPOSE) --profile gitea up -d gitea
	bash scripts/setup-gitea.sh

down:
	$(COMPOSE) --profile gitea down

logs:
	$(COMPOSE) logs -f --tail=100

seed:
	cd $(BACKEND) && go run ./cmd/yaji-seed

build-web:
	cd $(WEB) && pnpm build

dev-web:
	cd $(WEB) && pnpm dev --host 127.0.0.1 --port 4173

dev:
	@test -f .env || (cp .env.example .env && echo "已生成开发 .env（生产请替换全部秘密）")
	$(MAKE) up
	$(MAKE) seed
	$(MAKE) build-web
	$(MAKE) run

run:
	cd $(BACKEND) && go run ./cmd/yajid

test-integration:
	bash scripts/test-integration.sh

smoke:
	cd $(BACKEND) && go run ./cmd/yaji-smoke

test:
	cd $(BACKEND) && go test ./...
	cd $(WEB) && pnpm test
	cd $(WEB) && pnpm build

build:
	cd $(BACKEND) && go build ./...
	cd $(WEB) && pnpm build

verify:
	@test -z "$$(cd $(BACKEND) && gofmt -l .)" || (echo "gofmt 未通过；请运行 gofmt -w backend" && exit 1)
	cd $(BACKEND) && go vet ./... && go build ./...
	cd $(BACKEND) && go test ./... -count=1
	cd $(WEB) && pnpm typecheck
	cd $(WEB) && pnpm test
	cd $(WEB) && pnpm build
