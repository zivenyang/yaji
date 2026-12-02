# 复评整改证据（backend-platform，task-11）

**范围：** 独立复评 REJECT 的 P0-02（public 安全配置）、P1-02（healthz 就绪/worker）、P1-08（OAuth/MCP 认证授权与限流）、继承条件 P0（Git 导入符号链接根逃逸）。
**基线：** 分支 `p4-ga`；候选 = 工作树未提交改动（HEAD 见 `public-startup.log: candidate_sha`，dirty 文件见 `candidate-changes.txt`）。**本目录不含任何 secret/Cookie/Bearer/密码/私钥**（合成随机凭据只在进程环境与临时目录使用，已销毁）。

## 1. 代码改动（均在 task-11 写边界 + lead 授权的 storage）

| 发现 | 改动 | 测试/证据 |
|---|---|---|
| P0-02 public 配置 | `internal/config`：`YAJI_DATABASE_URL` 优先 + `YAJI_DB_SSLMODE`/`YAJI_DB_SSLROOTCERT` 合并与校验；public 只接受 require/verify-ca/verify-full（verify 必须有 CA），空/prefer/allow/disable 拒启；intranet 保持 disable 可启动 | `TestPublicDatabaseTLS`、本目录 `run-public-tls-startup.sh` 真实 TLS 启动 |
| P1-02 healthz | 默认 `/healthz` 兼容；新增 `?mode=live`（liveness 恒 200）与 `?mode=ready`（仅 status=ok 为 200，degraded→503）；S3 `bucket.ok`(HeadBucket 只读) 与 `probeKey.ok` 分离；worker 有界首轮 grace + stale 阈值（idle 不再无限 ok） | `TestHealthzReadinessAndLiveness`、`TestHealthStorageDistinguishesBucketAndKey`、`TestAnalyticsHealthStatus`、`internal/storage` BucketHealth |
| P1-08 MCP | MCP 只接受 Bearer（`api.MCPAuthenticator`+`auth.ResolveBearer`，Cookie 会话/角色不得进入）；admin 工具 scope+role 双条件 | `TestMCPAuthenticatorRejectsCookieAndMissing`、`TestMCPAdminToolRequiresRoleAndScope` |
| P1-08 OAuth | 授权页/同意只接受浏览器 Cookie 会话；grant = 请求 scope ∩ 客户端注册 scope ∩ 会话可授予 scope；token/refresh 再次与注册 scope 交集；注册/授权登录/token 兑换入口限流（`YAJI_RATE_LIMIT_OAUTH_PER_MIN` 默认 60/min/IP） | `TestIntersectRequestedScopes`、`TestOAuthEntryRateLimit`、`TestResolveCookieSessionIgnoresBearer` |
| Git 导入条件 P0 | subdir 词法检查后追加 EvalSymlinks 真实路径校验：中间/根符号链接越出仓库根一律拒绝（`invalid_subdir`/`symlink_unsupported`），不读取仓库外文件 | `TestImportSubdirSymlinkEscape`（t.TempDir 合成文件，正/负控） |

## 2. 实际命令与退出码

见 `test-command-log.txt`（运行时间/命令/退出码）。摘要：
- `cd backend && go build ./...` → exit 0
- `go vet ./...` → exit 0
- `go test ./internal/config ./internal/api ./internal/httpx ./internal/architecture ./internal/contracttest ./internal/auth ./internal/oauth ./internal/mcp ./internal/gitimport ./internal/storage -count=1` → exit 0
- `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` → exit 0
- `gofmt -l`（排除 vendor）→ 空
- 全量 `go test ./... -short`（make verify 同款环境）→ 见 `full-short-tests.log` 与退出码

## 3. public + TLS DB 真实启动（P0-02 直接证据）

`run-public-tls-startup.sh`（可重跑；隔离随机项目/端口/卷，结束自动清理；不触碰 `yaji` 项目/容器/卷/端口）：
1. 生成自签 CA + 服务端证书（SAN `IP:127.0.0.1`）。
2. `postgres:16-alpine` 以 `ssl=on` + 上述证书启动（独立随机端口/卷）。
3. `rustfs/rustfs:latest` 独立随机端口/卷/随机凭据。
4. 构建并启动候选 `yajid`，env：`YAJI_MODE=public`、HTTPS 双 origin、`YAJI_COOKIE_SECURE=true`、强随机 session secret、`sslmode=verify-full&sslrootcert=<CA>`；**未设置** `YAJI_ALLOW_INSECURE_PUBLIC_HTTP`。
   - 结果：`PUBLIC_TLS_STARTUP=PASS`；`/healthz` = `status=ok`，`dependencies.database.ok=true`，S3 bucket/probeKey ok，migrations `applied=16 head=16`；
   - `?mode=ready` = HTTP 200，`?mode=live` = HTTP 200（见 `healthz-public-tls.json` / `healthz-ready.json`）。
5. 负控：同一 public 配置 + `sslmode=disable` → `exit 1`，错误明确要求显式 TLS（`public-negative.log`），未监听端口。
6. 清理后 `docker ps -a` / `docker volume ls` 无 `yaji-p4-be-*` 残留；`yaji` 项目容器未变更。

## 4. 未完成 / 交给其他 owner

- `deploy/release/*`（release-ops）：compose 的 `YAJI_DB_SSLMODE/YAJI_DB_SSLROOTCERT` 形状与 CA 挂载；`verify-install.sh`/`upgrade.sh` 改判 `?mode=ready`/顶层 `status`；浏览器健康脚本同口径。清单已发 release-ops。
- 全量 OAuth 授权码/refresh/revoke 与 MCP 真实 DB 往返由隔离集成/QA 在最终 SHA 复跑（本目录为单元/负控 + 启动级证据，不冒充集成 PASS）。
- `verify-install`/浏览器脚本的“真实顶层 status”判定需要 release-ops/QA 改脚本后复跑，本目录不代跑。
- 0016 迁移未改；契约 golden 仅配置项清单随新增 env 有更新（已同步 `docs/p4-contract-inventory.md`）。
