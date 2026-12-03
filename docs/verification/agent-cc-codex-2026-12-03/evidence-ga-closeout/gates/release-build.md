# 发行包构建记录（release-build）

- 命令：`YAJI_RELEASE_VERSION=0.2.0-rc2.20261203 make release-build`
- 退出码：0（构建输出已由 shell 记录，未单独落盘长日志；产物与复核如下）
- 产物：`dist/yaji-release-0.2.0-rc2.20261203-arm64/` + `.tar.gz`
- archive SHA-256：`f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`
- VERSION：`version=0.2.0-rc2.20261203`、`arch=linux/arm64`、`build_mode=build`、`git_commit=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`、`git_dirty=0`、`compose_sha256=5815cb3a…`
- 独立复核：`make release-verify PACKAGE=<解包绝对路径>` PASS（见 `release-verify.log`）；镜像 ID/架构清单见包内 `images.manifest.tsv`。
- 说明：`release-verify.log`、`make-verify.log`、`p4-release-verify.log` 同目录；构建若需重放，按同一命令在干净提交上执行。
