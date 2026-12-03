全流程在真实网络与真实 MCP 会话下完成，无阻塞步骤。关键结果：

- **身份**：`linjian`，role=`member`，scopes=`read / social / feedback / publish`（无 admin，全程未调用任何管理类工具）。
- **v1.0.0（single put_grant）**：整包 ZIP 1477 字节 / `71e0f5d2…22cb`，PUT 返回 **200**，`formatCheck=passed`，发布后 `visibility=public`。
- **固定版解析 + 匿名下载**：`1.0.0` 返回 `download.status=available`；匿名 `GET` 返回 **200**、`application/gzip`；实际 SHA-256 与文件大小（1175）与 resolve 返回值逐字节一致。
- **v1.0.1（multipart put_grant）**：18,877,674 字节 / `ba8420b0…f951`，`partSize=5242880`、`partCount=4`，四片 PUT 均 **200**；按序拼接的摘要与整包摘要完全相同，`formatCheck=passed`，已发布为 default/latest。
- **Issue #1**：原子 resolve 成功，`outcome.kind=applied`、`state=closed`、`stateReason=completed`、`fixedVersionId` 指向 v1.0.1；`get_issue` 复核一致，时间线含 `closed` 事件。
- **清理**：每次 PUT 后立即删除授权文件，目录内无残留；结果 JSON 不含任何凭据字段。

本实例 canonical origin 是 https，故 `downloadUrl` 为 https（模板中的 `http://` 占位不适用）。

```json
{
  "client": "cc",
  "username": "linjian",
  "workId": "wk_hnherinphvfcg3en4ds0",
  "slug": "ga-closeout-cc-20261203t205000",
  "versionV100": "ver_tf5525nqvtt6huka14d0",
  "uploadIdSingle": "up_vevi4ug170ralc4v43og",
  "versionV101": "ver_iu5o7f88ibp4h9ckcsd0",
  "uploadIdMultipart": "up_jim7uvs2ulcbjficrejg",
  "partCount": 4,
  "partSha256": [
    "9711b2817b5aee7a981c89f7121e1fa4e330c9b856b90c5a55c57afd059a88d6",
    "fcc5486c204e4ec451537c5b4a8fd6585fc50fd3908054aa962c39d2dfc53fcc",
    "6a002543811ed990ab8cbe062f96b5f1e198a2e4aae8b1ca7ca0ecf3bd3c0837",
    "1d56bb96482d2be08a5cb63c349177143a8dba127606e7979b3a9493bfbc5b7c"
  ],
  "issueNumber": 1,
  "fixedVersionId": "ver_iu5o7f88ibp4h9ckcsd0",
  "issueStateAfterResolve": "closed",
  "downloadUrl": "https://127.0.0.1:55656/api/packages/linjian/ga-closeout-cc-20261203t205000/1.0.0/dist",
  "downloadSha256Expected": "sha256:b80d7a5bc508615f8ac39c714d88268b03e12d9989d6115bdd191a252a4670d8",
  "downloadSha256Actual": "b80d7a5bc508615f8ac39c714d88268b03e12d9989d6115bdd191a252a4670d8",
  "downloadSize": 1175,
  "blockedStep": null,
  "notes": "全流程成功。上传制品均为 ZIP（PK 头，且根目录含 index.html）。v1.0.0 整包 1477 字节 / sha256 71e0f5d2...22cb，single put_grant PUT 返回 200，create_version formatCheck=passed，发布后 visibility=public，固定版 1.0.0 解析 status=available，匿名 GET 返回 200、content-type=application/gzip，实际摘要与 size 与 resolve 返回值完全一致。v1.0.1 整包 18877674 字节 / sha256 ba8420b0...f951（>10 MiB），multipart partSize=5242880、partCount=4，各片 PUT 均返回 200，分片拼接后摘要与整包一致，complete_upload 后 formatCheck=passed，已发布为 default/latest。Issue #1 以 fixedVersionId=ver_iu5o7f88ibp4h9ckcsd0 原子 resolve，outcome.kind=applied、state=closed、stateReason=completed，get_issue 复核一致。短时授权文件在每次 PUT 后即时删除，工作目录无残留。"
}
```

结果文件已保留在 `/tmp/yaji-ga-closeout-clients-20261203T205000/cc/work/agent-result.json`。