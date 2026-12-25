#!/usr/bin/env bash
# Self-test of select-xcode.sh with made-up Xcode folders.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
script="$here/select-xcode.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failures=0

run() { # run <apps dir> [min major]; prints the output, and the exit status after it
  local status=0 out
  out=$(XCODE_APPS_DIR=$1 MIN_XCODE_MAJOR=${2:-26} SELECT_XCODE_DRY_RUN=1 GITHUB_ENV='' bash "$script" 2>&1) || status=$?
  printf '%s\nexit=%s\n' "$out" "$status"
}

expect() { # expect <name> <output> <text that must be in it>
  if ! grep -Fq -- "$3" <<< "$2"; then
    echo "FAIL: $1: expected '$3' in:"
    echo "$2"
    failures=$((failures + 1))
  else
    echo "ok: $1"
  fi
}

mk() { # mk <dir> <names...>
  local dir=$1
  shift
  mkdir -p "$dir"
  for n in "$@"; do mkdir -p "$dir/$n/Contents/Developer"; done
}

# The newest release wins, and a version is compared as numbers (26.10 is newer than 26.6).
mk "$work/a" Xcode_16.4.app Xcode_26.2.app Xcode_26.6.app Xcode_26.10.app Xcode_26.3_Release_Candidate.app Xcode_27_beta.app Xcode_99_beta.app
out=$(run "$work/a")
expect "newest release is chosen" "$out" "Using Xcode 26.10"
expect "newest release succeeds" "$out" "exit=0"

# Betas and release candidates are never chosen, even when they are the newest.
mk "$work/b" Xcode_26.2.app Xcode_27_beta.app Xcode_26.3_Release_Candidate.app
out=$(run "$work/b")
expect "betas are skipped" "$out" "Using Xcode 26.2 "

# Too old.
mk "$work/c" Xcode_16.4.app Xcode_15.4.app
out=$(run "$work/c")
expect "too old is refused" "$out" "Apple requires Xcode 26 or newer"
expect "too old fails" "$out" "exit=1"

# Nothing there.
mkdir -p "$work/d"
out=$(run "$work/d")
expect "no Xcode is refused" "$out" "No Xcode release is installed"
expect "no Xcode fails" "$out" "exit=1"

# The limit can be changed.
out=$(run "$work/c" 16)
expect "a lower limit accepts 16.4" "$out" "Using Xcode 16.4"

# DEVELOPER_DIR is handed on to the next steps of the job.
envfile="$work/github_env"
: > "$envfile"
XCODE_APPS_DIR="$work/a" SELECT_XCODE_DRY_RUN=1 GITHUB_ENV="$envfile" bash "$script" > /dev/null 2>&1
expect "DEVELOPER_DIR is exported to the job" "$(cat "$envfile")" "DEVELOPER_DIR=$work/a/Xcode_26.10.app/Contents/Developer"

if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed"
  exit 1
fi
echo "All Xcode selection checks passed."
