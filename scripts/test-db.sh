#!/usr/bin/env bash
# The tests that need PostgreSQL, each package (and each shard) with a
# database of its own: they empty the schema, so two cannot share one.
#
#   scripts/test-db.sh                       every package with database tests
#   scripts/test-db.sh internal/monitor      some packages
#   scripts/test-db.sh -s 2/4 internal/httpapi
#                                            the second quarter of the tests
#
# CF_TEST_DATABASE_URL points to a server where the user may create
# databases; its own database is only used to connect. PARALLEL (default 2)
# is how many packages run at once. SKIP leaves out packages by name.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${CF_TEST_DATABASE_URL:?set CF_TEST_DATABASE_URL, such as postgres://user:pass@localhost:5432/postgres?sslmode=disable}"
shard=1/1
if [ "${1:-}" = "-s" ]; then
  shard=$2
  shift 2
fi
part=${shard%/*} parts=${shard#*/}
if ! [[ $part =~ ^[0-9]+$ && $parts =~ ^[0-9]+$ ]] || ((part < 1 || part > parts)); then
  echo "bad shard $shard: use -s 2/4" >&2
  exit 2
fi

if [ $# -gt 0 ]; then
  packages=("$@")
else
  mapfile -t packages < <(git grep -lE 'storetest\.|CF_TEST_DATABASE_URL' -- '*_test.go' | xargs -n1 dirname | sort -u |
    grep -vxF "$(printf '%s\n' ${SKIP:-none})")
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

run() {
  local pkg=${1#./} name db url list bin
  name=$(echo "$pkg" | tr -c 'a-z0-9\n' _)
  db="cf_test_${name}_${part}"
  # The URL with the name of this database.
  url=$(sed -E "s#^([a-z]+://[^/]+)/[^?]*#\1/$db#" <<<"$CF_TEST_DATABASE_URL")
  bin="$work/$name.test"
  if ! go test -c -o "$bin" "./$pkg" >"$work/$name.log" 2>&1; then
    echo "FAIL $pkg (build)"
    cat "$work/$name.log"
    return 1
  fi
  list=$(cd "$pkg" && "$bin" -test.list . | grep '^Test' | awk -v n="$parts" -v i="$part" '(NR - 1) % n == i - 1' | paste -sd'|')
  if [ -z "$list" ]; then
    echo "ok   $pkg (no tests in this shard)"
    return 0
  fi
  psql -qX "$CF_TEST_DATABASE_URL" -c "DROP DATABASE IF EXISTS $db" -c "CREATE DATABASE $db" 2>/dev/null
  local start=$SECONDS
  if (cd "$pkg" && CF_TEST_DATABASE_URL="$url" "$bin" -test.run "^($list)\$" -test.timeout 20m) >"$work/$name.log" 2>&1; then
    echo "ok   $pkg $((SECONDS - start))s"
  else
    echo "FAIL $pkg $((SECONDS - start))s"
    cat "$work/$name.log"
    return 1
  fi
}
export -f run
export work part parts

printf '%s\n' "${packages[@]}" | xargs -P "${PARALLEL:-2}" -I{} bash -euo pipefail -c 'run {}'
