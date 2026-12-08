# LibreOffice conversion sidecar. Build requires network access for Debian
# packages; the production/offline path is to replace BASE_IMAGE with an
# internal image already containing LibreOffice.
ARG APP_IMAGE=yaji-app:local
ARG BASE_IMAGE=node:20-slim
FROM ${APP_IMAGE} AS app
FROM ${BASE_IMAGE}

# APT_MIRROR can point at an internal/regional Debian mirror for faster builds.
ARG APT_MIRROR=deb.debian.org
ARG DEBIAN_FRONTEND=noninteractive
RUN if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
      sed -i "s#deb.debian.org#${APT_MIRROR}#g" /etc/apt/sources.list.d/debian.sources; \
    fi \
 && apt-get update \
 && apt-get install -y --no-install-recommends \
      libreoffice-core libreoffice-writer libreoffice-calc libreoffice-impress \
      fonts-liberation fonts-noto-cjk ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/*

COPY --from=app /app/yaji-office-convert /app/yaji-office-convert

RUN useradd --system --uid 10001 --home-dir /tmp --shell /usr/sbin/nologin yaji
USER 10001
WORKDIR /app
ENV HOME=/tmp \
    YAJI_OFFICE_CONVERTER_BIN=/usr/bin/soffice
ENTRYPOINT ["/app/yaji-office-convert", "-watch", "30s", "-limit", "10"]
