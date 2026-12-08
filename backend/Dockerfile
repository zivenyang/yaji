# 不使用 `# syntax=docker/dockerfile:1` 外部 frontend 镜像：本仓库面向离线/受限网络部署，
# 构建只依赖本地已有的基础镜像，Dockerfile 仅使用内置 frontend 支持的标准语法。
#
# 雅集后端镜像：多阶段构建 yajid（主站/API/OAuth/MCP）、yaji-seed（幂等开发样例）
# 与运维工具 yaji-admin / yaji-backfill-p1 / yaji-migrate-storage / yaji-gc-blobs
# （P1-15：离线备份/迁移/校验/恢复不再依赖宿主机 Go 工具链）。
#
# 默认使用官方镜像；受限网络或离线验收可用 build-arg 换成等价本地镜像，例如：
#   docker build \
#     --build-arg GO_IMAGE=golang-local:1.27 \
#     --build-arg RUNTIME_IMAGE=user-env-base:latest \
#     -t yaji-app:local backend
# docker compose 通过 YAJI_GO_IMAGE / YAJI_RUNTIME_IMAGE 传入同样的参数。
ARG GO_IMAGE=golang:1.27-alpine
ARG RUNTIME_IMAGE=alpine:3.22

# ---------- 构建阶段 ----------
FROM ${GO_IMAGE} AS build
# Go module 代理可覆盖（受限网络可换成企业代理或 https://goproxy.cn）。
ARG GO_PROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GO_PROXY}
WORKDIR /src

# 依赖已 vendor 到 backend/vendor：构建不依赖 Go module proxy，适合离线发行或代理抖动。
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY . .
# 静态二进制：CGO 关闭、可复现路径（-trimpath）；不依赖 glibc，可直接放进 alpine。
RUN CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yajid ./cmd/yajid \
 && CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-seed ./cmd/yaji-seed \
 && CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-admin ./cmd/yaji-admin \
 && CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-backfill-p1 ./cmd/yaji-backfill-p1 \
 && CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-migrate-storage ./cmd/yaji-migrate-storage \
 && CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-gc-blobs ./cmd/yaji-gc-blobs \
 && CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-analytics ./cmd/yaji-analytics \
 && CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-office-convert ./cmd/yaji-office-convert

# ---------- 运行阶段 ----------
FROM ${RUNTIME_IMAGE} AS runtime
# 某些本地/受控运行时基础镜像默认非 root；构建期显式切回 root 完成依赖与用户创建，
# 运行期仍由 USER yaji 降权。
USER root

# 运行镜像已带齐依赖时不做任何安装；缺失时按 apk/apt 补齐。
# git：受限 Git 导入需要；ca-certificates/tzdata：HTTPS 与时间。
RUN set -eux; \
    if command -v apk >/dev/null 2>&1; then \
      missing=""; \
      command -v git >/dev/null 2>&1 || missing="$missing git"; \
      [ -f /etc/ssl/certs/ca-certificates.crt ] || missing="$missing ca-certificates"; \
      [ -d /usr/share/zoneinfo ] || missing="$missing tzdata"; \
      if [ -n "$missing" ]; then apk add --no-cache $missing; fi; \
    elif command -v apt-get >/dev/null 2>&1; then \
      missing=""; \
      command -v git >/dev/null 2>&1 || missing="$missing git"; \
      command -v wget >/dev/null 2>&1 || missing="$missing wget"; \
      [ -d /usr/share/zoneinfo ] || missing="$missing tzdata"; \
      [ -f /etc/ssl/certs/ca-certificates.crt ] || missing="$missing ca-certificates"; \
      if [ -n "$missing" ]; then \
        apt-get update; \
        apt-get install -y --no-install-recommends $missing; \
        rm -rf /var/lib/apt/lists/*; \
      fi; \
    else \
      echo "不支持的运行镜像：需要 apk 或 apt-get" >&2; exit 1; \
    fi

WORKDIR /app
COPY --from=build /out/yajid /out/yaji-seed /out/yaji-admin \
     /out/yaji-backfill-p1 /out/yaji-migrate-storage /out/yaji-gc-blobs /out/yaji-analytics /out/yaji-office-convert /app/

# 非 root 运行；种子与 Git 导入的临时文件写到 /tmp，无需额外可写目录。
RUN set -eux; \
    if command -v apk >/dev/null 2>&1; then \
      addgroup -S yaji && adduser -S -G yaji -h /app -s /sbin/nologin yaji; \
    else \
      groupadd --system yaji && useradd --system --gid yaji --home-dir /app --shell /usr/sbin/nologin yaji; \
    fi; \
    chown -R yaji:yaji /app;     mkdir -p /var/lib/yaji-office;     touch /var/lib/yaji-office/.keep;     chown -R yaji:yaji /var/lib/yaji-office
USER yaji

# 主站 8088、独立预览站 8089；容器内监听 0.0.0.0 才能被 compose 网络访问。
EXPOSE 8088 8089

# 健康检查只访问主站 /healthz（预览站由 smoke 单独验证）。
HEALTHCHECK --interval=5s --timeout=3s --start-period=20s --retries=24 \
  CMD wget -q -O /dev/null http://127.0.0.1:8088/healthz || exit 1

ENTRYPOINT ["/app/yajid"]
