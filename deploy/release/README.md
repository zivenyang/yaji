# 雅集内网离线发行包（首版）

本目录是离线包的内容布局；实际包由 `scripts/release-build.sh` 生成到 `dist/`。

## 包含

| 文件 | 用途 |
|---|---|
| `images.tar.gz` | 预打包运行镜像（app、frontend、PostgreSQL、RustFS），目标端 `docker load` 后使用 |
| `docker-compose.yml` | 仅使用预载镜像；`pull_policy: never`；不构建、不 seed |
| `yaji.env.example` | 无秘密配置模板；复制为 `yaji.env` 填写 |
| `install.sh` | 校验 SHA-256、检查预载镜像、启动并等待健康 |
| `admin-init.sh` | 受控首次管理员初始化（密码文件，无默认密码） |
| `backup.sh` / `restore.sh` | 短暂停写的一致备份与空实例恢复 |
| `images.manifest.tsv` | 镜像、digest、架构、角色 |
| `images.manifest.md` | 可读镜像清单与构建来源 |
| `SHA256SUMS` | 包内文件校验和 |
| `ca/empty-ca.pem` | 未配置内网 CA 时的空占位；真实 CA 由运维放入 `ca/` |
| `VERSION` | 发行版本（含实测架构） |

不包含：真实密钥、目录密码、管理员密码、测试 CA/私钥、数据库/对象备份数据、开发样例账号。

## 目标端安装（无公网）

```sh
tar xzf yaji-release-<version>-linux-arm64.tar.gz
cd yaji-release-<version>-linux-arm64

# 1) 预载镜像（唯一需要“外部介质”的步骤；之后不再联网）
docker load -i images.tar.gz

# 2) 配置（秘密由运维从受控渠道注入）
cp yaji.env.example yaji.env
chmod 600 yaji.env
vi yaji.env     # 替换全部 CHANGE_ME；填真实 origin/CA/LDAP/Git 配置

# 3) 启动（不构建、不拉取、不装依赖、不 seed）
bash install.sh --env yaji.env

# 4) 首次管理员（显式、一次性；密码由受控渠道提供，不用默认密码）
printf '%s' '<受控密码>' > /tmp/yaji-admin-password
chmod 600 /tmp/yaji-admin-password
bash admin-init.sh --env yaji.env --password-file /tmp/yaji-admin-password
shred -u /tmp/yaji-admin-password 2>/dev/null || rm -f /tmp/yaji-admin-password
```

正式环境必须由反向代理/负载均衡提供 TLS；`YAJI_PUBLIC_ORIGIN`、`YAJI_PREVIEW_BASE_URL` 必须与浏览器实际地址一致，且主站与预览站不同 host。

## 备份 / 恢复

```sh
# 短暂停写：脚本停止 app/frontend（必要时 rustfs），导出 PostgreSQL 与 RustFS 卷，
# 完成后恢复服务。备份目录必须在运维控制的位置，不放进 Git 或本发行包。
bash backup.sh --env yaji.env --out /srv/yaji-backup/2026-11-30

# 恢复到空实例：使用新的 project 名/端口/卷；不要覆盖原实例。
bash restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-11-30 --project yaji-restore
```

备份包含数据库与对象数据，属于敏感数据；密钥/目录密码单独保管，恢复时由运维重新注入。

## 断网证据

`docker load` 与容器启动成功不等于断网。验收记录（见交付文档）会在隔离 Docker 网络中阻断服务端与验收端的公网访问，并保留 `ip route` / DNS / 外部请求失败证据，以及内网 DNS、CA 与测试服务可达证据。

## 已知边界

- 首版内网交付；公网 Git、外部 OAuth2/OIDC 绑定、真实组织 LDAP/AD 联调、真实模型客户端现场审批仍待后续/现场验收。
- 预览站与主站必须不同 host；本地回环地址的自动别名仅用于开发。
- 管理员初始化的密码文件权限、备份目录权限与 CA 私钥保管由运维负责。
