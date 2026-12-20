#!/usr/bin/env bash
# scripts/check.sh [all|<task>]: written by agentbus doctor setup from BUILD.md's "How to verify"
# block. Edit BUILD.md, not this file, then run agentbus doctor setup --write again.
# Exit 0 when every part passes, 1 on a failed check, 2 on a usage error.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

step() {
  echo "check.sh: $1"
  if ! bash -c "$1"; then
    echo "check.sh: FAILED at: $1"
    exit 1
  fi
}

case "${1:-all}" in
  all)
    step 'go vet ./...'
    step 'go test ./tests/acceptance/... -count=1'
    step 'go test ./... -count=1'
    ;;
  dod-1)
    step 'go test ./store/...'
    ;;
  dod-2)
    echo 'check.sh: dod-2 is the person'\''s check: person: open the app on the phone, add a note, see it after a restart' >&2
    exit 2
    ;;
  *)
    echo "check.sh: unknown part $1" >&2
    exit 2
    ;;
esac
echo "check.sh: all checks passed"
