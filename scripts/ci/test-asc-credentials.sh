#!/usr/bin/env bash
# Self-test of asc-credentials.sh. It makes fresh throw-away keys, so no real secret is involved.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
script="$here/asc-credentials.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failures=0
n=0

# A real P-256 key in the PKCS#8 form that Apple hands out, a P-384 key and an RSA key that must be refused.
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:prime256v1 -out "$work/good.p8" 2> /dev/null
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:secp384r1 -out "$work/p384.p8" 2> /dev/null
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$work/rsa.p8" 2> /dev/null
openssl pkey -in "$work/good.p8" -pubout -out "$work/good.pub" 2> /dev/null

good=$(cat "$work/good.p8")
body=$(grep -v -- '-----' "$work/good.p8" | tr -d '\n')
secret_marker=${body:0:30} # the start of the key data: it must never show up in any output

team="1A2B3C4D5E"
key_id="ABCDE12345"
issuer="12345678-1234-1234-1234-123456789abc"

# check <name> <ok|fail> <text that must be in the output> <p8 text> [team] [key id] [issuer]
check() {
  local name=$1 expect=$2 needle=$3 p8=$4
  local t=${5-$team} k=${6-$key_id} i=${7-$issuer}
  local out status=0 dir="$work/out$n"
  n=$((n + 1))
  out=$(APPLE_TEAM_ID=$t ASC_KEY_ID=$k ASC_ISSUER_ID=$i ASC_KEY_P8=$p8 GITHUB_ENV='' bash "$script" "$dir" 2>&1) || status=$?
  local bad=""
  if [ "$expect" = ok ] && [ "$status" -ne 0 ]; then bad="it failed (exit $status)"; fi
  if [ "$expect" = fail ] && [ "$status" -eq 0 ]; then bad="it was accepted"; fi
  if [ -n "$needle" ] && ! grep -Fq -- "$needle" <<< "$out"; then bad="${bad:+$bad; }'$needle' is not in the output"; fi
  if grep -Fq -- "$secret_marker" <<< "$out"; then bad="${bad:+$bad; }THE KEY DATA WAS PRINTED"; fi
  if [ "$expect" = ok ] && [ -z "$bad" ]; then
    local key_name file
    key_name=$(printf '%s' "$k" | tr -d '[:space:]' | tr '[:lower:]' '[:upper:]')
    file="$dir/AuthKey_${key_name}.p8"
    if [ ! -f "$file" ]; then
      bad="the key file was not written"
    elif ! openssl pkey -in "$file" -pubout 2> /dev/null | cmp -s - "$work/good.pub"; then
      bad="the key file holds another key"
    elif [ "$(wc -l < "$file" | tr -d '[:space:]')" -lt 4 ] || [ "$(head -n 1 "$file")" != "-----BEGIN PRIVATE KEY-----" ]; then
      bad="the key file is not a clean PEM"
    fi
  fi
  if [ -n "$bad" ]; then
    echo "FAIL: $name: $bad"
    printf '%s\n' "$out" | sed 's/^/    /'
    failures=$((failures + 1))
  else
    echo "ok: $name"
  fi
}

# --- the key, in every shape it may arrive in
check "plain PEM" ok "look right" "$good"
check "Windows line breaks" ok "look right" "$(awk '{ printf "%s\r\n", $0 }' "$work/good.p8")"
check "\\n written out as two characters" ok "look right" "$(awk 'BEGIN { ORS = "\\n" } { print }' "$work/good.p8")"
check "everything on one line, spaces between" ok "look right" "$(awk 'BEGIN { ORS = " " } { print }' "$work/good.p8")"
check "key data only, one line" ok "look right" "$body"
check "key data only, with line breaks" ok "look right" "$(grep -v -- '-----' "$work/good.p8")"
check "the whole file as base64" ok "look right" "$(openssl base64 -A -in "$work/good.p8")"
check "blank lines and trailing spaces" ok "look right" "$(printf '\n\n  %s   \n\n' "$good" | sed 's/$/  /')"
check "an unfamiliar BEGIN and END label is tolerated" ok "look right" "$(printf '%s\n' "$good" | sed 's/BEGIN PRIVATE KEY/BEGIN ANYTHING/; s/END PRIVATE KEY/END ANYTHING/')"
# The older SEC1 form of the same key (BEGIN EC PRIVATE KEY) is repaired too, when this OpenSSL can write it.
openssl ec -in "$work/good.p8" -out "$work/sec1.p8" 2> /dev/null || true
if grep -q "BEGIN EC PRIVATE KEY" "$work/sec1.p8" 2> /dev/null; then
  check "the older EC PRIVATE KEY form" ok "look right" "$(cat "$work/sec1.p8")"
else
  echo "skipped: this OpenSSL does not write the EC PRIVATE KEY form"
fi

# --- the three IDs
check "IDs with spaces and Windows line breaks" ok "look right" "$good" " 1A2B3C4D5E"$'\r\n' "ABCDE12345"$'\r' "12345678-1234-1234-1234-123456789abc "
check "lower-case IDs are accepted" ok "look right" "$good" "1a2b3c4d5e" "abcde12345" "12345678-1234-1234-1234-123456789ABC"
check "team ID too short" fail "APPLE_TEAM_ID must be exactly 10" "$good" "ABC"
check "team ID too long" fail "APPLE_TEAM_ID must be exactly 10" "$good" "1A2B3C4D5E6"
check "key ID with a dash" fail "ASC_KEY_ID must be exactly 10" "$good" "$team" "ABCDE-2345"
check "issuer ID without dashes" fail "ASC_ISSUER_ID must be a UUID" "$good" "$team" "$key_id" "12345678123412341234123456789abc"
check "issuer ID with a wrong letter" fail "ASC_ISSUER_ID must be a UUID" "$good" "$team" "$key_id" "1234567g-1234-1234-1234-123456789abc"
check "a missing team ID" fail "APPLE_TEAM_ID is missing" "$good" ""
check "a missing key" fail "ASC_KEY_P8 is missing" ""
check "a key of only white space" fail "ASC_KEY_P8 is missing" "   "$'\n'"  "

# --- keys that must be refused
check "a P-384 key" fail "not an EC P-256 key" "$(cat "$work/p384.p8")"
check "an RSA key" fail "not an EC P-256 key" "$(cat "$work/rsa.p8")"
check "a cut-off key" fail "cannot read ASC_KEY_P8" "${good:0:200}"
check "a very short piece" fail "too short" "-----BEGIN PRIVATE KEY-----"$'\n'"MIGHAgEAMBMGByqGSM49"$'\n'"-----END PRIVATE KEY-----"
check "ordinary words" fail "cannot be part of a key" "this is not a key, it is just some words that somebody pasted by mistake into the secret"
check "a certificate" fail "cannot read ASC_KEY_P8" "$(printf -- '-----BEGIN CERTIFICATE-----\n%s\n-----END CERTIFICATE-----\n' "$(head -c 300 /dev/zero | tr '\0' 'A')")"

if [ "$failures" -ne 0 ]; then
  echo "$failures of $n check(s) failed"
  exit 1
fi
echo "All $n credential checks passed."
