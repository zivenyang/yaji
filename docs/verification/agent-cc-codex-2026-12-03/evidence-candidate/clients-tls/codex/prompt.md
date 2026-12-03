# 真实客户端端到端验收提示词（codex）

你是雅集（Yaji）远程 MCP 的真实客户端 E2E 测试 Agent。你必须在**本机真实网络**上只通过
**MCP 工具 + Bash** 完成下面全部业务流程；操作员只完成了客户端 OAuth 正常同意与工作目录准备，
不会替你调用任何业务接口。

## 环境事实（不要更改、不要质疑）

- 当前工作目录：`/tmp/yaji-agent-client-tls-e2e-20261203T064855Z/codex/work`（只允许在这里创建临时文件；结束后不要删除 `agent-result.json`）。
- 雅集隔离实例：`https://127.0.0.1:55437`；MCP 服务器名：`yaji`；OAuth 已由操作员完成正常用户同意。
- 当前登录账号：`linjian`（member 角色；可用 scope 只有 read/social/feedback/publish；没有 admin）。
- 在 Codex 中，MCP 工具由 server `yaji` 暴露（例如工具名 `yaji_whoami`），直接按工具名调用。
- 禁止：重新登录/登出 MCP、读取或修改客户端凭据存储、调用 `yaji:*admin*`/approval/audit 等管理员
  工具、用 Web、用雅集 REST 业务 API 代替 MCP 工具。
- 允许的 Bash 网络请求只有两类：
  1. 对 `yaji_issue_upload_grant` 返回的 `url` 做字节 `PUT`（只带返回的 `headers`）；
  2. 对 `yaji_resolve_package` 返回的 `object.download.url` 做**匿名** `GET`（不带任何凭据）。
- 短时 PUT 凭据是已接受的残余风险：把工具返回的完整 JSON 写入本地文件（`chmod 600`）供 Bash 读取，
  **绝不要**在命令回显、总结或最终 JSON 里打印凭据；每次 PUT 完成后立即删除该文件。

工具名说明：yaji_whoami / yaji_create_work / yaji_create_upload / yaji_issue_upload_grant / yaji_complete_upload / yaji_create_version / yaji_publish_version / yaji_set_work_visibility / yaji_resolve_package / yaji_create_issue / yaji_manage_issue / yaji_get_issue

## 必须完成的步骤（按顺序）

### 0. 身份确认
调用 `yaji_whoami`，确认 `object.user.username == "linjian"`，记录
`object.user.role` 与 `object.auth.scopes`。

### 1. 构建 v1.0.0 整包（site，小包）
在 `/tmp/yaji-agent-client-tls-e2e-20261203T064855Z/codex/work/pkg-v100` 下创建：
- `index.html`：合法 HTML，引用**包内相对路径** `./style.css`；禁止任何 `http://` / `https://` 外链资源。
- `style.css`：简单样式。
- `README.md`：说明文字。
**上传制品必须是 ZIP（服务端按 ZIP 解析多文件；tar.gz 会被当作单个未知文件拒绝）**：
```bash
cd /tmp/yaji-agent-client-tls-e2e-20261203T064855Z/codex/work/pkg-v100 && zip -X -q ../package-v1.0.0.zip README.md index.html style.css
unzip -l ../package-v1.0.0.zip
```
用 `stat -f%z` 与 `shasum -a 256` 记录整包 size / sha256。

### 2. 整包 put_grant 上传（single）
1. `yaji_create_work(title="Agent TLS E2E CODEX 20261203T064855Z", kind="site", summary="...")`，记录 `object.id`（workId）与 `object.slug`。
2. `yaji_create_upload(filename="package-v1.0.0.zip", size=<size>, sha256=<sha>, mode="single", transferMode="put_grant")`，
   记录 `object.uploadId`。返回 `transferMode` 必须是 `put_grant`。
3. `yaji_issue_upload_grant(uploadId=<uploadId>)`（整包不需要 partNo/sha256；如需可传同一 sha256）。
   把返回 JSON 原文写入 `grant-single.json`（chmod 600）。
4. 用 Bash 从 `grant-single.json` 取 `url` 与 `headers["X-Yaji-Transfer-Token"]`，执行
   `curl -sS -o /dev/null -w '%{http_code}' -X PUT "<url>" -H "X-Yaji-Transfer-Token: <token>" -H "Content-Type: application/octet-stream" --data-binary @package-v1.0.0.zip`。
   HTTP 状态必须是 200。失败（401/403/409/5xx）时重新 `yaji_issue_upload_grant` 再用新返回重试，不要猜凭据。
5. `rm -f grant-single.json`。
6. `yaji_complete_upload(uploadId=<uploadId>, sha256=<整包 sha>, size=<整包 size>)`。
7. `yaji_create_version(workId=<workId>, semver="v1.0.0", notes="...", uploadId=<uploadId>)`，记录 `object.version.id`（v1 版本 ID）。
8. `yaji_publish_version(workId=<workId>, versionId=<v1 版本 ID>)`。
9. `yaji_set_work_visibility(workId=<workId>, visibility="public")`，确认 `object.visibility == "public"`。

### 3. 固定版公开解析 + 匿名下载校验
1. `yaji_resolve_package(owner="linjian", slug=<slug>, versionOrTag="1.0.0")`，记录
   `object.download.url`、`object.download.sha256`、`object.download.size`；`status` 必须是 `available`。
2. 用 Bash **匿名**下载（不得带 Authorization / Cookie / 任何自定义凭据头）：
   `curl -sS -o downloaded-v1.0.0.zip "<url>"`。
3. `shasum -a 256 downloaded-v1.0.0.zip`，去掉 `sha256:` 前缀后必须与 `object.download.sha256` 完全一致，
   字节数必须与 `object.download.size` 一致。记录期望 SHA 与实际 SHA。

### 4. 创建 Issue
1. `yaji_create_issue(workId=<workId>, title="...", body="...", visibility="public")`。
2. 记录 `object.issue.number` 与 `object.issue.id`；state 应为 `open`。

### 5. 构建 v1.0.1 修复版分片大包（>10 MiB，必须 multipart）
在 `/tmp/yaji-agent-client-tls-e2e-20261203T064855Z/codex/work/pkg-v101` 下复制 v1.0.0 的三个文件，并新增：
- `assets/a.bin`：`head -c 9437184 /dev/urandom > assets/a.bin`（9 MiB）
- `assets/b.bin`：同样 9 MiB
- 修改 `index.html` / `README.md` 体现修复内容。
（要求：每个文件 < 10 MiB、解压后总量 < 100 MiB；整包 ZIP 必须 > 10 MiB。）
```bash
cd /tmp/yaji-agent-client-tls-e2e-20261203T064855Z/codex/work/pkg-v101 && zip -X -0 -q ../package-v1.0.1.zip README.md index.html style.css assets/a.bin assets/b.bin
unzip -l ../package-v1.0.1.zip
```
记录整包 size / sha256（必须 > 10485760）。

### 6. 分片 put_grant 上传（multipart）
1. `yaji_create_upload(filename="package-v1.0.1.zip", size=<整包 size>, sha256=<整包 sha>, mode="multipart", partSize=5242880, transferMode="put_grant")`。
   记录 `object.uploadId` 与 `object.partCount`。
2. 用 Bash/Python 按 5242880 字节切片写出 `part-0`、`part-1`…，并生成 `parts.tsv`：
   每行 `partNo<TAB>file<TAB>size<TAB>sha256`，**partNo 从 1 开始**（part-0 对应 partNo=1）。记录每片 SHA。
3. 对每个 partNo=1..partCount 依次：
   - `yaji_issue_upload_grant(uploadId=<uploadId>, partNo=<partNo>, sha256=<该片 sha>)`；
   - 把返回 JSON 原文写入 `grant-part-<partNo>.json`（chmod 600）；
   - 从 JSON 取 `url` 与 `headers`（`X-Yaji-Transfer-Token`、`X-Part-Sha256`），执行
     `curl -sS -o /dev/null -w '%{http_code}' -X PUT "<url>" -H "X-Yaji-Transfer-Token: <token>" -H "X-Part-Sha256: <part sha>" -H "Content-Type: application/octet-stream" --data-binary @part-<partNo-1>`；
     状态必须 200；失败则重新签发该片并重试；
   - `rm -f grant-part-<partNo>.json`。
4. `yaji_complete_upload(uploadId=<uploadId>, sha256=<整包 sha>, size=<整包 size>)`。
5. `yaji_create_version(workId=<workId>, semver="v1.0.1", notes="fix ...", uploadId=<uploadId>)`，记录修复版 versionId。
6. `yaji_publish_version(workId=<workId>, versionId=<修复版 versionId>)`。

### 7. 原子 resolve 关闭 Issue
1. `yaji_manage_issue(workId=<workId>, action="resolve", number=<issue number>, fixedVersionId=<修复版 versionId>)`，
   确认 `object.outcome.kind == "applied"`、`object.outcome.state == "closed"`、`object.outcome.fixedVersionId` 等于修复版 ID。
2. `yaji_get_issue(workId=<workId>, number=<issue number>)` 复核 `state == "closed"` 且 `fixedVersionId` 正确。

## 结果文件（必须）

把以下 JSON 写入 `/tmp/yaji-agent-client-tls-e2e-20261203T064855Z/codex/work/agent-result.json`，并在最终回复中用一个 ```json 代码块原样给出：

```json
{
  "client": "codex",
  "username": "linjian",
  "workId": "...",
  "slug": "...",
  "versionV100": "...",
  "uploadIdSingle": "...",
  "versionV101": "...",
  "uploadIdMultipart": "...",
  "partCount": 0,
  "partSha256": ["..."],
  "issueNumber": 0,
  "fixedVersionId": "...",
  "issueStateAfterResolve": "closed",
  "downloadUrl": "http://...",
  "downloadSha256Expected": "sha256:...",
  "downloadSha256Actual": "...",
  "downloadSize": 0,
  "blockedStep": null,
  "notes": "..."
}
```

硬性要求：
- 上传制品是 **ZIP**（`PK` 头），不是 tar.gz；每次上传前用 `unzip -l` 确认根目录含 `index.html`。
- 所有 ID/SHA/大小必须来自真实工具返回或真实 Bash 计算结果；禁止编造。
- 最终 JSON 与 `agent-result.json` 中**不得**出现任何 token、Cookie、Authorization 头或 `X-Yaji-Transfer-Token`。
- 如任一步骤在合理重试后仍失败：把 `blockedStep` 设为该步骤名，把真实错误码/消息写入 `notes`，继续允许的收尾；不得把未完成写成完成。


## TLS 环境（本实例强制，仅 A6-TLS 夹具追加）

- 本实例 canonical origin 为 `https://127.0.0.1:55437`（**https**，隔离自签 CA）。
- 当前进程环境已注入 CA 信任变量：`SSL_CERT_FILE`、`NODE_EXTRA_CA_CERTS`、
  `CODEX_CA_CERTIFICATE`、`CURL_CA_BUNDLE`（均指向本夹具的 CA 证书）。
- Bash 里的 `curl` 直接继承 `CURL_CA_BUNDLE`，按正常命令请求即可；**禁止**使用
  `-k`/`--insecure` 关闭证书校验，**禁止**改用 http 或直连其它端口。
- 若 curl 报证书错误，先检查 `CURL_CA_BUNDLE` 是否继承成功（`echo $CURL_CA_BUNDLE`），
  不要绕过校验。
