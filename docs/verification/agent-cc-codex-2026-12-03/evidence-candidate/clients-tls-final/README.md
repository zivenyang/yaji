# 双真实客户端 隔离 TLS 入口（自签 CA） — 最终证据（candidate f5fccd1）

- 生成时间（UTC）：`2026-12-03T09:24:37Z`；证据根：`clients-tls-final/`
- 运行命令：`bash scripts/agent-client-e2e/run-tls.sh --client both --evidence-root docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients-tls-final`
- 候选 HEAD：`f5fccd106fefd7a36384658eecf3f9a8dc84b42b`（分支 `candidate/remote-mcp-20261203`）；**工作树产品 diff clean=True**（backend/web/deploy/go.mod 等，diff SHA-256 `空`）
- 候选发行包：`dist/yaji-release-0.2.0-rc.20261203-arm64.tar.gz` SHA-256 `24f74415de23cdcba1f88ec4c278fead4e8b4288119315a3156e9239f2ac6917`，gitCommit=`f5fccd106fefd7a36384658eecf3f9a8dc84b42b` gitDirty=`0` version=`0.2.0-rc.20261203`
- 隔离栈实际 yajid 二进制：SHA-256 `5d58f7466c8ba57e123522ebbf2b1b242d3192fcc647acfe1ca36386599b1632`，`go version -m` 记录 `vcs.revision=f5fccd1`（仓库因 docs/脚本改动 `vcs.modified=true`，产品代码未改）
- 旧 `clients/`、`clients-tls/` 绑定旧 SHA/脏树，仅作对照保留，不作为本任务最终证据。

## 结果

| 客户端 | 版本 | MCP 协议 | 结果 | 检查 | 作品 | 版本 | Issue |
|---|---|---|---|---|---|---|---|
| cc | 2.1.318 (Claude Code) | 2025-11-25 | **PASS** | 13/13 | `wk_1n7tio09asluktb8iblg` / `agent-tls-e2e-cc-20261203t090237z` | 1.0.0(ver_u2hke5kkgme0ujq8k6kg) / 1.0.1(ver_5m467nlfin75ammcrkgg) | #1 closed/completed fixed=ver_5m467nlfin75ammcrkgg |
| codex | codex-cli 0.173.0 | 2025-06-18 | **PASS** | 13/13 | `wk_8rrquh8tc4sp64l8f9t0` / `agent-tls-e2e-codex-20261203t090237z` | 1.0.0(ver_jhhi93bvpkfo9tvnr8i0) / 1.0.1(ver_mekcsqr0eancoh9abfeg) | #1 closed/completed fixed=ver_mekcsqr0eancoh9abfeg |

### 产物与下载校验

| 项 | Claude Code | Codex CLI |
|---|---|---|
| v1.0.0 dist SHA-256 | `a30f05cf1f0f6b1ae781ea1ff07b556fe880164348f9abdfdd88fe10314ed3fa` | `b355cd627d969150bb33714144acd40a9adc31d586b504f67fdf3d627b00ccfc` |
| v1.0.0 dist size | 968 | 545 |
| v1.0.1 dist SHA-256 | `11f91ba5c29788eb990e12d4f9a14593d686c9b7324dfc57cd28002cd4945bec` | `a99ba2fc516c9cd868df9c1e48beb108263b8f3e4102d6786eb1a92738aec65a` |
| v1.0.1 dist size | 18879012 | 18878599 |
| v1.0.0 uploadId(single/put_grant) | `up_e0rft61ocrk3aj5nchgg` | `up_4i27ar68br9d4j7liui0` |
| v1.0.1 uploadId(multipart/put_grant) | `up_rmjqvunavaca2gm2vqv0` | `up_nq3v7fclq26j11oae6h0` |
| 旧模式上传 | 无（0 项） | 无（0 项） |

- 两款客户端均：整包 + 4 片 18 MiB 级分片 put_grant 上传（ingress PUT 全部 200）、建版/发布/公开、固定版匿名下载并校验 SHA-256/大小、Issue 创建并以 `action="resolve"` 原子关闭关联修复版；独立校验 13/13。
- 清理：隔离栈与 TLS 夹具全部 `down`；`candidate-metadata.md` 记录每客户端残留 containers/networks/volumes=0、客户端凭据已清理。

## TLS 事实
- `cc`：origin `https://127.0.0.1:52406`；TLS `TLSv1.3` / `TLS_AES_256_GCM_SHA384`；CA 信任 cafile（PA SHA-256 `a3938af34d178b2ebafb6650e112c40afc137c3b557b43ee909cf165c0467e37`），未关闭证书校验、未改系统信任/hosts；edge 流量 PUT ingress 5/5 200、匿名 dist GET 1/1 200。
- `codex`：origin `https://127.0.0.1:53228`；TLS `TLSv1.3` / `TLS_AES_256_GCM_SHA384`；CA 信任 cafile（PA SHA-256 `08d6a05932a36ebcf2f5e8c8a6a71e80d9d71f400ecba485650889f8fa56f94d`），未关闭证书校验、未改系统信任/hosts；edge 流量 PUT ingress 5/5 200、匿名 dist GET 1/1 200。
- `_tls-proxy-runtime/`：`scripts/mcp-tls-proxy.sh` 为两客户端各生成的 TLS 夹具运行证据（TLS 栈 up/env/cert metadata，脱敏扫描 PASS）。

## 证据文件

| 文件 | 说明 |
|---|---|
| `candidate-metadata.json`/`.md` | 机器生成的候选元数据：HEAD/产品 diff/脚本 SHA/镜像/yajid 二进制/发行包/客户端结果/清理残留 |
| `summary.json`/`summary.md` | 两客户端结果汇总 |
| `<client>/result.json` | 13 项独立校验、DB 事实、匿名下载 SHA、客户端自述一致性 |
| `<client>/oauth.json` | 真实 OAuth login 命令、请求 scope、https/http resource、回调 host、退出码（无 token） |
| `<client>/commands.log`、`transcript.sanitized.jsonl`、`agent-final.md`、`agent-result.json` | 脱敏命令/转录/最终回复/自述 ID |
| `<client>/build-facts.txt` | 栈内实际 yajid 二进制 SHA/构建信息/compose 镜像 |
| `<client>/scan-secrets.txt` | 证据凭据扫描 PASS |
| `<client>/tls-stack/` | TLS 预检/CA/握手/负控/edge access log/入口流量/清理验证 |

> SKIP/BLOCKED 不写 PASS；本次无 SKIP/BLOCKED。独立校验不采信客户端自述。
