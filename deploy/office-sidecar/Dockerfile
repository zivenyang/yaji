# LibreOffice conversion sidecar. Build requires network access for Debian
# packages; the production/offline path is to replace BASE_IMAGE with an
# internal image already containing LibreOffice.
ARG APP_IMAGE=yaji-app:local
FROM ${APP_IMAGE} AS app

ARG BASE_IMAGE=node:20-slim
FROM ${BASE_IMAGE}

ARG DEBIAN_FRONTEND=noninteractive
RUN apt-get update \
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
