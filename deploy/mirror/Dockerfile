# 雅集只读 Registry 镜像（yaji-mirror）容器镜像。
#
# 仅构建独立只读镜像二进制；不包含网站、数据库、用户/社交/统计或私有内容。
# 构建上下文是 backend/（复用其 vendor 与 go.mod，不新增依赖、不依赖 module proxy）。
# 默认使用官方镜像；受限网络或离线验收可用 build-arg 换成等价本地镜像，例如：
#   docker build --build-arg GO_IMAGE=golang-local:1.27 --build-arg RUNTIME_IMAGE=alpine:3.22 \
#     -f deploy/mirror/Dockerfile -t yaji-mirror:local backend
ARG GO_IMAGE=golang:1.27-alpine
ARG RUNTIME_IMAGE=alpine:3.22

# ---------- 构建阶段 ----------
FROM ${GO_IMAGE} AS build
ARG GO_PROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GO_PROXY}
WORKDIR /src

# 依赖已 vendor 到 backend/vendor：构建不依赖 Go module proxy，适合离线发行。
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY . .
RUN CGO_ENABLED=0 GOOS=linux \
      go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /out/yaji-mirror ./cmd/yaji-mirror

# ---------- 运行阶段 ----------
FROM ${RUNTIME_IMAGE} AS runtime

# 只需要 CA 证书（HTTPS origin 校验）与时区；不装 git/编译器。
RUN set -eux; \
    if command -v apk >/dev/null 2>&1; then \
      apk add --no-cache ca-certificates tzdata; \
    elif command -v apt-get >/dev/null 2>&1; then \
      apt-get update; \
      apt-get install -y --no-install-recommends ca-certificates tzdata; \
      rm -rf /var/lib/apt/lists/*; \
    else \
      echo "不支持的运行镜像：需要 apk 或 apt-get" >&2; exit 1; \
    fi

WORKDIR /app
COPY --from=build /out/yaji-mirror /app/yaji-mirror

# 非 root 运行；缓存目录随镜像创建，命名卷首次挂载会继承该目录属主。
RUN set -eux; \
    if command -v apk >/dev/null 2>&1; then \
      addgroup -S yaji && adduser -S -G yaji -h /app -s /sbin/nologin yaji; \
    else \
      groupadd --system yaji && useradd --system --gid yaji --home-dir /app --shell /usr/sbin/nologin yaji; \
    fi; \
    mkdir -p /var/lib/yaji-mirror; \
    chown -R yaji:yaji /app /var/lib/yaji-mirror
USER yaji

ENV YAJI_MIRROR_ADDR=0.0.0.0:8089 \
    YAJI_MIRROR_CACHE_DIR=/var/lib/yaji-mirror

EXPOSE 8089

HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=12 \
  CMD wget -q -O /dev/null http://127.0.0.1:8089/healthz || exit 1

ENTRYPOINT ["/app/yaji-mirror"]
