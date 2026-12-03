# 双真实客户端 HTTP 基线（隔离 loopback，明文） — 最终证据（candidate f5fccd1）

- 生成时间（UTC）：`2026-12-03T09:24:37Z`；证据根：`clients-final/`
- 运行命令：`bash scripts/agent-client-e2e/run.sh --client both --evidence-root docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients-final`
- 候选 HEAD：`f5fccd106fefd7a36384658eecf3f9a8dc84b42b`（分支 `candidate/remote-mcp-20261203`）；**工作树产品 diff clean=True**（backend/web/deploy/go.mod 等，diff SHA-256 `空`）
- 候选发行包：`dist/yaji-release-0.2.0-rc.20261203-arm64.tar.gz` SHA-256 `24f74415de23cdcba1f88ec4c278fead4e8b4288119315a3156e9239f2ac6917`，gitCommit=`f5fccd106fefd7a36384658eecf3f9a8dc84b42b` gitDirty=`0` version=`0.2.0-rc.20261203`
- 隔离栈实际 yajid 二进制：SHA-256 `5d58f7466c8ba57e123522ebbf2b1b242d3192fcc647acfe1ca36386599b1632`，`go version -m` 记录 `vcs.revision=f5fccd1`（仓库因 docs/脚本改动 `vcs.modified=true`，产品代码未改）
- 旧 `clients/`、`clients-tls/` 绑定旧 SHA/脏树，仅作对照保留，不作为本任务最终证据。

## 结果

| 客户端 | 版本 | MCP 协议 | 结果 | 检查 | 作品 | 版本 | Issue |
|---|---|---|---|---|---|---|---|
| cc | 2.1.318 (Claude Code) | 2025-11-25 | **PASS** | 13/13 | `wk_jqsdtnk3ugr0k4eabb8g` / `agent-e2e-cc-20261203t164428` | 1.0.0(ver_cqtglh3jp6cps864nndg) / 1.0.1(ver_sa4kftdqn8kfuqla68m0) | #1 closed/completed fixed=ver_sa4kftdqn8kfuqla68m0 |
| codex | codex-cli 0.173.0 | 2025-06-18 | **PASS** | 13/13 | `wk_jmmms0589n8p3f2o5th0` / `agent-e2e-codex-20261203t164428` | 1.0.0(ver_6mc451jeeuilm3m970dg) / 1.0.1(ver_9nlgq5lobi67re917avg) | #1 closed/completed fixed=ver_9nlgq5lobi67re917avg |

### 产物与下载校验

| 项 | Claude Code | Codex CLI |
|---|---|---|
| v1.0.0 dist SHA-256 | `e8ed9b70ca100aea84dd57246ea374fbf22c2f020ff1bc297217be186d1852b2` | `7ee9da2caaec1737465a13ceb1cb266528593e175b5f0371cd541a9de1754eb1` |
| v1.0.0 dist size | 1130 | 733 |
| v1.0.1 dist SHA-256 | `0afade8a27d1bdb2705f7979755221f1dd4cdc4624775cf7d94b8fe35ca1d604` | `8a98bb3458ca367c91065bd3befcf84fa923acd8ffd9587766d54908a24634e6` |
| v1.0.1 dist size | 18879912 | 18878918 |
| v1.0.0 uploadId(single/put_grant) | `up_bmgg1hfdf6uvrjna16o0` | `up_ma1vmuqt71p9h8imhp7g` |
| v1.0.1 uploadId(multipart/put_grant) | `up_1aulpcv57beqnhs550g0` | `up_pmlcdqreo7uji8ge8p2g` |
| 旧模式上传 | 无（0 项） | 无（0 项） |

- 两款客户端均：整包 + 4 片 18 MiB 级分片 put_grant 上传（ingress PUT 全部 200）、建版/发布/公开、固定版匿名下载并校验 SHA-256/大小、Issue 创建并以 `action="resolve"` 原子关闭关联修复版；独立校验 13/13。
- 清理：隔离栈与 TLS 夹具全部 `down`；`candidate-metadata.md` 记录每客户端残留 containers/networks/volumes=0、客户端凭据已清理。

## 传输
- 隔离 loopback HTTP（127.0.0.1 随机端口）；每个客户端独立 compose project/PG/RustFS/桶；OAuth resource 为对应 `http://.../mcp`。

## 证据文件

| 文件 | 说明 |
|---|---|
| `candidate-metadata.json`/`.md` | 机器生成的候选元数据：HEAD/产品 diff/脚本 SHA/镜像/yajid 二进制/发行包/客户端结果/清理残留 |
| `summary.json` | 两客户端结果汇总 |
| `<client>/result.json` | 13 项独立校验、DB 事实、匿名下载 SHA、客户端自述一致性 |
| `<client>/oauth.json` | 真实 OAuth login 命令、请求 scope、https/http resource、回调 host、退出码（无 token） |
| `<client>/commands.log`、`transcript.sanitized.jsonl`、`agent-final.md`、`agent-result.json` | 脱敏命令/转录/最终回复/自述 ID |
| `<client>/build-facts.txt` | 栈内实际 yajid 二进制 SHA/构建信息/compose 镜像 |
| `<client>/scan-secrets.txt` | 证据凭据扫描 PASS |

> SKIP/BLOCKED 不写 PASS；本次无 SKIP/BLOCKED。独立校验不采信客户端自述。
