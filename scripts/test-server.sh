#!/usr/bin/env bash
# Runs every server test with the race detector, plus go vet. The main package
# is split into shards that run at the same time. Usage: scripts/test-server.sh
set -euo pipefail
cd "$(dirname "$0")/../server"

shards=${SHARDS:-4}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

go vet ./...
go test -race ./cmd/...
go test -race -c -o "$work/server.test" .

"$work/server.test" -test.list '.*' | grep '^Test' >"$work/all"
total=$(wc -l <"$work/all" | tr -d ' ')

pids=()
for ((i = 0; i < shards; i++)); do
  names=$(awk -v n="$shards" -v i="$i" 'NR % n == i' "$work/all" | paste -sd '|' -)
  "$work/server.test" -test.v -test.timeout=10m -test.run "^($names)\$" >"$work/$i.log" 2>&1 &
  pids+=($!)
done

failed=0
for ((i = 0; i < shards; i++)); do
  if ! wait "${pids[$i]}"; then
    failed=1
    echo "--- shard $i failed"
    grep -nE -- '--- FAIL|_test\.go:[0-9]+:|DATA RACE|^panic:' "$work/$i.log" | head -50 || true
    echo "--- end of its log"
    tail -60 "$work/$i.log"
  fi
done

# Guards against a shard that stopped early or matched nothing.
ran=$(cat "$work"/*.log | grep -cE -- '--- (PASS|FAIL|SKIP): Test[^/ ]+ \(' || true)
echo "$ran of $total server tests ran"
if [[ $failed -ne 0 || $ran -ne $total ]]; then
  echo "FAIL"
  exit 1
fi
echo "PASS"
