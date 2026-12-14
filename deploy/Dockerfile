# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

# Go cross-compileert; zo draait de build voor arm64 niet onder emulatie.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/out/ ./internal/webui/dist/
ARG VERSION=dev
# Over & updates (13/12): commit en builddatum (RFC 3339) in de binary.
ARG COMMIT=
ARG BUILD_DATE=
ARG TARGETOS=linux
ARG TARGETARCH
# Op een LXC met weinig geheugen: CF_BUILD_GOFLAGS en CF_BUILD_GOGC in deploy/.env
# (zie Bijwerken in docs/install-proxmox-lxc.md). Leeg = de standaard van Go.
ARG GOFLAGS=
ARG GOGC=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}" -o /out/clusterforge-server ./cmd/clusterforge-server
# De server biedt de agent aan om te downloaden: Linux amd64 en arm64, en
# FreeBSD amd64 voor OPNsense (fase 34).
RUN for target in linux-amd64 linux-arm64 freebsd-amd64; do \
      os=$(echo $target | cut -d- -f1); arch=$(echo $target | cut -d- -f2); \
      CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/agents/cf-agent-$target ./cmd/cf-agent && \
      (cd /out/agents && sha256sum cf-agent-$target > cf-agent-$target.sha256) || exit 1; \
    done
# Ondertekenen (14/12): cf-agent.manifest (versie, protocol, sha256) met een
# minisign-handtekening. De geheime sleutel komt alleen als BuildKit-geheim
# binnen (cf_agent_signing_key, uit het GitHub-geheim CF_AGENT_SIGNING_KEY) en
# belandt in geen enkele laag. Zonder geheim: alleen het manifest, niet
# ondertekend; met SIGN_REQUIRE=1 (release) is dat een fout.
ARG SIGN_REQUIRE=
RUN CGO_ENABLED=0 GOOS= GOARCH= go build -trimpath -o /tmp/cf-release-sign ./cmd/cf-release-sign
RUN --mount=type=secret,id=cf_agent_signing_key,env=CF_AGENT_SIGNING_KEY \
    --mount=type=secret,id=cf_agent_signing_password,env=CF_AGENT_SIGNING_PASSWORD \
    /tmp/cf-release-sign agents -dir /out/agents -version "${VERSION}" ${SIGN_REQUIRE:+-require}
# De map die de server met de scannercontainer deelt (aanmeldbestand).
RUN mkdir -p /out/scanner

# De scannercontainer (fase 27, profiel scanner in docker-compose.yml): een
# cf-agent met nmap op Debian 13. Hij meldt zich aan met het bestand dat
# "Scannercontainer koppelen" in de gedeelde map zet, en scant alleen binnen
# de eigen scopes. Bouwen: --target scanner.
FROM debian:13-slim AS scanner
ARG TARGETARCH
RUN apt-get update \
 && apt-get install -y --no-install-recommends nmap ca-certificates \
 && rm -rf /var/lib/apt/lists/*
COPY --from=server /out/agents/cf-agent-linux-${TARGETARCH} /usr/local/bin/cf-agent
ENTRYPOINT ["/usr/local/bin/cf-agent"]
CMD ["run"]

# Alleen de agents (met manifest en handtekening), voor de bijlagen van een
# GitHub Release: --target agents --output type=local,dest=...
FROM scratch AS agents
COPY --from=server /out/agents/ /

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/clusterforge-server /usr/local/bin/clusterforge-server
COPY --from=server /out/agents/ /usr/share/clusterforge/agents/
# Het compose-bestand van deze versie (images, niet bouwen): bijwerken vanuit
# de webinterface zet het op de host als die geen git-checkout heeft (fase 45).
# Hetzelfde bestand als dat van de 1-regel-installatie (compose.yaml).
COPY compose.yaml /usr/share/clusterforge/deploy/docker-compose.yml
COPY deploy/.env.example /usr/share/clusterforge/deploy/.env.example
COPY --from=server --chown=65532:65532 /out/scanner /var/lib/clusterforge/scanner
# 8080: webinterface en API (achter je reverse proxy). 4222: NATS voor de agents.
EXPOSE 8080 4222
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/clusterforge-server"]
CMD ["serve"]
