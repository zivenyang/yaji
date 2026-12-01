# P1 QA 基线验证记录

**用途：** 记录 P1 开工前/进行中的环境可用性、`make verify`、`make test-integration` 与 `scripts/p1-e2e.sh` 的真实基线，作为 P1 验收时的对照。**原则：** red 也如实记录，不美化；每次结果附 HEAD、时间与关键输出。本文由 qa 在 task-6 交付，后续批次重跑时追加。

- **记录时间：** 2026-12-01（UTC 01:56–02:14；本地 Asia/Shanghai 09:56–10:14）。
- **仓库：** worktree `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model`，分支 `p1-publish-model`。
- **HEAD：** `a67673c57ef2959c66f659bdaa1731a03bef4d9a`（`docs: 补齐后台治理流程并统一 P1 口径`）。
- **注意：** 本记录期间其他 owner 正在同一 worktree 并行改造（工作区已有大量 `M` 文件），red/green 状态与代码快照强相关。

## 1. 环境可用性

| 项 | 结果 | 证据 |
|---|---|---|
| Docker | 可用 | `docker version` 29.9.3；`docker compose` v5.7.1 |
| PostgreSQL | 可用（healthy） | `yaji-postgres-1` Up 37h (healthy)，127.0.0.1:55432 → 5432 |
| RustFS（S3） | 可用 | `yaji-rustfs-1` Up 37h；`http://127.0.0.1:59000` 根路径 403（预期，桶私有）；`mc ls yaji/` 可列出 `yaji/`、`yaji-test/` |
| 应用（docker stack） | 可用（旧镜像） | `yaji-app-1` Up 15h (healthy)，http://127.0.0.1:18088/healthz = 200；seed 账号 `linjian/admin` 可登录 |
| 前端（docker stack） | 可用 | `yaji-frontend-1` healthy，http://127.0.0.1:18080 = 200 |
| 本地开发实例 8088/8089 | **不可用于基线** | `/api/auth/session` 200，但 `/api/works` 500 `内部错误：查询作品列表失败`（旧二进制 `/tmp/yajid3` + 开发库状态变化）。e2e 基线改用 18088 |
| psql | 可用 | `/opt/homebrew/opt/libpq/bin/psql`（`scripts/test-integration.sh` 创建测试库所需） |
| 测试库/测试桶 | 已存在 | PG 有 `yaji_test`；RustFS 有 `yaji-test/` |
| Go / Node / pnpm / Python | 可用 | go1.27.1 darwin/arm64；node v24.19.0；pnpm 10.12.4；Python 3.12.7 |
| zip / unzip / shasum / curl | 可用 | 夹具生成与 e2e 所需 |
| shellcheck | 未安装 | 不阻塞（脚本用 `bash -n` 自检） |

> 结论：**真实 PG/RustFS 环境具备**，`make test-integration` 与 e2e 可以真跑；8088 本地实例当前数据/二进制不一致，基线用 18088 旧容器栈（P1 前契约）。

## 2. `make verify` 基线（red/green 都记录）

| 轮次 | 时间（UTC） | 代码状态 | 结果 | 说明 |
|---|---|---|---|---|
| #1 | 01:56:52 | HEAD 干净 | **RED** | 运行到 `web && pnpm typecheck` 报 `sh: tsc: command not found`。原因：并发 `pnpm install` 尚未完成（`web/node_modules/.bin` 几秒后才出现），属环境瞬时问题，非代码问题 |
| #2 | 01:58:03 | HEAD 干净（`git status` 空） | **GREEN** | Go `vet/build/test` 全过；Web typecheck、63 项测试、build 全过。详见下方输出 |
| #3 | 02:11:10 | HEAD 未变，**工作区 WIP**（31+ 文件被并行改造） | **RED（预期）** | `go vet` 阶段 `yaji/internal/pkgmanifest` 未定义符号（见下）；属跨 owner 改造进行中，未完成合并，不是 P1 质量结论 |

### 2.1 #2 绿色基线关键输出

```text
ok  yaji/internal/api        0.762s
ok  yaji/internal/artifacts  0.350s
ok  yaji/internal/auth       1.449s
ok  yaji/internal/config     0.186s
ok  yaji/internal/gitimport  1.065s
ok  yaji/internal/ldap       1.331s
ok  yaji/internal/mcp        1.515s
（其余包 no test files / ok）

> yaji-web@0.1.0 test
ℹ tests 63
ℹ pass 63
ℹ fail 0

> yaji-web@0.1.0 build
✓ 1985 modules transformed.
✓ built
EXIT=0
```

**结论：** 在干净 HEAD `a67673c` 上，现有基线全绿（Go 单测 + Web 63 测试 + 类型检查 + 构建）。

### 2.2 #3 红色快照（P1 WIP 进行中）

```text
cd backend && go vet ./... && go build ./...
# yaji/internal/pkgmanifest
internal/pkgmanifest/manifest.go:81:15: undefined: legaldocLicense
internal/pkgmanifest/manifest.go:148:12: undefined: validateName
internal/pkgmanifest/manifest.go:153:18: undefined: packageidNormalizeVersion
internal/pkgmanifest/manifest.go:174:31: undefined: isValidDocSubtype
internal/pkgmanifest/manifest.go:331:70: undefined: legaldocLicense
make: *** [verify] Error 1
EXIT=2
```

**归因：** backend-platform 已新增 `internal/pkgmanifest`，但依赖 `internal/legaldoc`/`internal/packageid` 等纯包的符号尚未落地/未合并；是 P1 实施中的正常中间态。各 owner 完成合并后必须重跑并把结果追加到本文。

## 3. `make test-integration` 基线

- **时间：** 2026-12-01 02:11（UTC）。
- **环境：** 真实 PostgreSQL `yaji_test` + RustFS `yaji-test`（脚本自动建库/建桶）。
- **结果：RED**：`yaji/internal/api` 编译失败（WIP），其余 13 个包通过。

```text
?   yaji/cmd/yaji-admin  [no test files]
# yaji/internal/api
internal/api/works_handlers.go:24:2: "yaji/internal/workstate" imported and not used
FAIL yaji/cmd/yajid [build failed]
FAIL yaji/internal/api [build failed]

ok  yaji/internal/artifacts  0.493s
ok  yaji/internal/auth       5.380s
ok  yaji/internal/config     0.531s
ok  yaji/internal/dist       0.855s
ok  yaji/internal/gitimport  1.988s
ok  yaji/internal/ldap       1.895s
ok  yaji/internal/legaldoc   2.721s
ok  yaji/internal/mcp        2.596s
ok  yaji/internal/model      3.357s
ok  yaji/internal/packageid  3.073s
ok  yaji/internal/semver     3.812s
ok  yaji/internal/typedetect 4.039s
ok  yaji/internal/workstate  4.180s
FAIL
make: *** [test-integration] Error 1
EXIT=2
```

**说明：** 失败原因不是测试断言失败，而是 `works_handlers.go` 引入了未使用的 `internal/workstate` import（并行改造中间态）。**P1 合流后必须重跑**，届时以"全包 ok、EXIT=0"作为基线门槛。

## 4. `scripts/p1-e2e.sh` 基线运行（骨架有效性）

- **实例：** `YAJI_BASE_URL=http://127.0.0.1:18088`（P1 前旧契约容器栈 + seed 数据；8088 当前不可用，见 §1）。
- **命令：** `YAJI_BASE_URL=http://127.0.0.1:18088 bash scripts/p1-e2e.sh`
- **结果：**

```text
PASS 24 / FAIL 0 / PEND 36 / SKIP 2（共 62 项）
```

- **解读：**
  - 24 项 PASS：登录/会话/发现、上传、创建版本/发布、公开后访客可见、归档/解档、后台总览/作品列表/审计、旧收藏接口可用、匿名详情、固定版链接、点赞、预览票据、Fork、撤回后旧票据失效、OAuth PKCE + MCP initialize + nextSteps。
  - 36 项 PEND：P1 新接口/新字段尚未实现（默认放行 200、defaultVersionId、归档公开可见、包解析、类型/法务、Registry、dist_sha256、MCP 新工具等），逐项带原因，**未假 PASS**。
  - 2 项 SKIP：Issues/浏览器走查（P2/人工）、旧 `versions/<id>/...` 物理对象审计（P1-65 迁移演练）。
  - 严格模式 `YAJI_E2E_STRICT=1` 下 36 项 PEND 计失败，退出码 1（符合"最终验收不允许 PEND"的设计）。
- **证据：** [docs/verification/p1-e2e/summary.txt](p1-e2e/summary.txt) 与同目录 128 个响应证据文件（已脱敏，无 Cookie/CSRF/Bearer/token；已做二次扫描）。
- **可重复性：** 同一实例连续运行 5 次均为 PASS 24 / FAIL 0，脚本自清理创建的作品（`cleanup.log` 中 4 个 `HTTP 200`）。

## 5. 夹具与脚本自检

```text
bash -n scripts/p1-e2e.sh          → OK
bash -n scripts/p1-fixtures.sh     → OK
bash scripts/p1-fixtures.sh --check → 校验通过（已生成夹具与脚本一致）
```

- 夹具 10 项（single-html、static-site、doc-collection、site-root-index、mixed-bundle、license-mit、license-custom、license-conflict、prerelease-metadata、prerelease-version-sample）可离线重复生成，ZIP SHA-256 稳定（脚本内置两次生成自检）。
- 证据与夹具均在 git 工作区，**未提交**（本轮禁止 commit）。

## 6. 结论与后续门槛

1. **环境门槛：** 真实 PG/RustFS 可用；`make test-integration` 具备真跑条件（当前仅被 WIP 编译挡住）。
2. **代码门槛：** 干净 HEAD 基线为 GREEN（第 #2 轮）；P1 合流后必须让 `make verify` 与 `make test-integration` 都恢复 GREEN，并把新一轮结果追加到本文。
3. **E2E 门槛：** P1 落地后 `YAJI_E2E_STRICT=1 bash scripts/p1-e2e.sh` 必须 `FAIL=0 且 PEND=0`；PEND 计入失败，不允许以开发模式通过冒充验收。
4. **待重跑的项：**
   - `make verify`（P1 合流后 + 工作区稳定时）。
   - `make test-integration`（真实 PG/RustFS；确认 0008 迁移与 P1 新表/约束）。
   - `scripts/p1-e2e.sh` 严格模式，对 **P1 新实例**（非 18088 旧栈）。
   - `make smoke` / `make docker-smoke`（qa 下一阶段按新契约改写 `backend/cmd/yaji-smoke/main.go` 后）。

## 7. 已知限制

- 8088 本地实例（旧 `/tmp/yajid3`）与开发库状态不一致，`/api/works` 500；e2e 未对其下结论。
- 18088 容器栈镜像为 P1 前构建，只能验证 e2e 骨架"当前可跑部分 + PEND 识别"，不能作为 P1 契约通过证据。
- 基线期间其他 owner 并行改同一 worktree，`make verify` #3 的 red 为中间态，不代表最终质量；重跑时需记录当时 HEAD/工作区状态。
- 浏览器视觉走查（1440/390/320、明暗、中英）不在本文与 e2e 脚本范围，需前端人工/浏览器测试补足。
