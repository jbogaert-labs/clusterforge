#!/bin/sh
# Scan vóór een publieke release (Jonas 13/12): zoekt in de bestanden die
# git bijhoudt naar geheimen, interne IP-adressen en eigen namen/domeinen.
#
#   scripts/release-scan.sh            samenvatting per soort en per map
#   scripts/release-scan.sh -v         elke vondst met bestand:regel
#
# Eigen patronen (namen, domeinen, hostnamen) staan NIET in de repo, maar in
# .release-scan.local (één ERE-patroon per regel, # = commentaar). Zonder
# dat bestand zoekt het script alleen naar geheimen en interne adressen.
# Afsluitcode 1 als er een vermoedelijk geheim is.
set -u
cd "$(git rev-parse --show-toplevel)" || exit 2
VERBOSE=0
[ "${1:-}" = -v ] && VERBOSE=1

files=$(mktemp)
git ls-files | grep -vE '(^|/)(node_modules|pnpm-lock\.yaml|go\.sum)|\.(png|jpg|jpeg|gif|ico|pdf|woff2?)$' > "$files"

scan() { # soort patroon
  hits=$(xargs -d '\n' grep -nIE -- "$2" < "$files" 2>/dev/null || true)
  n=$(printf '%s' "$hits" | grep -c . || true)
  printf '\n## %s: %s regels\n' "$1" "$n"
  [ "$n" = 0 ] && return 0
  printf '%s\n' "$hits" | cut -d: -f1 | awk -F/ '{print ($2 ? $1"/"$2 : $1)}' | sort | uniq -c | sort -rn | head -15
  [ "$VERBOSE" = 1 ] && printf '%s\n' "$hits" | cut -c1-220
  return 0
}

secrets='-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|sk-ant-[A-Za-z0-9_-]{20,}|sk-[A-Za-z0-9]{40,}|cf[ia]_[A-Za-z0-9]{24,}'
echo "# Release-scan $(git rev-parse --short HEAD)"
scan "Vermoedelijke geheimen" "$secrets"
nsecret=$(xargs -d '\n' grep -lIE -- "$secrets" < "$files" 2>/dev/null | grep -vc '_test\.go$' || true)
# RFC 1918 zonder de documentatienetten (192.0.2/24, 198.51.100/24, 203.0.113/24).
scan "Interne IP-adressen (192.168.x.x)" '192\.168\.[0-9]{1,3}\.[0-9]{1,3}'
scan "Interne IP-adressen (172.16-31.x.x)" '172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}'
if [ -f .release-scan.local ]; then
  grep -vE '^\s*(#|$)' .release-scan.local | while IFS= read -r p; do scan "Eigen patroon: $p" "$p"; done
else
  printf '\n(geen .release-scan.local: eigen namen en domeinen niet gezocht)\n'
fi
rm -f "$files"
if [ "${nsecret:-0}" -gt 0 ]; then
  printf '\nFOUT: %s bestand(en) buiten tests met een vermoedelijk geheim; zie -v.\n' "$nsecret"
  exit 1
fi
