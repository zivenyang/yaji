# 不使用 `# syntax=docker/dockerfile:1` 外部 frontend 镜像：本仓库面向离线/受限网络部署，
# 构建只依赖本地已有的基础镜像，Dockerfile 仅使用内置 frontend 支持的标准语法。
#
# 雅集 Web 镜像：Node + pnpm 构建 SPA，nginx 提供静态资源并把同源 API/MCP 反代到 app。
#
# 默认使用官方镜像；受限网络或离线验收可换成等价本地镜像（docker compose 通过
# YAJI_NODE_IMAGE / YAJI_NGINX_IMAGE 传入）：
#   docker build --build-arg NODE_IMAGE=node:20-slim --build-arg NGINX_IMAGE=nginx:alpine \
#     -t yaji-frontend:local web
ARG NODE_IMAGE=node:24-alpine
ARG NGINX_IMAGE=nginx:alpine

# ---------- 构建阶段 ----------
FROM ${NODE_IMAGE} AS build
WORKDIR /app

# npm registry 可覆盖（受限网络可换成企业镜像，如 https://registry.npmmirror.com）。
ARG NPM_REGISTRY=
RUN if [ -n "$NPM_REGISTRY" ]; then npm config set registry "$NPM_REGISTRY"; fi

# 固定 pnpm 版本（package.json 的 packageManager 同为 10.12.4）。
# 用 npm 安装避免 corepack 在部分镜像里需要额外下载/签名的失败面。
RUN npm install --global pnpm@10.12.4

# 依赖清单单独一层，锁文件不变时可复用安装缓存。
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY . .
RUN pnpm build

# ---------- 运行阶段 ----------
FROM ${NGINX_IMAGE} AS runtime

# 替换官方默认站点：SPA + 反向代理配置见 web/nginx.conf。
# P4：把配置放到官方 nginx 镜像的模板目录，由 docker-entrypoint 在启动时用
# YAJI_PREVIEW_ORIGIN 等环境变量 envsubst 生成 /etc/nginx/conf.d/default.conf。
# 这样 CSP 的 frame-src 能精确包含部署方真实的预览站 origin（运行期配置），
# 而不是在静态文件里无从得知。容器根文件系统只读时，conf.d 挂 tmpfs 供生成。
COPY nginx.conf /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
# nginx worker 以非 root 用户读取静态文件；避免构建上下文中的 0600 权限导致 /llms.txt 403。
RUN chmod -R a+rX /usr/share/nginx/html

EXPOSE 80

# 只检查静态站点可服务；/healthz 的端到端检查由 scripts/docker-smoke.sh 覆盖。
HEALTHCHECK --interval=5s --timeout=3s --start-period=5s --retries=12 \
  CMD wget -q -O /dev/null http://127.0.0.1/ || exit 1
