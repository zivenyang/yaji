SHELL := /bin/bash
COMPOSE := docker compose
BACKEND := backend
WEB := web

# P1-15 运维默认路径：make backup 无参可用；restore 默认取 backups/ 下最新目录。
# ENV 可用 ENV=path 覆盖；找不到 .env 时仍要求显式 ENV。
ENV_FILE := $(firstword $(wildcard .env backend/.env yaji.env))
ENV ?= $(if $(ENV_FILE),$(ENV_FILE),.env)
BACKUP_OUT ?= $(HOME)/yaji-backups/$(shell date -u +%Y%m%dT%H%M%SZ)
BACKUP ?= $(shell ls -1dt $(HOME)/yaji-backups/*/ 2>/dev/null | head -1)

.PHONY: help up down logs gitea migrate seed build-web dev-web dev run smoke test test-integration build verify docker-build docker-up docker-down docker-logs docker-seed docker-smoke ldap-test-up ldap-test-down ldap-acceptance release-build backup restore intranet-acceptance p1-e2e p1-backfill p1-gc p1-gc-reconcile

help:
	@echo "make up              启动 PostgreSQL + RustFS"
	@echo "make gitea           启动本地 Gitea 测试源并推送样例 dist"
	@echo "make seed            迁移并写入开发样例（需先 make up）"
	@echo "make migrate         执行迁移并输出状态"
	@echo "make p1-backfill     P1 存量回填（默认 dry-run；APPLY=1 执行；ALLOW_PARTIAL=1 允许 -limit 截断）"
	@echo "make p1-gc           blob GC dry-run（EXECUTE=1 执行；OLDER_THAN=24h LIMIT=200）"
	@echo "make p1-gc-reconcile 引用计数对账 dry-run（EXECUTE=1 重算写入）"
	@echo "make p1-e2e          P1 HTTP+MCP 全链路验收（YAJI_E2E_STRICT=1 严格）"
	@echo "make dev             一键：up + seed + 构建 Web + 前台启动服务"
	@echo "make run             启动雅集主站 + 独立预览站（需先 up/seed/构建）"
	@echo "make dev-web         仅启动 Vite 开发服务器（代理到 8088）"
	@echo "make smoke           对运行中的实例跑 HTTP+MCP 全链路"
	@echo "make test-integration 用专用 yaji_test 库与 yaji-test bucket 跑集成测试"
	@echo "make verify          格式/静态检查/构建 + Go 单测 + Web 测试与构建"
	@echo "make docker-build    构建后端/前端容器镜像（profile stack）"
	@echo "make docker-up       启动容器栈并等待健康：Web http://localhost:18080，预览 http://127.0.0.1:18081"
	@echo "make docker-down     停止容器栈（保留数据卷）"
	@echo "make docker-seed     在容器内幂等写入开发样例"
	@echo "make docker-logs     跟踪容器栈日志"
	@echo "make docker-smoke    对容器栈跑 HTTP/MCP/预览验收（失败非零）"
	@echo "make ldap-test-up    启动独立 Mock LDAP 验收栈（yaji-ldaptest，端口 18180）"
	@echo "make ldap-acceptance 对 Mock LDAP 栈跑登录/绑定/OAuth 验收（PASS/FAIL）"
	@echo "make ldap-test-down  清理 Mock LDAP 验收栈（仅该项目容器与卷）"
	@echo "make release-build   生成离线发行包（dist/，固定镜像+compose+校验和）"
	@echo "make intranet-acceptance 用发行包在隔离网络冷启动并跑内网全链路验收"
	@echo "make backup         短暂停写备份 PostgreSQL+RustFS（默认 ENV=.env OUT=~/yaji-backups/<UTC 时间>）"
	@echo "make restore        恢复到空实例（默认 ENV=.env BACKUP=~/yaji-backups/ 最新目录；需 PROJECT=...）"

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

migrate:
	@cd $(BACKEND) && go run ./cmd/yaji-admin status

# P1 回填：slug/default/latest/法务与旧对象迁移；默认 dry-run，确认后传 APPLY=1。
p1-backfill:
	@cd $(BACKEND) && go run ./cmd/yaji-backfill-p1 $(if $(APPLY),-dry-run=false,-dry-run) $(if $(ALLOW_PARTIAL),-allow-partial)

# P1-08 可执行 GC / 引用计数对账：默认 dry-run，确认后 EXECUTE=1。
p1-gc:
	@cd $(BACKEND) && go run ./cmd/yaji-gc-blobs -mode gc $(if $(EXECUTE),-execute) \
	  -older-than "$${OLDER_THAN:-24h}" -limit "$${LIMIT:-200}"

p1-gc-reconcile:
	@cd $(BACKEND) && go run ./cmd/yaji-gc-blobs -mode reconcile $(if $(EXECUTE),-execute)

# P1 全链路 e2e（HTTP+MCP）；需先 make up/migrate/seed 并运行实例。
p1-e2e:
	YAJI_E2E_STRICT=$${YAJI_E2E_STRICT:-0} bash scripts/p1-e2e.sh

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

# ---------- 容器化部署（profile stack，默认不启动，不影响 make up/dev） ----------

docker-build:
	$(COMPOSE) --profile stack build
	@echo "镜像构建完成：yaji-app:local、yaji-frontend:local"

docker-up:
	$(COMPOSE) --profile stack up -d --build
	@bash scripts/docker-wait.sh
	@echo "雅集容器栈已启动"
	@echo "  Web + API + OAuth + MCP : http://localhost:18080"
	@echo "  独立预览站              : http://127.0.0.1:18081"
	@echo "  app 调试直连（仅本机）  : http://127.0.0.1:18088"
	@echo "  开发账号 linjian / mingjing / admin，密码取 YAJI_DEV_PASSWORD（默认 yaji-dev-only，仅本地开发）"

docker-down:
	$(COMPOSE) --profile stack down
	@echo "容器已停止，数据卷保留。删除本地数据：docker compose --profile stack down -v（不可恢复）"

docker-logs:
	$(COMPOSE) --profile stack logs -f --tail=100

docker-seed:
	$(COMPOSE) --profile stack up -d --build --wait --wait-timeout 120 app
	$(COMPOSE) --profile stack run --rm seed

docker-smoke:
	bash scripts/docker-smoke.sh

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

ldap-test-up:
	bash scripts/ldap-test-up.sh

ldap-test-down:
	bash scripts/ldap-test-down.sh

ldap-acceptance:
	python3 scripts/ldap-acceptance.py

release-build:
	bash scripts/release-build.sh

intranet-acceptance:
	bash scripts/intranet-acceptance.sh

# P1-15 默认路径可用：make backup（ENV 自动取 .env/backend/.env/yaji.env，OUT=~/yaji-backups/<UTC 时间>）
# 需要覆盖时：make backup ENV=yaji.env OUT=/srv/yaji-backup/2026-11-30 [OVERLAY=...]
backup:
	@test -n "$(ENV)" -a -f "$(ENV)" || (echo "找不到 env 文件：请 ENV=<yaji.env>（当前 ENV='$(ENV)'）" >&2; exit 1)
	@mkdir -p "$(dir $(BACKUP_OUT))" 2>/dev/null || true
	bash scripts/backup.sh --env "$(ENV)" --out "$(BACKUP_OUT)" --compose "$(CURDIR)/docker-compose.yml" $(if $(OVERLAY),--overlay "$(OVERLAY)")
	@echo "备份目录：$(BACKUP_OUT)"

# 默认恢复到 ~/yaji-backups/ 下最新备份：make restore ENV=yaji-restore.env PROJECT=yaji-restore
# 显式指定：make restore ENV=... BACKUP=/srv/yaji-backup/... PROJECT=yaji-restore [OVERLAY=...]
restore:
	@test -n "$(ENV)" -a -f "$(ENV)" || (echo "找不到 env 文件：请 ENV=<env>（当前 ENV='$(ENV)'）" >&2; exit 1)
	@test -n "$(BACKUP)" -a -d "$(BACKUP)" || (echo "找不到备份目录：请 BACKUP=<目录>（默认取 ~/yaji-backups/ 最新；当前 BACKUP='$(BACKUP)'）" >&2; exit 1)
	@test -n "$(PROJECT)" || (echo "需要 PROJECT=<新项目名>" >&2; exit 1)
	bash scripts/restore.sh --env "$(ENV)" --backup "$(BACKUP)" --project "$(PROJECT)" --compose "$(CURDIR)/docker-compose.yml" $(if $(OVERLAY),--overlay "$(OVERLAY)")

verify:
	@cd $(BACKEND) && out=$$(gofmt -l . | grep -v '^vendor/' || true); test -z "$$out" || (echo "gofmt 未通过：\n$$out"; exit 1)
	cd $(BACKEND) && go vet ./... && go build ./...
	cd $(BACKEND) && go test ./... -count=1
	cd $(WEB) && pnpm typecheck
	cd $(WEB) && pnpm test
	cd $(WEB) && pnpm build
