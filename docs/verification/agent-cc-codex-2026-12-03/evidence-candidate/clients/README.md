# 真实客户端 E2E 证据（A6/B4）

- 生成方式：`bash scripts/agent-client-e2e/run.sh --client both`（每个客户端独立隔离栈 + 独立工作目录 + 真实 OAuth 同意）。
- 生成时间：2026-12-03T05:39:03Z（UTC）
- 独立校验：`validate.py` 只读查询隔离 PostgreSQL + 对公开 dist 做匿名 HTTP 下载比对 SHA/大小；不采信客户端自述。
- 脱敏门禁：`scan_secrets.py` 对证据目录扫描凭据模式，两款客户端均 PASS；token/授权码/Cookie/PUT 凭据全部 `<redacted>`。
- 隔离栈已 `down`；客户端侧登录态已清理（CC `mcp logout`+`mcp remove`，Codex 删除隔离 `CODEX_HOME`）。

## 汇总

| 客户端 | 版本 | MCP 协议 | 登录参数 | 业务运行参数 | 实例 | 结果 |
|---|---|---|---|---|---|---|
| cc | 2.1.318 (Claude Code) | 2025-11-25 | `claude mcp login --no-browser yaji` | `claude -p <prompt> --dangerously-skip-permissions --output-format stream-json --verbose --max-turns 150` | `yaji-p4-clientcc-a01203d9` | **PASS**（13/13 checks） |
| codex | codex-cli 0.173.0 | 2025-06-18 | `codex mcp login yaji --no-browser --oauth-client-registration dcr --scopes yaji:read,yaji:social,yaji:feedback,yaji:publish` | `codex exec --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check --json -C <workdir> <prompt>` | `yaji-p4-clientcodex-13667b49` | **PASS**（13/13 checks） |

## 业务结果（客户端真实调用，独立校验）

| 项 | Claude Code | Codex CLI |
|---|---|---|
| workId | `wk_vllkb33k78ktbuierko0` | `wk_ljigcgur0habetdgb4vg` |
| slug | `agent-e2e-cc-20261203t131856` | `agent-e2e-codex-20261203t131856` |
| v1.0.0 versionId | `ver_q2vf02m53ql0rcg8cdeg` | `ver_2st5d2plgndnb14iou90` |
| v1.0.0 dist SHA-256 | `10a6445db33fd7def85118653ad7bb218b8a852203322805d9036b3b6e71e832` | `44d7dce68c2adba39348382fda44ec96abc7831e4ae6ec1b26e2901a8c8c04f0` |
| v1.0.0 dist size | `1523` | `581` |
| v1.0.0 uploadId（single/put_grant） | `up_f2766di2dd36chqos2e0` | `up_lgt0g6pk979mf7dk4jlg` |
| v1.0.1 versionId | `ver_3o49sqekqvv55558bmk0` | `ver_un0d4uqtl8qd0olkv5jg` |
| v1.0.1 dist SHA-256 | `b74e4ee1a2e3f61b2a3ec1f43895207bf407b1bb3f6a9f35fce11af167d82d4e` | `c14763685d3e5848841bcc03a02d3af75664ddb519c70e3dffe9857866eb549c` |
| v1.0.1 dist size | `18880237` | `18878572` |
| v1.0.1 uploadId（multipart/put_grant, 4 片） | `up_c14bq86e74lag2dci4hg` | `up_spg8rqv5i9gn7ed6pdc0` |
| Issue # | `1` | `1` |
| Issue 状态/修复版 | `closed / ver_3o49sqekqvv55558bmk0` | `closed / ver_un0d4uqtl8qd0olkv5jg` |
| 匿名下载 SHA 校验 | `HTTP 200 / sha 10a6445db33fd7de… / 1523 bytes` | `HTTP 200 / sha 44d7dce68c2adba3… / 581 bytes` |

以上 ID/SHA 与 `agent-result.json`（客户端自述）及隔离 PostgreSQL/匿名下载（独立校验）三方一致。

## 分步校验

### cc

| 步骤 | 状态 | 独立校验细节 |
|---|---|---|
| 正常 OAuth 同意（DCR+PKCE，真实服务端表单） | PASS | client=2.1.318 (Claude Code) exit=0 requested=['yaji:read', 'yaji:social', 'yaji:feedback', 'yaji:publish', 'yaji:admin'] resource=http://127.0.0.1:59019/mcp callback=200 |
| yaji_whoami 身份确认 | PASS | calls=1 |
| 创建作品并公开 | PASS | workId=wk_vllkb33k78ktbuierko0 slug=agent-e2e-cc-20261203t131856 visibility=public kind=site |
| 整包 put_grant 上传（ingress PUT + complete） | PASS | uploadId=up_f2766di2dd36chqos2e0 mode=single transferMode=put_grant status=used slots=1 grants=1 consumed=ver_q2vf02m53ql0rcg8cdeg |
| v1.0.0 建版并发布 | PASS | versionId=ver_q2vf02m53ql0rcg8cdeg status=published distSha=10a6445db33fd7def85118653ad7bb218b8a852203322805d9036b3b6e71e832 |
| 固定版解析 + 匿名 dist 下载 SHA/大小校验 | PASS | resolveCalls=1 anonymousStatus=200 dbDistSha=10a6445db33fd7def85118653ad7bb218b8a852203322805d9036b3b6e71e832 anonSha=10a6445db33fd7def85118653ad7bb218b8a852203322805d9036b3b6e71e832 anonSize=1523 claimedActual=10a6445db33fd7def85118653ad7bb218b8a852203322805d9036b3b6e71e832 |
| 创建 Issue | PASS | issueNumber=1 dbState=closed |
| 分片 put_grant 上传（4 片 ingress PUT + complete） | PASS | uploadId=up_c14bq86e74lag2dci4hg partCount=4 partGrants=4 slots=4 grants=4 ingressPutCommands=5 putCommandEvidence=5 consumed=ver_3o49sqekqvv55558bmk0 |
| 修复版 v1.0.1 建版并发布 | PASS | versionId=ver_3o49sqekqvv55558bmk0 status=published distSha=b74e4ee1a2e3f61b2a3ec1f43895207bf407b1bb3f6a9f35fce11af167d82d4e distSize=18880237 |
| yaji_manage_issue(action=resolve) 原子关闭并关联修复版 | PASS | resolveCalls=1 dbState=closed dbFixedVersion=ver_3o49sqekqvv55558bmk0 |
| 客户端自述 ID/SHA 与 DB 一致 | PASS | mismatches=[] |
| 未使用旧上传模式承载字节 | PASS | legacyUploads=[] |
| 未调用管理员工具（member 角色） | PASS | adminToolsCalled=[] |

### codex

| 步骤 | 状态 | 独立校验细节 |
|---|---|---|
| 正常 OAuth 同意（DCR+PKCE，真实服务端表单） | PASS | client=codex-cli 0.173.0 exit=0 requested=['yaji:read', 'yaji:social', 'yaji:feedback', 'yaji:publish'] resource=http://127.0.0.1:59995/mcp callback=200 |
| yaji_whoami 身份确认 | PASS | calls=2 |
| 创建作品并公开 | PASS | workId=wk_ljigcgur0habetdgb4vg slug=agent-e2e-codex-20261203t131856 visibility=public kind=site |
| 整包 put_grant 上传（ingress PUT + complete） | PASS | uploadId=up_lgt0g6pk979mf7dk4jlg mode=single transferMode=put_grant status=used slots=1 grants=1 consumed=ver_2st5d2plgndnb14iou90 |
| v1.0.0 建版并发布 | PASS | versionId=ver_2st5d2plgndnb14iou90 status=published distSha=44d7dce68c2adba39348382fda44ec96abc7831e4ae6ec1b26e2901a8c8c04f0 |
| 固定版解析 + 匿名 dist 下载 SHA/大小校验 | PASS | resolveCalls=2 anonymousStatus=200 dbDistSha=44d7dce68c2adba39348382fda44ec96abc7831e4ae6ec1b26e2901a8c8c04f0 anonSha=44d7dce68c2adba39348382fda44ec96abc7831e4ae6ec1b26e2901a8c8c04f0 anonSize=581 claimedActual=44d7dce68c2adba39348382fda44ec96abc7831e4ae6ec1b26e2901a8c8c04f0 |
| 创建 Issue | PASS | issueNumber=1 dbState=closed |
| 分片 put_grant 上传（4 片 ingress PUT + complete） | PASS | uploadId=up_spg8rqv5i9gn7ed6pdc0 partCount=4 partGrants=10 slots=4 grants=5 ingressPutCommands=0 putCommandEvidence=1 consumed=ver_un0d4uqtl8qd0olkv5jg |
| 修复版 v1.0.1 建版并发布 | PASS | versionId=ver_un0d4uqtl8qd0olkv5jg status=published distSha=c14763685d3e5848841bcc03a02d3af75664ddb519c70e3dffe9857866eb549c distSize=18878572 |
| yaji_manage_issue(action=resolve) 原子关闭并关联修复版 | PASS | resolveCalls=2 dbState=closed dbFixedVersion=ver_un0d4uqtl8qd0olkv5jg |
| 客户端自述 ID/SHA 与 DB 一致 | PASS | mismatches=[] |
| 未使用旧上传模式承载字节 | PASS | legacyUploads=[] |
| 未调用管理员工具（member 角色） | PASS | adminToolsCalled=[] |

## 证据文件

| 文件 | 说明 |
|---|---|
| `oauth.json` | 客户端版本、真实 login 命令、请求 scope、resource、回调 host、各步 HTTP 状态与退出码（无 token/授权码/Cookie） |
| `commands.log` | 客户端 Bash 命令与 MCP 工具调用摘要（PUT 凭据全部脱敏） |
| `transcript.sanitized.jsonl` | 逐事件脱敏转录（含 MCP 工具名/参数/结果摘要） |
| `tool-calls.json` | MCP 工具调用计数 |
| `agent-final.md` | 客户端最终回复（脱敏） |
| `agent-result.json` | 客户端自述 ID/SHA（脱敏副本） |
| `result.json` | 独立校验结果与 DB 事实、匿名下载 SHA |
| `prompt.md` | 实际下发的提示词 |
| `scan-secrets.txt`、`sanitize-report.json`、`run.log`、`run-meta.json` | 脱敏门禁、脱敏统计、运行日志、实例元数据 |

## 复跑

```bash
# 两款客户端各起一套隔离栈，跑完自动 down；证据写回本目录
bash scripts/agent-client-e2e/run.sh --client both

# 单客户端 / 保留栈排障
bash scripts/agent-client-e2e/run.sh --client cc
bash scripts/agent-client-e2e/run.sh --client codex --keep
```

详见 [`scripts/agent-client-e2e/README.md`](../../../../../scripts/agent-client-e2e/README.md)。
