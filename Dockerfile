# syntax=docker/dockerfile:1
# Docklet: one static Go binary with the web UI embedded, plus Docker's own CLI and
# Compose plugin for the Run dialog and redeploys.
# Multi-arch: the web and Go stages run on the build machine's own platform and
# cross-compile; only the small final stage runs per target platform.

# Pinned; the CLI talks to older engines by negotiating the API version.
# Buildx stays out (64 MB more): Docklet doesn't build images.
FROM docker:29.4-cli AS dockercli

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/
COPY --from=web /src/web/dist ./web/dist
# COMMIT and DATE (YYYY-MM-DD) show on Settings · About; without them it says "development build".
ARG TARGETOS TARGETARCH VERSION=dev COMMIT= DATE=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X docklet/internal/version.Version=${VERSION} -X docklet/internal/version.Commit=${COMMIT} -X docklet/internal/version.Date=${DATE}" \
      -o /out/docklet ./cmd/docklet

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata
COPY --from=dockercli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=dockercli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
COPY --from=server /out/docklet /usr/local/bin/docklet
ENV DOCKLET_ADDR=:9000 \
    DOCKLET_STATE=/state
VOLUME /state
EXPOSE 9000
# Runs as root: it needs the Docker socket, whose group differs from host to host.
# The panel answers /api/health. An agent (`docklet agent`) serves no port: it keeps
# /tmp/docklet-agent-alive fresh while connected to its panel, and is unhealthy once
# that's two minutes old.
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s \
  CMD if [ -e /tmp/docklet-agent-alive ]; then test -n "$(find /tmp/docklet-agent-alive -mmin -2)"; \
      else wget -qO- "http://127.0.0.1:${DOCKLET_ADDR##*:}/api/health" >/dev/null; fi || exit 1
ENTRYPOINT ["docklet"]
