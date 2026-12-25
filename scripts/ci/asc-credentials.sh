#!/usr/bin/env bash
# Checks the four App Store Connect secrets and writes the API key as a clean PEM file.
#
#   asc-credentials.sh <output directory>
#
# It reads APPLE_TEAM_ID, ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_P8 from the environment and never prints
# a secret: it only says which one is wrong, and why. On success it writes
#   <output directory>/AuthKey_<key id>.p8
# and, when run in GitHub Actions, adds ASC_TEAM, ASC_KEY, ASC_ISSUER and ASC_KEY_FILE to $GITHUB_ENV.
#
# A .p8 file pasted into a secret from Windows or from a chat often has changed: Windows line breaks,
# the line breaks written as the two characters \n, everything on one line, no BEGIN and END lines, or the
# whole file encoded as base64. All of those are repaired here, and the result is checked with OpenSSL.
set -euo pipefail
set +x
export LC_ALL=C
umask 077

out_dir=${1:?usage: asc-credentials.sh <output directory>}

fail() {
  echo "::error title=App Store Connect secrets::$*" >&2
  exit 1
}

for name in APPLE_TEAM_ID ASC_KEY_ID ASC_ISSUER_ID ASC_KEY_P8; do
  value=${!name-}
  if [ -z "$(printf '%s' "$value" | tr -d '[:space:]')" ]; then
    fail "The repository secret $name is missing or empty. Add it under Settings -> Secrets and variables -> Actions (see docs/TESTFLIGHT.md)."
  fi
done

squash() { printf '%s' "$1" | tr -d '[:space:]'; }

team=$(squash "$APPLE_TEAM_ID" | tr '[:lower:]' '[:upper:]')
key_id=$(squash "$ASC_KEY_ID" | tr '[:lower:]' '[:upper:]')
issuer=$(squash "$ASC_ISSUER_ID" | tr '[:upper:]' '[:lower:]')

# (Here-strings, not pipes: grep -q stops at the first match, and with pipefail a pipe could then report a failure.)
grep -Eq '^[A-Z0-9]{10}$' <<< "$team" ||
  fail "APPLE_TEAM_ID must be exactly 10 letters and digits, but it has ${#team} characters. It is the Team ID at developer.apple.com -> Account -> Membership details."
grep -Eq '^[A-Z0-9]{10}$' <<< "$key_id" ||
  fail "ASC_KEY_ID must be exactly 10 letters and digits, but it has ${#key_id} characters. It is the Key ID of the key in App Store Connect -> Users and Access -> Integrations -> App Store Connect API."
grep -Eq '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' <<< "$issuer" ||
  fail "ASC_ISSUER_ID must be a UUID with dashes (like 12345678-1234-1234-1234-123456789abc), but it has ${#issuer} characters. It is the Issuer ID at the top of the same App Store Connect page as the key."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# 1) Windows line breaks out, and a \n written as two characters becomes a real line break.
printf '%s' "$ASC_KEY_P8" | tr -d '\r' | awk '{ gsub(/\\n/, "\n"); print }' > "$work/text"

# 2) Drop the BEGIN and END lines wherever they stand, and every kind of white space.
strip_armor() { sed -E 's/-----(BEGIN|END)[A-Z ]*-----//g' | tr -d '[:space:]'; }

if grep -q 'BEGIN' "$work/text"; then
  strip_armor < "$work/text" > "$work/body"
else
  # No header: either the key data alone, or the whole file encoded as base64.
  tr -d '[:space:]' < "$work/text" > "$work/flat"
  if openssl base64 -d -A -in "$work/flat" -out "$work/decoded" 2> /dev/null && grep -aq -- '-----BEGIN' "$work/decoded"; then
    tr -d '\r' < "$work/decoded" | strip_armor > "$work/body"
  else
    cp "$work/flat" "$work/body"
  fi
fi

len=$(wc -c < "$work/body" | tr -d '[:space:]')
grep -Eq '^[A-Za-z0-9+/]+={0,2}$' "$work/body" ||
  fail "ASC_KEY_P8 contains characters that cannot be part of a key. Paste the whole text of the .p8 file that App Store Connect let you download once (AuthKey_XXXXXXXXXX.p8), including the BEGIN and END lines."
[ "$len" -ge 100 ] ||
  fail "ASC_KEY_P8 is too short ($len characters of key data) and looks cut off. Paste the whole .p8 file."
[ "$len" -le 4000 ] ||
  fail "ASC_KEY_P8 is far too long ($len characters of key data) for an App Store Connect API key. Did you paste another file?"

# 3) Rebuild a clean PEM file and let OpenSSL judge it.
pem="$work/key.p8"
valid=""
for label in "PRIVATE KEY" "EC PRIVATE KEY"; do
  {
    echo "-----BEGIN $label-----"
    awk '{ s = $0; while (length(s) > 64) { print substr(s, 1, 64); s = substr(s, 65) } print s }' "$work/body"
    echo "-----END $label-----"
  } > "$pem"
  if openssl pkey -in "$pem" -noout > /dev/null 2>&1; then
    valid=yes
    break
  fi
done
[ -n "$valid" ] ||
  fail "OpenSSL cannot read ASC_KEY_P8 as a private key, so the text is damaged or incomplete ($len characters of key data). Paste the whole .p8 file again."
key_info=$(openssl pkey -in "$pem" -noout -text 2> /dev/null || true)
grep -Eq 'prime256v1|P-256' <<< "$key_info" ||
  fail "ASC_KEY_P8 is a private key, but not an EC P-256 key. App Store Connect API keys are always P-256, so this is another file. Download the key again, or create a new key."

# Xcode wants the PKCS#8 form ("BEGIN PRIVATE KEY"), whichever of the two forms came in.
openssl pkey -in "$pem" -out "$work/final.p8" 2> /dev/null ||
  fail "OpenSSL could not rewrite ASC_KEY_P8 in the form that Xcode reads."
first_line=$(head -n 1 "$work/final.p8")
[ "$first_line" = "-----BEGIN PRIVATE KEY-----" ] ||
  fail "The rewritten key does not have the expected form."

mkdir -p "$out_dir"
key_file="$out_dir/AuthKey_${key_id}.p8"
cp "$work/final.p8" "$key_file"
chmod 600 "$key_file"

# Values that came out of a secret and were changed by the clean-up are not masked by GitHub yet.
for v in "$team" "$key_id" "$issuer"; do
  echo "::add-mask::$v"
done
if [ -n "${GITHUB_ENV:-}" ]; then
  {
    echo "ASC_TEAM=$team"
    echo "ASC_KEY=$key_id"
    echo "ASC_ISSUER=$issuer"
    echo "ASC_KEY_FILE=$key_file"
  } >> "$GITHUB_ENV"
fi
echo "The App Store Connect secrets look right: the Team ID and the Key ID have 10 characters, the Issuer ID is a UUID, and the API key is an EC P-256 private key ($len characters of key data, rebuilt as a clean PEM file)."
