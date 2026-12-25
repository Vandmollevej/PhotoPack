#!/usr/bin/env bash
# Self-test of redact.sh. The names here are made up.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
script="$here/redact.sh"
failures=0

check() { # check <name> <input> <expected output>
  local out
  out=$(printf '%s\n' "$2" | bash "$script")
  if [ "$out" = "$3" ]; then
    echo "ok: $1"
  else
    echo "FAIL: $1"
    echo "  got:      $out"
    echo "  expected: $3"
    failures=$((failures + 1))
  fi
}

# --- what must be hidden
check "a development identity" 'Signing Identity: "Apple Development: Jane Doe (ABCDE12345)"' 'Signing Identity: "Apple Development: <name hidden>"'
check "a distribution identity" 'identity Apple Distribution: Jane Q. Doe (ABCDE12345) found' 'identity Apple Distribution: <name hidden> found'
check "an older identity name" 'iPhone Developer: Jane Doe (ABCDE12345)' 'iPhone Developer: <name hidden>'
check "an organisation as the name" 'Apple Distribution: Example Aps (ABCDE12345)' 'Apple Distribution: <name hidden>'
check "two identities on one line" 'Found "Apple Development: A B (AAAAAAAAAA)" and "Apple Distribution: C D (BBBBBBBBBB)"' 'Found "Apple Development: <name hidden>" and "Apple Distribution: <name hidden>"'
check "an e-mail address" 'Contact jane.doe+tag@example.co.uk for help' 'Contact <email hidden> for help'
check "a team name in single quotes" "Team 'Jane Doe' is not enrolled" "Team '<name hidden>' is not enrolled"
check "an account name in double quotes" 'Account "Jane Doe" has no access' 'Account "<name hidden>" has no access'
check "a team name with the word name" "team name 'Jane Doe' was not found" "team name '<name hidden>' was not found"
check "a team name field" 'Team Name: Jane Doe' 'Team Name: <name hidden>'
check "an account holder field" 'Account Holder: Jane Doe' 'Account Holder: <name hidden>'

# --- what must be left alone: the messages we need to read when something fails
check "the error about no devices" 'error: Communication with Apple failed: Your team has no devices from which to generate a provisioning profile.' 'error: Communication with Apple failed: Your team has no devices from which to generate a provisioning profile.'
check "the error about no profiles" "error: No profiles for 'io.github.example.app' were found: Xcode couldn't find any iOS App Development provisioning profiles matching 'io.github.example.app'. (in target 'App' from project 'App')" "error: No profiles for 'io.github.example.app' were found: Xcode couldn't find any iOS App Development provisioning profiles matching 'io.github.example.app'. (in target 'App' from project 'App')"
check "a plain line" '** EXPORT SUCCEEDED **' '** EXPORT SUCCEEDED **'
check "a line with a version and a path" 'Exported PhotoPack to: /Users/runner/work/_temp/export (0.1.0)' 'Exported PhotoPack to: /Users/runner/work/_temp/export (0.1.0)'
check "an empty line" '' ''

# --- a filter that is broken must hide the output, read all of it, and still succeed: it must never stop a release
status=0
out=$(printf 'jane.doe@example.com\nsecond line\n' | REDACT_SED=false bash "$script") || status=$?
if [ "$status" -eq 0 ] && grep -qF "the log filter failed" <<< "$out" && ! grep -qF "jane.doe" <<< "$out" && ! grep -qF "second line" <<< "$out"; then
  echo "ok: a broken filter hides everything and succeeds"
else
  echo "FAIL: a broken filter hides everything and succeeds (status $status): $out"
  failures=$((failures + 1))
fi

# A lot of output, more than a pipe holds: the writer must not be stopped by a closed pipe.
codes=$( (seq 1 100000 | REDACT_SED=false bash "$script" > /dev/null; echo "${PIPESTATUS[0]} ${PIPESTATUS[1]}") )
if [ "$codes" = "0 0" ]; then
  echo "ok: a broken filter still reads everything that is written to it"
else
  echo "FAIL: a broken filter still reads everything that is written to it (exit codes: $codes)"
  failures=$((failures + 1))
fi

if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed"
  exit 1
fi
echo "All redaction checks passed."
