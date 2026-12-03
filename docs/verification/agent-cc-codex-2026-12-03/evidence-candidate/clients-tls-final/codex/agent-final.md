```json
{
  "client": "codex",
  "username": "linjian",
  "workId": "wk_8rrquh8tc4sp64l8f9t0",
  "slug": "agent-tls-e2e-codex-20261203t090237z",
  "versionV100": "ver_jhhi93bvpkfo9tvnr8i0",
  "uploadIdSingle": "up_4i27ar68br9d4j7liui0",
  "versionV101": "ver_mekcsqr0eancoh9abfeg",
  "uploadIdMultipart": "up_nq3v7fclq26j11oae6h0",
  "partCount": 4,
  "partSha256": [
    "54dd6cde7f6ebb4d6c969ee72f3efcce819499a629bb94a096bf9b6df7171338",
    "521a44539a642eba1a3d2ed960d19da41d9eba299cfe5c1526d0f4c698a3cfb8",
    "8988d3ac19134912a656dad70a32b0cc14ad8ba14310ccf530d83cf54e813325",
    "efdb239875a7af31341fd52a942633a0d3ade8f52e44e2a9b43bc6d9359fa5ba"
  ],
  "issueNumber": 1,
  "fixedVersionId": "ver_mekcsqr0eancoh9abfeg",
  "issueStateAfterResolve": "closed",
  "downloadUrl": "https://127.0.0.1:53228/api/packages/linjian/agent-tls-e2e-codex-20261203t090237z/1.0.0/dist",
  "downloadSha256Expected": "sha256:b355cd627d969150bb33714144acd40a9adc31d586b504f67fdf3d627b00ccfc",
  "downloadSha256Actual": "b355cd627d969150bb33714144acd40a9adc31d586b504f67fdf3d627b00ccfc",
  "downloadSize": 545,
  "blockedStep": null,
  "notes": "Confirmed role member and scopes yaji:read, yaji:social, yaji:feedback, yaji:publish. The slug was taken from object.packageName because create_work did not return object.slug. The 781-byte single ZIP and all four parts of the 18875690-byte multipart ZIP returned HTTP 200. Both versions were published and the work is public. Anonymous HTTPS GET of the fixed v1.0.0 distribution (tgz-v1) returned HTTP 200 and matched SHA-256 and size. Issue #1 (iss_6equufnrethr6i0fpsi0) was atomically resolved and re-read as closed with v1.0.1 as the fix."
}
```