#!/usr/bin/env bash
# Runs part <shard> of <shards> of the tests of one Go package: the tests
# sorted by name and dealt out in turn, so every test (also a new one) is in
# exactly one part.
#
#   .github/scripts/go-test-shard.sh <package> <shard> <shards> [go test flags...]
#
# With SHARD_LIST=1 it only lists the tests in that part. <shard> counts
# from 0.
set -euo pipefail
pkg=$1 shard=$2 shards=$3
shift 3
mapfile -t tests < <(go test -list '^Test' "$pkg" | grep '^Test' | sort)
mine=()
for i in "${!tests[@]}"; do
  if (( i % shards == shard )); then mine+=("${tests[$i]}"); fi
done
echo "part $((shard + 1)) of $shards: ${#mine[@]} of ${#tests[@]} tests"
if (( ${#mine[@]} == 0 )); then exit 0; fi
run=$(IFS='|'; echo "${mine[*]}")
[[ -n "${SHARD_LIST:-}" ]] && exec go test -list "^(${run})\$" "$pkg"
exec go test "$@" -run "^(${run})\$" "$pkg"
