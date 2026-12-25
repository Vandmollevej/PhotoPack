#!/usr/bin/env bash
# Self-test of adhoc-sign.sh with a made-up archive and a made-up codesign that only writes down what it is asked.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
script="$here/adhoc-sign.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failures=0

cat > "$work/fake-codesign" <<'EOF'
#!/usr/bin/env bash
echo "$*" >> "$FAKE_CODESIGN_LOG"
if [ -n "${FAKE_CODESIGN_FAIL_ON:-}" ] && [[ "$*" == *"$FAKE_CODESIGN_FAIL_ON"* ]]; then
  exit 1
fi
exit 0
EOF
chmod +x "$work/fake-codesign"

ok() { echo "ok: $1"; }
bad() {
  echo "FAIL: $1"
  failures=$((failures + 1))
}

# expect <name> <command...>: the command is a test that must succeed. (Not "A && ok || bad": bad() would also run when ok() fails.)
expect() {
  local name=$1
  shift
  if "$@"; then ok "$name"; else bad "$name"; fi
}
log_has() { grep -qF -- "$1" "$log"; }
out_has() { grep -qF -- "$1" <<< "$out"; }
status_is() { [ "$status" -eq "$1" ]; }

# run <archive> [fail-on]: sets $out and $status, and leaves what codesign was asked in $log
run() {
  log="$work/codesign.log"
  : > "$log"
  status=0
  out=$(CODESIGN="$work/fake-codesign" FAKE_CODESIGN_LOG="$log" FAKE_CODESIGN_FAIL_ON="${2:-}" bash "$script" "$1" 2>&1) || status=$?
}

# The number of the first line that ENDS with the given text (a path that is part of a longer path must not match).
line_of() {
  awk -v s="$1" 'length($0) >= length(s) && substr($0, length($0) - length(s) + 1) == s { print NR; exit }' "$log"
}

# --- an app with nothing inside it
plain="$work/Plain.xcarchive"
mkdir -p "$plain/Products/Applications/PhotoPack.app"
run "$plain"
expect "a plain app is signed" status_is 0
expect "the app is signed ad hoc, without a time stamp" log_has "--force --sign - --timestamp=none $plain/Products/Applications/PhotoPack.app"
expect "the signature is verified" log_has "--verify --deep --strict $plain/Products/Applications/PhotoPack.app"
expect "no nested code" out_has "0 nested item(s)"

# --- an app with nested code: inside out, the app last
nested="$work/Nested.xcarchive"
app="$nested/Products/Applications/PhotoPack.app"
mkdir -p "$app/Frameworks/Inner.framework/Libraries" "$app/PlugIns/Share.appex" "$app/Frameworks/Outer.framework"
: > "$app/Frameworks/Inner.framework/Libraries/libdeep.dylib"
: > "$app/Frameworks/libtop.dylib"
run "$nested"
expect "an app with nested code is signed" status_is 0
deep=$(line_of "libdeep.dylib")
inner=$(line_of "Inner.framework")
appline=$(line_of "--force --sign - --timestamp=none $app")
if [ -n "$deep" ] && [ -n "$inner" ] && [ -n "$appline" ] && [ "$deep" -lt "$inner" ] && [ "$inner" -lt "$appline" ]; then
  ok "a library inside a framework is signed before the framework, and the framework before the app"
else
  bad "inside-out order (deep=$deep inner=$inner app=$appline)"
  cat "$log"
fi
for item in "libtop.dylib" "Share.appex" "Outer.framework"; do
  n=$(line_of "$item")
  if [ -n "$n" ] && [ "$n" -lt "$appline" ]; then ok "$item is signed before the app"; else bad "$item is signed before the app"; fi
done
signed=$(grep -cF -- "--force --sign -" "$log" || true)
expect "five nested items and the app: six signatures (found $signed)" [ "$signed" -eq 6 ]
expect "the count is reported" out_has "5 nested item(s)"

# --- names with spaces
spaced="$work/My Archive.xcarchive"
mkdir -p "$spaced/Products/Applications/Photo Pack.app/Frameworks/Some Thing.framework"
run "$spaced"
if [ "$status" -eq 0 ] && grep -qF "Some Thing.framework" "$log" && grep -qF "Photo Pack.app" "$log"; then
  ok "names with spaces"
else
  bad "names with spaces: $out"
fi

# --- things that must fail
empty="$work/Empty.xcarchive"
mkdir -p "$empty/Products/Applications"
run "$empty"
if [ "$status" -ne 0 ] && grep -qF "No .app was found" <<< "$out"; then ok "an archive without an app is refused"; else bad "an archive without an app is refused"; fi

run "$nested" "Share.appex"
if [ "$status" -ne 0 ] && grep -qF "could not sign" <<< "$out" && [ -z "$(line_of "--force --sign - --timestamp=none $app")" ]; then
  ok "a failing signature stops everything before the app is signed"
else
  bad "a failing signature stops everything: status=$status"
fi

run "$plain" "--verify"
if [ "$status" -ne 0 ] && grep -qF "does not verify" <<< "$out"; then ok "a signature that does not verify is an error"; else bad "a signature that does not verify is an error"; fi

if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed"
  exit 1
fi
echo "All ad hoc signing checks passed."
