# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

# Go cross-compiles, so the arm64 build does not run under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/out/ ./internal/webui/dist/
ARG VERSION=dev
# About & updates: commit and build date (RFC 3339) in the binary.
ARG COMMIT=
ARG BUILD_DATE=
ARG TARGETOS=linux
ARG TARGETARCH
# On an LXC with little memory: CF_BUILD_GOFLAGS and CF_BUILD_GOGC in deploy/.env.
# Empty = the Go default.
ARG GOFLAGS=
ARG GOGC=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}" -o /out/clusterforge-server ./cmd/clusterforge-server
# The server offers the agent for download: Linux amd64 and arm64, and
# FreeBSD amd64 for OPNsense.
RUN for target in linux-amd64 linux-arm64 freebsd-amd64; do \
      os=$(echo $target | cut -d- -f1); arch=$(echo $target | cut -d- -f2); \
      CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/agents/cf-agent-$target ./cmd/cf-agent && \
      (cd /out/agents && sha256sum cf-agent-$target > cf-agent-$target.sha256) || exit 1; \
    done
# The monitoring agent for Windows machines without the ClusterForge agent.
RUN CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/agents/cf-monagent-windows-amd64.exe ./cmd/cf-monagent && \
    (cd /out/agents && sha256sum cf-monagent-windows-amd64.exe > cf-monagent-windows-amd64.exe.sha256)
# Signing: cf-agent.manifest (version, protocol, sha256) with a minisign
# signature. The secret key only comes in as a BuildKit secret
# (cf_agent_signing_key, from the GitHub secret CF_AGENT_SIGNING_KEY) and ends
# up in no layer. Without the secret: only the manifest, unsigned; with
# SIGN_REQUIRE=1 (release) that is an error.
ARG SIGN_REQUIRE=
RUN CGO_ENABLED=0 GOOS= GOARCH= go build -trimpath -o /tmp/cf-release-sign ./cmd/cf-release-sign
RUN --mount=type=secret,id=cf_agent_signing_key,env=CF_AGENT_SIGNING_KEY \
    --mount=type=secret,id=cf_agent_signing_password,env=CF_AGENT_SIGNING_PASSWORD \
    /tmp/cf-release-sign agents -dir /out/agents -version "${VERSION}" ${SIGN_REQUIRE:+-require}
# The folder the server shares with the scanner container (enrolment file).
RUN mkdir -p /out/scanner /out/monproxy

# The scanner container (profile scanner in docker-compose.yml): a cf-agent
# with nmap on Debian 13. It enrols with the file that "Link scanner
# container" puts in the shared folder, and only scans within your own
# scopes. Build: --target scanner.
FROM debian:13-slim AS scanner
ARG TARGETARCH
RUN apt-get update \
 && apt-get install -y --no-install-recommends nmap ca-certificates \
 && rm -rf /var/lib/apt/lists/*
COPY --from=server /out/agents/cf-agent-linux-${TARGETARCH} /usr/local/bin/cf-agent
ENTRYPOINT ["/usr/local/bin/cf-agent"]
CMD ["run"]

# Only the agents (with manifest and signature), for the assets of a GitHub
# release: --target agents --output type=local,dest=...
FROM scratch AS agents
COPY --from=server /out/agents/ /

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/clusterforge-server /usr/local/bin/clusterforge-server
COPY --from=server /out/agents/ /usr/share/clusterforge/agents/
# The compose file of this version (images, no build): updating from the web
# interface puts it on the host when the host has no git checkout. The same
# file as the one-line install uses (compose.yaml).
COPY compose.yaml /usr/share/clusterforge/deploy/docker-compose.yml
COPY deploy/.env.example /usr/share/clusterforge/deploy/.env.example
COPY --from=server --chown=65532:65532 /out/scanner /var/lib/clusterforge/scanner
# State of the monitoring proxy (own key, NATS certificate); a named volume
# there starts with this owner.
COPY --from=server --chown=65532:65532 /out/monproxy /var/lib/cf-monproxy
# 8080: web interface and API (behind your reverse proxy). 4222: NATS for the agents.
EXPOSE 8080 4222
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/clusterforge-server"]
CMD ["serve"]
