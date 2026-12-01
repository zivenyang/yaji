# 协议冲突夹具

该包同时包含：
- `package.json` 的 `license: "MIT"`
- `LICENSE` 文件（Apache-2.0 文本）

公开发布前应返回 `409 legal_confirmation_required` / `license_conflict` 并并列展示候选；
作者手动选择后以 `source=user` 为准，原始 `LICENSE` 文件保留在包内。
