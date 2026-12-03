端到端验收全部完成，无阻塞步骤。要点如下：

- **身份**：`linjian`（member，scopes `read/social/feedback/publish`，无 admin）。
- **v1.0.0**：ZIP 1684 B，single `put_grant` 上传 HTTP 200 → `ver_lvh6ma23l3tt3h7mapa0` 发布，作品转 public。
- **固定版校验**：`resolve 1.0.0` 为 `available`，匿名下载实得 SHA-256 `3d7f4e4a…f1ca`、1345 B，与 dist 完全一致。
- **v1.0.1**：18,877,061 B（>10 MiB）分 4 片（5 MiB×3 + 3,148,421 B），逐片签发并 PUT 全部 200，complete 后建版 `ver_834ipjlpml5h9lsrs9j0` 并发布；额外复核 `resolve 1.0.1` 可下载，匿名下载摘要 `1c7b537e…`／18,880,028 B 与 dist 一致，包内含 `index.html` 与两个 assets。
- **Issue**：`#1` 创建为 open，原子 resolve 返回 `applied/closed`，`get_issue` 复核 `state=closed`、`fixedVersionId` 正确。
- **凭据卫生**：4 个分片 grant 文件与整包 grant 文件均在 PUT 后立即删除，结果文件经扫描无任何 token/Authorization/Cookie 字样。

```json
{
  "client": "cc",
  "username": "linjian",
  "workId": "wk_amtrkk65kmp81tdsm8a0",
  "slug": "agent-tls-e2e-cc-20261203t062503z",
  "versionV100": "ver_lvh6ma23l3tt3h7mapa0",
  "uploadIdSingle": "up_93n7n7u44epk4d3cq5bg",
  "versionV101": "ver_834ipjlpml5h9lsrs9j0",
  "uploadIdMultipart": "up_lfdemumdcstave0veo70",
  "partCount": 4,
  "partSha256": [
    "85d48966ff703a646d7e97dfe8130aaa0a5a7bc1991281f4ad497b2a29aee083",
    "b7308eaac7b0fd327218b50d030acc95de390d1b7510d54bc0fd10fe8fb95ff1",
    "457f849b606c81e6faa908af40a58de1ee3f986cc889ede09de1f33de6fed1a9",
    "74d570a85f6c89b99f707986133783e6197a4a0e54d8ae154164f3e8ddb84885"
  ],
  "issueNumber": 1,
  "fixedVersionId": "ver_834ipjlpml5h9lsrs9j0",
  "issueStateAfterResolve": "closed",
  "downloadUrl": "https://127.0.0.1:65326/api/packages/linjian/agent-tls-e2e-cc-20261203t062503z/1.0.0/dist",
  "downloadSha256Expected": "sha256:3d7f4e4a8e501620e4c677ffb0ca2004130e152ffdd4c124a2ef22bd2991f1ca",
  "downloadSha256Actual": "3d7f4e4a8e501620e4c677ffb0ca2004130e152ffdd4c124a2ef22bd2991f1ca",
  "downloadSize": 1345,
  "blockedStep": null,
  "notes": "全部步骤完成。单包 ZIP 1684B/sha256 34edf6b5… 走 single put_grant（HTTP 200）；分片包 18877061B/sha256 a6cb09d5… 分 4 片（5MiB×3 + 3148421B）逐片签发 PUT，全部 HTTP 200 后 complete。v1.0.0 与 v1.0.1 均发布；v1.0.0 固定版解析 available 且匿名下载 SHA/大小完全一致；v1.0.1 固定版解析亦为 available，匿名下载 sha256 1c7b537e…/18880028B 与 dist 一致，tarball 含 index.html 与两个 assets。Issue #1 原子 resolve：outcome.kind=applied、state=closed、fixedVersionId=ver_834ipjlpml5h9lsrs9j0，get_issue 复核一致。所有 grant 凭据文件用后即删，未持久化。"
}
```

结果文件已保存在 `/tmp/yaji-agent-client-tls-e2e-20261203T062503Z/cc/work/agent-result.json`（与上块内容一致）。全程仅使用 MCP 工具与两类允许的 Bash 请求（grant PUT、匿名 GET），未使用 `-k`，`CURL_CA_BUNDLE` 继承正常。