#!/usr/bin/env bash
# ClusterForge: install or update on Linux with one line.
#
#   curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | bash
#
# Running the same line again updates: it keeps your .env (secrets, settings),
# backs up the database, pulls the new images and restarts.
#
# Options (environment variables, e.g. `... | CF_BIND=127.0.0.1 bash`):
#   CF_DIR          install directory                  (default /opt/clusterforge)
#   CF_BIND         address of the web interface       (default 0.0.0.0 = your LAN)
#   CF_LANGUAGE     default interface language, en|nl  (default en)
#   CF_VERSION      image tag for a new install        (default latest)
#   NONINTERACTIVE  1 = ask nothing (installs Docker when it is missing)
#   CF_SKIP_CHECKS  1 = continue below the minimum requirements
#
# Minimum: 2 CPU cores (amd64 or arm64), 1.5 GB RAM, 10 GB free disk, Docker
# with Compose v2. Recommended: 2-4 cores, 2 GB RAM, 20 GB SSD (with every
# optional part: 4 cores, 4 GB, 40 GB).
# Docs: https://docs.jbogaert.be/clusterforge/install/

# Started with `| sh` (dash on Debian/Ubuntu): stop with a clear message instead
# of failing halfway on bash syntax.
if [ -z "${BASH_VERSION:-}" ]; then
  echo "Error: run this installer with bash: curl -fsSL https://docs.jbogaert.be/clusterforge/install.sh | bash" >&2
  exit 1
fi
set -Eeuo pipefail
# Never stop silently: name the line and the command that failed.
on_error() {
  printf '\nError: the installer stopped (exit %s) at line %s: %s\nHelp: https://docs.jbogaert.be/clusterforge/install/\n' "$1" "$2" "$3" >&2
}
trap 'on_error $? $LINENO "$BASH_COMMAND"' ERR

APP=clusterforge
GH_REPO=jbogaert-labs/clusterforge
IMAGE_REPO=${CF_IMAGE_REPO:-ghcr.io/jbogaert-labs/clusterforge-server}
DOCS=https://docs.jbogaert.be/clusterforge/
# compose.yaml comes from the tag of the version that is installed, never
# from main (see release_tag below). CF_COMPOSE_URL overrides it.
COMPOSE_URL=${CF_COMPOSE_URL:-}
DIR=${CF_DIR:-/opt/$APP}

# Measured on a fresh install: ~480 MB RAM after 10 minutes, ~670 MB with data,
# 1.1 GB disk (+ images); core-only values.
# Keep these in step with the requirements table in README.md and docs/install(.nl).md.
MIN_CPU=2
REC_CPU=2
MIN_RAM_MB=1536
REC_RAM_MB=2048
MIN_DISK_GB=10
REC_DISK_GB=20

NONINTERACTIVE=${NONINTERACTIVE:-0}
CF_SKIP_CHECKS=${CF_SKIP_CHECKS:-0}

if [ -t 1 ]; then B=$'\033[1m' G=$'\033[32m' Y=$'\033[33m' R=$'\033[31m' N=$'\033[0m'; else B='' G='' Y='' R='' N=''; fi
say() { printf '%s==>%s %s\n' "$B" "$N" "$*"; }
ok() { printf '  %s✓%s %s\n' "$G" "$N" "$*"; }
warn() { printf '  %s!%s %s\n' "$Y" "$N" "$*" >&2; }
die() {
  printf '%sError:%s %s\n' "$R" "$N" "$*" >&2
  printf 'Help: %sinstall/\n' "$DOCS" >&2
  exit 1
}

# Run as root, through sudo when needed.
SUDO=()
if [ "$(id -u)" -ne 0 ]; then
  command -v sudo >/dev/null 2>&1 || die "run this as root or install sudo"
  SUDO=(sudo)
fi
as_root() { "${SUDO[@]}" "$@"; }

# Questions go to the terminal, also when the script comes through a pipe.
have_tty() { [ "$NONINTERACTIVE" != 1 ] && (: </dev/tty) 2>/dev/null; }

ask_yes() {
  local q=$1 a=
  [ "$NONINTERACTIVE" = 1 ] && return 0
  have_tty || die "$q Cannot ask without a terminal: run again with NONINTERACTIVE=1."
  printf '%s [Y/n] ' "$q" >/dev/tty
  read -r a </dev/tty || a=
  case "$a" in [nN]*) return 1 ;; *) return 0 ;; esac
}

below_min() {
  if [ "$CF_SKIP_CHECKS" = 1 ]; then
    warn "$1 (continuing: CF_SKIP_CHECKS=1)"
  else
    die "$1. Set CF_SKIP_CHECKS=1 to try anyway."
  fi
}

# Free space in GB on the file system that holds $1 (or its nearest parent).
free_gb() {
  local p=$1
  while [ ! -e "$p" ] && [ "$p" != / ]; do p=$(dirname "$p"); done
  df -Pk "$p" | awk 'NR == 2 { printf "%d", $4 / 1048576 }'
}

check_system() {
  say "Checking this machine"
  [ "$(uname -s)" = Linux ] || die "this installer is for Linux; on Windows use install.ps1"

  case "$(uname -m)" in
    x86_64 | amd64) ARCH=amd64 ;;
    aarch64 | arm64) ARCH=arm64 ;;
    *) die "CPU architecture $(uname -m) is not supported (amd64 or arm64 needed)" ;;
  esac
  local cpus
  cpus=$(nproc 2>/dev/null || getconf _NPROCESSORS_ONLN)
  if [ "$cpus" -lt "$MIN_CPU" ]; then
    below_min "$cpus CPU core(s), at least $MIN_CPU needed"
  elif [ "$cpus" -lt "$REC_CPU" ]; then
    warn "$cpus CPU cores ($ARCH); $REC_CPU recommended"
  else
    ok "$cpus CPU cores ($ARCH)"
  fi

  local ram_mb
  ram_mb=$(awk '/^MemTotal:/ { printf "%d", $2 / 1024 }' /proc/meminfo)
  # The kernel keeps part of the memory for itself: a "2 GB" machine reports a bit less.
  if [ "$ram_mb" -lt $((MIN_RAM_MB * 9 / 10)) ]; then
    if [ -e "$DIR/.env" ]; then
      # An existing install keeps running on what it has: warn, never block an update.
      warn "$ram_mb MB RAM; at least $MIN_RAM_MB MB is advised"
    else
      below_min "$ram_mb MB RAM, at least $MIN_RAM_MB MB needed"
    fi
  elif [ "$ram_mb" -lt $((REC_RAM_MB * 9 / 10)) ]; then
    warn "$ram_mb MB RAM; $((REC_RAM_MB / 1024)) GB recommended"
  else
    ok "$ram_mb MB RAM"
  fi

  local paths=("$DIR") p gb
  if command -v docker >/dev/null 2>&1; then
    p=$(as_root docker info -f '{{.DockerRootDir}}' 2>/dev/null || true)
    paths+=("${p:-/var/lib/docker}")
  else
    paths+=(/var/lib/docker)
  fi
  for p in "${paths[@]}"; do
    gb=$(free_gb "$p")
    if [ "$gb" -lt "$MIN_DISK_GB" ]; then
      below_min "$gb GB free for $p, at least $MIN_DISK_GB GB needed"
    elif [ "$gb" -lt "$REC_DISK_GB" ]; then
      warn "$gb GB free for $p; $REC_DISK_GB GB recommended"
    else
      ok "$gb GB free for $p"
    fi
  done
}

ensure_docker() {
  say "Checking Docker"
  if ! command -v docker >/dev/null 2>&1; then
    ask_yes "Docker is not installed. Install it now with the official script (get.docker.com)?" ||
      die "Docker is needed: https://docs.docker.com/engine/install/"
    command -v curl >/dev/null 2>&1 || die "curl is needed to install Docker"
    local gd
    gd=$(mktemp)
    curl -fsSL https://get.docker.com -o "$gd" || die "could not download https://get.docker.com"
    as_root sh "$gd" || die "installing Docker failed; see https://docs.docker.com/engine/install/"
    rm -f "$gd"
    if command -v systemctl >/dev/null 2>&1; then as_root systemctl enable --now docker >/dev/null 2>&1 || true; fi
  fi
  if docker info >/dev/null 2>&1; then
    DOCKER=(docker)
  elif as_root docker info >/dev/null 2>&1; then
    DOCKER=("${SUDO[@]}" docker)
  else
    if grep -qa 'container=lxc' /proc/1/environ 2>/dev/null; then
      die "Docker is installed but does not start inside this LXC container. On the Proxmox host enable the CT options nesting=1 and keyctl=1 (Options > Features), restart the CT and run this line again"
    fi
    die "Docker is installed but not running (try: sudo systemctl start docker)"
  fi
  ok "Docker $("${DOCKER[@]}" version -f '{{.Server.Version}}' 2>/dev/null || echo '?')"

  local v
  v=$("${DOCKER[@]}" compose version --short 2>/dev/null || true)
  case "${v#v}" in
    2.* | [3-9].*) ok "Docker Compose $v" ;;
    *) die "Docker Compose v2 is missing (the 'docker compose' plugin). Install docker-compose-plugin, or Docker with get.docker.com" ;;
  esac
}

dc() { "${DOCKER[@]}" compose --project-directory "$DIR" -f "$DIR/compose.yaml" "$@"; }

envval() { as_root sed -n "s/^$1=//p" "$DIR/.env" | tail -n 1 | tr -d "\"'"; }

secret() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 32
  else
    head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'
  fi
}

host_timezone() {
  local tz=
  if command -v timedatectl >/dev/null 2>&1; then tz=$(timedatectl show -p Timezone --value 2>/dev/null || true); fi
  if [ -z "$tz" ] && [ -f /etc/timezone ]; then tz=$(head -n 1 /etc/timezone); fi
  if [ -z "$tz" ] && [ -L /etc/localtime ]; then tz=$(readlink /etc/localtime | sed 's|.*/zoneinfo/||'); fi
  printf '%s' "${tz:-UTC}"
}

# release_tag is the git tag of the version to install: CF_VERSION, the
# version pinned in an existing .env, or the latest release.
release_tag() {
  local t=${1:-}
  case "$t" in "" | latest) t= ;; esac
  if [ -z "$t" ]; then
    t=$(curl -fsSL "https://api.github.com/repos/$GH_REPO/releases/latest" 2>/dev/null |
      sed -n 's/^ *"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
    [ -n "$t" ] || die "could not look up the latest release on api.github.com; set CF_VERSION=vX.Y.Z and try again"
  fi
  case "$t" in v*) ;; *) t=v$t ;; esac
  printf '%s' "$t" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || die "$t is not a release version (vX.Y.Z)"
  printf '%s' "$t"
}

# record_digest notes the digest of the server image that now runs.
record_digest() {
  local img dg
  img=$(envval CF_IMAGE)
  img=${img:-$IMAGE_REPO:latest}
  dg=$("${DOCKER[@]}" image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' "$img" 2>/dev/null | grep "^${img%:*}@sha256:" | head -n 1) || true
  [ -n "$dg" ] || return 0
  printf '%s %s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$img" "$dg" | as_root tee -a "$DIR/image-digests" >/dev/null
  ok "image $dg"
}

fetch_compose() {
  say "Downloading compose.yaml ($1)"
  local tmp
  tmp=$(mktemp)
  curl -fsSL "$COMPOSE_URL" -o "$tmp" || die "could not download $COMPOSE_URL"
  grep -q '^services:' "$tmp" || die "$COMPOSE_URL is not a compose file"
  as_root mkdir -p "$DIR"
  as_root chmod 0750 "$DIR"
  if as_root test -f "$DIR/compose.yaml" && ! as_root cmp -s "$tmp" "$DIR/compose.yaml"; then
    as_root cp -p "$DIR/compose.yaml" "$DIR/compose.yaml.bak"
  fi
  as_root install -m 0644 "$tmp" "$DIR/compose.yaml"
  rm -f "$tmp"
  # An install from before the one-line installer used docker-compose.yml.
  if as_root test -f "$DIR/docker-compose.yml"; then
    as_root mv "$DIR/docker-compose.yml" "$DIR/docker-compose.yml.bak"
    warn "moved the old docker-compose.yml to docker-compose.yml.bak"
  fi
  ok "$DIR/compose.yaml"
}

# advertise_address is the address agents use: the bind address, or this
# machine's own address when it listens on all interfaces. Empty for a
# loopback bind (reverse proxy on this machine).
advertise_address() {
  case "$1" in
  127.* | localhost | ::1) ;;
  "" | 0.0.0.0)
    local a
    a=$(host_address)
    [ "$a" = localhost ] || printf '%s' "$a"
    ;;
  *) printf '%s' "$1" ;;
  esac
}

write_env() {
  local bind=${CF_BIND:-0.0.0.0} lang=${CF_LANGUAGE:-en} tag=${CF_VERSION:-latest} tmp
  case "$lang" in en | nl) ;; *) die "CF_LANGUAGE must be en or nl" ;; esac
  tmp=$(umask 077 && mktemp)
  cat >"$tmp" <<EOF
# Made by install.sh on $(date -u +%Y-%m-%dT%H:%M:%SZ). Never overwritten by the installer.
# All options: ${DOCS}configuration/
POSTGRES_PASSWORD=$(secret)
# Encrypts stored secrets (Proxmox and Git tokens). Keep a copy OUTSIDE this machine.
CF_MASTER_KEY=$(secret)
CF_IMAGE=$IMAGE_REPO:$tag
# Address of the web interface on this machine. 127.0.0.1 = only through a reverse proxy here.
CF_BIND=$bind
# Address on which the nodes reach this machine. Agents enroll over HTTPS on
# port 8443 with ClusterForge's own certificate key pinned.
CF_NATS_ADVERTISE=$(advertise_address "$bind")
# Set to true once ClusterForge is only used over https (port 8443 or a reverse proxy).
# Sign-ins over the HTTPS port get the Secure flag anyway.
CF_SECURE_COOKIES=false
CF_DEFAULT_LANGUAGE=$lang
TZ=$(host_timezone)
EOF
  as_root install -m 0600 "$tmp" "$DIR/.env"
  rm -f "$tmp"
  ok "$DIR/.env with new random secrets (chmod 600)"
}

backup_db() {
  [ -n "$(dc ps -q --status running postgres 2>/dev/null)" ] || return 0
  say "Backing up the database"
  local f
  f="$DIR/backups/$APP-$(date +%Y%m%d-%H%M%S)-before-update.dump"
  as_root mkdir -p "$DIR/backups"
  as_root chmod 0700 "$DIR/backups"
  if dc exec -T postgres pg_dump -U clusterforge -Fc clusterforge </dev/null | as_root tee "$f" >/dev/null && as_root test -s "$f"; then
    as_root chmod 0600 "$f"
    ok "$f"
    # Keep the five newest.
    as_root sh -c 'ls -1t "$1"/*-before-update.dump 2>/dev/null | tail -n +6 | xargs -r rm -f' sh "$DIR/backups"
  else
    as_root rm -f "$f"
    die "the database backup failed; nothing was changed"
  fi
}

wait_healthy() {
  local i=0 id st
  while [ "$i" -lt 300 ]; do
    id=$(dc ps -q server 2>/dev/null || true)
    st=
    if [ -n "$id" ]; then st=$("${DOCKER[@]}" inspect -f '{{.State.Health.Status}}' "$id" 2>/dev/null || true); fi
    if [ "$st" = healthy ]; then return 0; fi
    sleep 5
    i=$((i + 5))
  done
  return 1
}

host_address() {
  local a=
  if command -v ip >/dev/null 2>&1; then
    a=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{ for (i = 1; i < NF; i++) if ($i == "src") { print $(i + 1); exit } }')
  fi
  [ -n "$a" ] || a=$(hostname -I 2>/dev/null | awk '{ print $1 }')
  printf '%s' "${a:-localhost}"
}

create_admin() {
  local name=
  if ! have_tty; then
    echo "Create the first admin account:"
    echo "  cd $DIR && ${SUDO[*]:+${SUDO[*]} }docker compose exec server clusterforge-server admin create -username admin"
    return 0
  fi
  printf 'Create the first admin account now. Username [admin]: ' >/dev/tty
  read -r name </dev/tty || name=
  dc exec server clusterforge-server admin create -username "${name:-admin}" </dev/tty >/dev/tty 2>&1 ||
    warn "creating the account failed; run: cd $DIR && docker compose exec server clusterforge-server admin create -username admin"
}

main() {
  printf '%sClusterForge installer%s\n' "$B" "$N"
  check_system
  ensure_docker

  local fresh=0
  if as_root test -f "$DIR/.env"; then
    say "Existing install in $DIR: updating (your .env stays as it is)"
  else
    fresh=1
  fi

  local tag
  if [ -n "$COMPOSE_URL" ]; then
    tag=custom
  elif [ "$fresh" = 1 ]; then
    tag=$(release_tag "${CF_VERSION:-}") || exit 1
  else
    local pinned
    pinned=$(envval CF_IMAGE)
    case "$pinned" in "" | *:latest) pinned= ;; *) pinned=${pinned##*:} ;; esac
    tag=$(release_tag "$pinned") || exit 1
  fi
  [ -n "$COMPOSE_URL" ] || COMPOSE_URL=https://raw.githubusercontent.com/$GH_REPO/$tag/compose.yaml
  fetch_compose "$tag"
  if [ "$fresh" = 1 ]; then
    write_env
  else
    local img
    img=$(envval CF_IMAGE)
    case "$img" in
      "" | *:latest) ;;
      *) warn "CF_IMAGE in .env is pinned to $img; set it to $IMAGE_REPO:latest to follow new releases, or update in Settings → About & updates" ;;
    esac
    backup_db
  fi

  say "Pulling images"
  dc pull
  record_digest
  say "Starting ClusterForge"
  dc up -d --remove-orphans
  wait_healthy || die "ClusterForge did not become healthy within 5 minutes; see: cd $DIR && docker compose logs server"
  ok "running"

  if [ "$fresh" = 1 ]; then create_admin; fi

  local bind url host pin
  bind=$(envval CF_BIND)
  case "$bind" in "" | 0.0.0.0) host=$(host_address) ;; *) host=$bind ;; esac
  url="https://$host:8443"
  # The HTTPS listener uses ClusterForge's own certificate; the browser warns
  # once. Compare the key with this pin before you accept it.
  pin=$(dc logs server 2>/dev/null | grep -o '"pin":"sha256//[A-Za-z0-9+/=]*' | tail -n 1 | cut -d'"' -f4)
  echo
  printf '%sClusterForge is ready:%s %s\n' "$G$B" "$N" "$url"
  if [ -n "$pin" ]; then echo "Certificate key (compare before you accept it in the browser): $pin"; fi
  echo "Plain HTTP stays available on http://$host:8080; use it only in a trusted network or behind a reverse proxy with TLS."
  echo "Documentation: $DOCS"
  echo "Files: $DIR (compose.yaml, .env)"
  if [ "$fresh" = 1 ]; then echo "Keep a copy of $DIR/.env outside this machine: it holds CF_MASTER_KEY."; fi
  echo "Update later with the same command, or in Settings → About & updates."
}

main "$@"
