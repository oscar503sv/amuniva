#!/usr/bin/env bash
# Run from backend via task test:db. Package skips ("no test files") are normal.
set -euo pipefail

events=$(mktemp)
trap 'rm -f -- "$events"' EXIT
if ! go test -race -tags integration -count=1 -json ./... >"$events"; then
  jq -r 'select(.Action=="output") | .Output' "$events" >&2
  exit 1
fi
jq -r 'select(.Test and .Action=="skip") | "Skipped: \(.Package)/\(.Test)"' "$events"
jq -es '
  [.[] | select(.Test and .Action=="pass") | .Test] as $passed |
  ([.[] | select(.Test and .Action=="skip")] | length == 0) and
  (["TestHouseholdPrivacyMatrix","TestSchemaRoutineAndSequenceGrants","TestConcurrentJournalPosting"] - $passed == [])
' "$events" >/dev/null || {
  echo 'Integration tests skipped or missing. Check build tags, packages and database configuration.' >&2
  exit 1
}
jq -sr '[.[] | select(.Test and .Action=="pass")] | "Passed \(length) Go tests including subtests"' "$events"
