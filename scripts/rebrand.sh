#!/bin/sh
# Bij de publieke release (pas op Jonas' teken): zet de eigenaar en de naam
# van de repository om in de Go-modulenaam, de image-namen en de links.
#
#   scripts/rebrand.sh <nieuwe-eigenaar> [<nieuwe-repo>]
#
# Draait op een schone werkboom; controleer daarna met `git diff --stat`,
# `go build ./...` en scripts/release-scan.sh.
set -eu
cd "$(git rev-parse --show-toplevel)"
[ $# -ge 1 ] || { echo "gebruik: $0 <eigenaar> [<repo>]" >&2; exit 2; }
git diff --quiet || { echo "de werkboom is niet schoon" >&2; exit 1; }
NEW_OWNER=$1
NEW_REPO=${2:-ClusterForge}
OLD_MODULE=$(sed -n 's/^module //p' go.mod)
OLD_OWNER=$(echo "$OLD_MODULE" | cut -d/ -f2)
OLD_REPO=$(echo "$OLD_MODULE" | cut -d/ -f3)
lower() { echo "$1" | tr '[:upper:]' '[:lower:]'; }
NEW_MODULE="github.com/$NEW_OWNER/$(lower "$NEW_REPO")"

git ls-files -z | xargs -0 grep -lIE "$OLD_OWNER|$(lower "$OLD_OWNER")" 2>/dev/null |
  grep -v '^web/pnpm-lock.yaml$' | while IFS= read -r f; do
  sed -i \
    -e "s#$OLD_MODULE#$NEW_MODULE#g" \
    -e "s#ghcr.io/$(lower "$OLD_OWNER")/#ghcr.io/$(lower "$NEW_OWNER")/#g" \
    -e "s#github.com/$OLD_OWNER/$OLD_REPO#github.com/$NEW_OWNER/$NEW_REPO#gI" \
    "$f"
done
gofmt -l . | xargs -r gofmt -w
echo "Omgezet: $OLD_MODULE -> $NEW_MODULE, ghcr.io/$(lower "$NEW_OWNER")/..."
echo "Nakijken: git diff --stat && go build ./... && scripts/release-scan.sh"
