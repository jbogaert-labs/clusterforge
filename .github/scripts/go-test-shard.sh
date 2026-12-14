#!/usr/bin/env bash
# Draait deel <shard> van <shards> van de tests van één Go-pakket (backlog
# 35): de tests op naam gesorteerd en om beurten verdeeld, zodat elke test
# in precies één deel zit, ook een nieuwe.
#
#   .github/scripts/go-test-shard.sh <pakket> <shard> <shards> [go test-vlaggen...]
#
# Met SHARD_LIST=1 toont hij alleen welke tests in dat deel zitten. <shard>
# telt vanaf 0.
set -euo pipefail
pkg=$1 shard=$2 shards=$3
shift 3
mapfile -t tests < <(go test -list '^Test' "$pkg" | grep '^Test' | sort)
mine=()
for i in "${!tests[@]}"; do
  if (( i % shards == shard )); then mine+=("${tests[$i]}"); fi
done
echo "deel $((shard + 1)) van $shards: ${#mine[@]} van ${#tests[@]} tests"
if (( ${#mine[@]} == 0 )); then exit 0; fi
run=$(IFS='|'; echo "${mine[*]}")
[[ -n "${SHARD_LIST:-}" ]] && exec go test -list "^(${run})\$" "$pkg"
exec go test "$@" -run "^(${run})\$" "$pkg"
