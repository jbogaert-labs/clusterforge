#!/bin/sh
# Manual scan before a release: searches the files git tracks for secrets,
# private IP addresses and your own names/domains. CI runs gitleaks and
# scripts/lekscan.sh; this script adds your private patterns.
#
#   scripts/release-scan.sh            summary per kind and per folder
#   scripts/release-scan.sh -v         every finding as file:line
#
# Private patterns (names, domains, hostnames) are NOT in the repository but
# in .release-scan.local (one ERE pattern per line, # = comment). Without
# that file the script only looks for secrets and private addresses.
# Exit code 1 when there is a likely secret.
set -u
cd "$(git rev-parse --show-toplevel)" || exit 2
VERBOSE=0
[ "${1:-}" = -v ] && VERBOSE=1

files=$(mktemp)
git ls-files | grep -vE '(^|/)(node_modules|pnpm-lock\.yaml|go\.sum)|\.(png|jpg|jpeg|gif|ico|pdf|woff2?)$' > "$files"

scan() { # soort patroon
  hits=$(xargs -d '\n' grep -nIE -- "$2" < "$files" 2>/dev/null || true)
  n=$(printf '%s' "$hits" | grep -c . || true)
  printf '\n## %s: %s lines\n' "$1" "$n"
  [ "$n" = 0 ] && return 0
  printf '%s\n' "$hits" | cut -d: -f1 | awk -F/ '{print ($2 ? $1"/"$2 : $1)}' | sort | uniq -c | sort -rn | head -15
  [ "$VERBOSE" = 1 ] && printf '%s\n' "$hits" | cut -c1-220
  return 0
}

secrets='-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|sk-ant-[A-Za-z0-9_-]{20,}|sk-[A-Za-z0-9]{40,}|cf[ia]_[A-Za-z0-9]{24,}'
echo "# Release-scan $(git rev-parse --short HEAD)"
scan "Likely secrets" "$secrets"
nsecret=$(xargs -d '\n' grep -lIE -- "$secrets" < "$files" 2>/dev/null | grep -vc '_test\.go$' || true)
# RFC 1918, without the documentation networks (192.0.2/24, 198.51.100/24, 203.0.113/24).
scan "Private IP addresses (192.168.x.x)" '192\.168\.[0-9]{1,3}\.[0-9]{1,3}'
scan "Private IP addresses (172.16-31.x.x)" '172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}'
if [ -f .release-scan.local ]; then
  grep -vE '^\s*(#|$)' .release-scan.local | while IFS= read -r p; do scan "Private pattern: $p" "$p"; done
else
  printf '\n(no .release-scan.local: own names and domains not searched)\n'
fi
rm -f "$files"
if [ "${nsecret:-0}" -gt 0 ]; then
  printf '\nERROR: %s file(s) outside tests with a likely secret; see -v.\n' "$nsecret"
  exit 1
fi
