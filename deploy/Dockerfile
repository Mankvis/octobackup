FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS builder
WORKDIR /src
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=0.4.0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags webui -trimpath \
    -ldflags="-s -w -X github.com/Mankvis/octobackup/internal/version.Number=${VERSION}" \
    -o /octobackup ./cmd/octobackup

FROM alpine:3.21
ARG VERSION=0.4.0
ARG REVISION=unknown
LABEL org.opencontainers.image.title="octobackup" \
      org.opencontainers.image.description="Self-hosted Git repository backup service" \
      org.opencontainers.image.source="https://github.com/Mankvis/octobackup" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
RUN apk add --no-cache git git-lfs rclone ca-certificates tzdata \
    && adduser -D -u 1000 octo \
    && mkdir -p /data /config \
    && chown -R octo:octo /data /config
COPY --from=builder /octobackup /usr/local/bin/octobackup
USER octo
# Convenience for interactive `docker exec` debugging as octo; runtime git commands pass `-c safe.directory=<dir>` directly.
RUN git config --global --add safe.directory '*'
VOLUME ["/data", "/config"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["octobackup"]
CMD ["serve", "--config", "/config/config.yaml"]
