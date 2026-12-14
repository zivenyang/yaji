SHELL := /bin/bash
COMPOSE := docker compose
BACKEND := backend
WEB := web

# P1-15 运维默认路径：make backup 无参可用；restore 默认取 backups/ 下最新目录。
# ENV 可用 ENV=path 覆盖；找不到 .env 时仍要求显式 ENV。
ENV_FILE := $(firstword $(wildcard .env backend/.env yaji.env))
ENV ?= $(if $(ENV_FILE),$(ENV_FILE),.env)
OUT ?=
APPLY ?= 0
EXECUTE ?= 0
ALLOW_PARTIAL ?= 0
SKIP_STORAGE ?= 0
BACKUP_OUT ?= $(if $(strip $(OUT)),$(OUT),$(HOME)/yaji-backups/$(shell date -u +%Y%m%dT%H%M%SZ))
GC_LIMIT ?= $(if $(strip $(LIMIT)),$(LIMIT),200)
OLDER_THAN ?= 24h
BACKUP ?= $(shell ls -1dt $(HOME)/yaji-backups/*/ 2>/dev/null | head -1)

.PHONY: help up down logs gitea migrate seed build-web dev-web dev run smoke test test-integration build verify verify-architecture docker-build docker-up docker-down docker-logs docker-seed docker-smoke ldap-test-up ldap-test-down ldap-acceptance release-build release-verify p4-release-verify p4-gates backup restore intranet-acceptance p1-e2e p1-backfill p1-gc p1-gc-reconcile

help:
	@echo "make up              启动 PostgreSQL + RustFS"
	@echo "make gitea           启动本地 Gitea 测试源并推送样例 dist"
	@echo "make seed            迁移并写入开发样例（需先 make up）"
	@echo "make migrate         执行迁移并输出状态"
	@echo "make p1-backfill     [LEGACY 一次性] 旧库回填；仅升级窗口使用，P1 运行时不调用（APPLY=0/1）"
	@echo "make p1-gc           blob GC（EXECUTE=0 dry-run/1 执行；OLDER_THAN=24h LIMIT=200）"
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
	@echo "make release-build   生成离线发行包（dist/，固定镜像 digest+compose+SHA256SUMS）"
	@echo "make release-verify  复核已生成发行包：PACKAGE=dist/yaji-release-<version>-<arch>"
	@echo "make p4-release-verify  GA 发布静态门禁：compose 渲染/脚本语法/发行包自检"
	@echo "make p4-gates         GA 静态总门禁：make verify + p4-release-verify（不含隔离部署/浏览器）"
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

# LEGACY 一次性工具：仅用于 pre-P1 旧库升级窗口；不进入 yajid 启动/make up/seed/run/verify。
# 旧布局 versions/<verId>/... 只由本工具/registry.MigrateLegacyVersion 处理，运行时无回退。
p1-backfill:
	@echo "LEGACY 一次性工具：pre-P1 存量回填，仅升级窗口使用（不进入正常运行）" >&2
	@case "$(APPLY)" in 0|1) ;; *) echo "APPLY 只能取 0 或 1（当前 '$(APPLY)'）；0=只读 dry-run，1=执行" >&2; exit 2;; esac
	@case "$(ALLOW_PARTIAL)" in 0|1) ;; *) echo "ALLOW_PARTIAL 只能取 0 或 1（当前 '$(ALLOW_PARTIAL)'）" >&2; exit 2;; esac
	@case "$(SKIP_STORAGE)" in 0|1) ;; *) echo "SKIP_STORAGE 只能取 0 或 1（当前 '$(SKIP_STORAGE)'）" >&2; exit 2;; esac
	@if [ -n "$(LIMIT)" ]; then case "$(LIMIT)" in *[!0-9]*|0) echo "LIMIT 必须是正整数（当前 '$(LIMIT)'）" >&2; exit 2;; esac; fi
	@cd $(BACKEND) && go run ./cmd/yaji-backfill-p1 $$( [ "$(APPLY)" = 1 ] && echo -dry-run=false || echo -dry-run ) \
	  $(if $(ALLOW_PARTIAL),$$( [ "$(ALLOW_PARTIAL)" = 1 ] && echo -allow-partial ),) $(if $(SKIP_STORAGE),$$( [ "$(SKIP_STORAGE)" = 1 ] && echo -skip-storage ),) $(if $(LIMIT),-limit $(LIMIT))

# P1-08 可执行 GC / 引用计数对账：默认 dry-run，确认后 EXECUTE=1。
p1-gc:
	@case "$(EXECUTE)" in 0|1) ;; *) echo "EXECUTE 只能取 0 或 1（当前 '$(EXECUTE)'）；0=dry-run，1=真正删除" >&2; exit 2;; esac
	@case "$(GC_LIMIT)" in *[!0-9]*|0) echo "LIMIT 必须是正整数（当前 '$(GC_LIMIT)'）" >&2; exit 2;; esac
	@case "$(OLDER_THAN)" in *[!0-9smhd]*) echo "OLDER_THAN 非法（当前 '$(OLDER_THAN)'，示例 24h/90m）" >&2; exit 2;; esac
	@cd $(BACKEND) && go run ./cmd/yaji-gc-blobs -mode gc $$( [ "$(EXECUTE)" = 1 ] && echo -execute ) \
	  -older-than "$(OLDER_THAN)" -limit "$(GC_LIMIT)"

p1-gc-reconcile:
	@case "$(EXECUTE)" in 0|1) ;; *) echo "EXECUTE 只能取 0 或 1（当前 '$(EXECUTE)'）" >&2; exit 2;; esac
	@cd $(BACKEND) && go run ./cmd/yaji-gc-blobs -mode reconcile $$( [ "$(EXECUTE)" = 1 ] && echo -execute )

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

# P1 架构收敛门禁（task-47）：静态守卫 + 自测负控；YAJI_ARCH_MATRIX=1 时跑隔离入口矩阵。
verify-architecture:
	cd $(BACKEND) && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
	@if [ "$$YAJI_ARCH_MATRIX" = "1" ]; then bash scripts/p1-arch-matrix.sh; fi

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

# P4 GA：复核一个已生成/解包的发行包（SHA256SUMS/白名单/秘密扫描/镜像清单/compose 渲染）。
# 用法：make release-verify PACKAGE=dist/yaji-release-0.2.0-arm64
release-verify:
	@test -n "$(PACKAGE)" || (echo "需要 PACKAGE=<发行包目录>" >&2; exit 2)
	@test -d "$(PACKAGE)" || (echo "发行包目录不存在：$(PACKAGE)" >&2; exit 2)
	bash scripts/release-build.sh --verify-package "$(PACKAGE)"

# P4 GA 发布静态门禁：两个 compose 都可渲染、发行脚本语法正确、release-build 自身可运行。
p4-release-verify:
	@echo "== compose 渲染：开发栈（全部 profile，不启动） =="
	$(COMPOSE) --profile stack --profile gitea --profile ldap-test --profile mirror config --quiet
	@echo "== compose 渲染：发行包（临时无秘密 env，不启动） =="
	@tmp=$$(mktemp); chmod 600 $$tmp; 	printf '%s\n' \
	  'YAJI_DB_PASSWORD=p4-release-verify-db' \
	  'YAJI_S3_ACCESS_KEY=p4-release-verify-access' \
	  'YAJI_S3_SECRET_KEY=p4-release-verify-s3-secret' \
	  'YAJI_SESSION_SECRET=p4-release-verify-session-secret-32bytes' \
	  'YAJI_PUBLIC_ORIGIN=https://verify.invalid' \
	  'YAJI_PREVIEW_BASE_URL=https://preview.verify.invalid' \
	  'YAJI_RELEASE_VERSION=0.0.0-verify' > $$tmp; 	rc=0; $(COMPOSE) --env-file $$tmp -p yaji-release-verify -f deploy/release/docker-compose.yml config --quiet || rc=$$?; 	rm -f $$tmp; exit $$rc
	@echo "== 发行脚本 shell 语法 =="
	@for f in scripts/release-build.sh deploy/release/*.sh; do bash -n "$$f" || exit 1; done
	@echo "== release-build 帮助/参数入口 =="
	@bash scripts/release-build.sh --help >/dev/null
	@echo "p4-release-verify: PASS（静态；隔离部署/升级回滚见 docs/upgrade-deploy.md）"

# P4 GA 静态总门禁。隔离集成/e2e/浏览器/部署演练由 QA 独立执行，不能由本目标替代。
p4-gates:
	$(MAKE) verify
	$(MAKE) p4-release-verify

intranet-acceptance:
	bash scripts/intranet-acceptance.sh

# P1-15 默认路径可用：make backup（ENV 自动取 .env/backend/.env/yaji.env，OUT=~/yaji-backups/<UTC 时间>）
# 需要覆盖时：make backup ENV=yaji.env OUT=/srv/yaji-backup/2026-11-30 [OVERLAY=...]
backup:
	@test -n "$(ENV)" -a -f "$(ENV)" || (echo "找不到 env 文件：请 ENV=<yaji.env>（当前 ENV='$(ENV)'）" >&2; exit 1)
	@case "$(PROJECT)" in *[!A-Za-z0-9_.-]*) echo "PROJECT 非法（当前 '$(PROJECT)'）" >&2; exit 2;; esac
	@test -n "$(BACKUP_OUT)" || (echo "OUT 不能为空" >&2; exit 2)
	@mkdir -p "$(dir $(BACKUP_OUT))" 2>/dev/null || true
	bash scripts/backup.sh --env "$(ENV)" --out "$(BACKUP_OUT)" --compose "$(CURDIR)/docker-compose.yml" $(if $(PROJECT),--project "$(PROJECT)") $(if $(OVERLAY),--overlay "$(OVERLAY)")
	@echo "备份目录：$(BACKUP_OUT)"

# 默认恢复到 ~/yaji-backups/ 下最新备份：make restore ENV=yaji-restore.env PROJECT=yaji-restore
# 显式指定：make restore ENV=... BACKUP=/srv/yaji-backup/... PROJECT=yaji-restore [OVERLAY=...]
restore:
	@test -n "$(ENV)" -a -f "$(ENV)" || (echo "找不到 env 文件：请 ENV=<env>（当前 ENV='$(ENV)'）" >&2; exit 1)
	@test -n "$(BACKUP)" -a -d "$(BACKUP)" || (echo "找不到备份目录：请 BACKUP=<目录>（默认取 ~/yaji-backups/ 最新；当前 BACKUP='$(BACKUP)'）" >&2; exit 1)
	@test -n "$(PROJECT)" || (echo "需要 PROJECT=<新项目名>" >&2; exit 1)
	@case "$(PROJECT)" in yaji|*[!A-Za-z0-9_.-]*) echo "PROJECT 非法（当前 '$(PROJECT)'）：必须是新项目名（不能是 yaji，不能含路径/空格）" >&2; exit 2;; esac
	bash scripts/restore.sh --env "$(ENV)" --backup "$(BACKUP)" --project "$(PROJECT)" --compose "$(CURDIR)/docker-compose.yml" $(if $(OVERLAY),--overlay "$(OVERLAY)")

verify:
	python3 scripts/agent-client-e2e/test_agent_kit.py
	@cd $(BACKEND) && out=$$(gofmt -l . | grep -v '^vendor/' || true); test -z "$$out" || (echo "gofmt 未通过：\n$$out"; exit 1)
	cd $(BACKEND) && go vet ./... && go build ./...
	cd $(BACKEND) && env -u YAJI_TEST_DATABASE_URL -u YAJI_TEST_S3_ENDPOINT -u YAJI_TEST_S3_BUCKET \
		-u YAJI_TEST_S3_ACCESS_KEY -u YAJI_TEST_S3_SECRET_KEY -u YAJI_TEST_ISOLATION -u YAJI_TEST_ISOLATED_RUN_ID \
		YAJI_DISABLE_INTEGRATION=1 go test ./... -count=1 -short
	cd $(BACKEND) && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
	cd $(WEB) && pnpm typecheck
	cd $(WEB) && pnpm test
	cd $(WEB) && pnpm build
