全部步骤已在真实网络下通过 MCP 工具 + Bash 完成，无阻塞项。

**关键校验结果**
- 身份：`linjian`（member，scope 仅 read/social/feedback/publish）
- 单包 v1.0.0：ZIP 1175 B（`PK` 头，根含 `index.html`），PUT 200 → 发布 → 固定版 resolve 1.0.0，匿名下载 HTTP 200，SHA-256 与 889 B 大小完全一致
- 分片 v1.0.1：ZIP 18,876,722 B（> 10 MiB，5 文件），partCount=4（5 MiB×3 + 3,148,082 B），四片均单独签发授权并 PUT 200，本地重组 SHA 与整包一致；发布后额外匿名下载 dist 复核，18,879,229 B 且 SHA 匹配
- Issue #1：原子 resolve 返回 `outcome.kind=applied` / `state=closed` / `fixedVersionId` 正确，`get_issue` 复核一致
- 每次 PUT 后立即删除 600 权限的授权临时文件，结果文件已扫描确认不含任何凭据或请求头字段

```json
{
  "client": "cc",
  "username": "linjian",
  "workId": "wk_6lkub6jsfpaa3ughk75g",
  "slug": "ga-closeout-cc-20261203t200640",
  "versionV100": "ver_n1tcf3c6sm2bqrm4v02g",
  "uploadIdSingle": "up_gddkn48nvv45dlfmtlog",
  "versionV101": "ver_99dlg31t7gnevdu23690",
  "uploadIdMultipart": "up_7k9mebmnt4vcs5htv5r0",
  "partCount": 4,
  "partSha256": [
    "65111357112a686672a4cd24fe17792069e770b995f038e8008e4ca61d03d375",
    "84c8f5e5d8920d12d1540af68da226b85d63feb515538aeca06fca640bb0857c",
    "13e833b3b00523d4f6339183304221a437249543c2bf8fdbf129a79b8bb2e4db",
    "b596906b23345b32135b9fd6fa1f3a57978f7c99483b0ed53739f9b7a58d0b4e"
  ],
  "issueNumber": 1,
  "fixedVersionId": "ver_99dlg31t7gnevdu23690",
  "issueStateAfterResolve": "closed",
  "downloadUrl": "https://127.0.0.1:62612/api/packages/linjian/ga-closeout-cc-20261203t200640/1.0.0/dist",
  "downloadSha256Expected": "sha256:71a771fe050545f36cf1de1850c45d1c34a5726ad44543dbcdbfae8df8a45e2b",
  "downloadSha256Actual": "71a771fe050545f36cf1de1850c45d1c34a5726ad44543dbcdbfae8df8a45e2b",
  "downloadSize": 889,
  "blockedStep": null,
  "notes": "账号 linjian（member，scope：yaji:read/social/feedback/publish）。v1.0.0 为单包 ZIP（1175 B，PK 头，根含 index.html），put_grant PUT 返回 200，发布后 resolve 1.0.0 匿名下载 HTTP 200，SHA-256 与大小（889 B）完全一致。v1.0.1 为 multipart ZIP（18876722 B > 10 MiB，5 个文件），partCount=4（5 MiB/5 MiB/5 MiB/3148082 B），每片签发新 grant 并 PUT 均返回 200，本地重组 SHA 与整包一致；完成后发布 v1.0.1，并额外对 1.0.1 dist 做匿名下载复核（18879229 B，SHA 匹配）。Issue #1 以原子 resolve 关闭，outcome.kind=applied、state=closed，fixedVersionId 正确，get_issue 复核一致。所有短时 PUT 凭据仅写入 600 权限临时文件并在每次 PUT 后立即删除，本文件不含任何凭据材料。"
}
```