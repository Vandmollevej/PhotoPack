#!/usr/bin/env bash
# Signs the app inside an unsigned .xcarchive "ad hoc": with no certificate and no provisioning profile.
#
#   adhoc-sign.sh <path to PhotoPack.xcarchive>
#
# Why: the TestFlight build archives without signing. An archive made with automatic signing asks Apple for a
# development profile, and a team with no registered iPhone cannot get one ("Your team has no devices from which to
# generate a provisioning profile"). The real signing, with the App Store distribution certificate and profile,
# happens when the archive is exported. The export wants an archive whose app already carries a signature, and this
# gives it the simplest one.
#
# Environment: CODESIGN is the codesign command (default: codesign). The self-test replaces it.
set -euo pipefail
export LC_ALL=C

archive=${1:?usage: adhoc-sign.sh <xcarchive>}
codesign_cmd=${CODESIGN:-codesign}

fail() {
  echo "::error title=Ad hoc signing::$*" >&2
  exit 1
}

app=""
for candidate in "$archive"/Products/Applications/*.app; do
  if [ -d "$candidate" ]; then
    app=$candidate
    break
  fi
done
[ -n "$app" ] || fail "No .app was found inside $archive."

sign() {
  "$codesign_cmd" --force --sign - --timestamp=none "$1" || fail "codesign could not sign $1"
}

# Inside out: whatever is nested in the app is signed before the app itself, because the signature of the app covers it.
# (find -depth lists what is inside a folder before the folder.)
nested=0
while IFS= read -r -d '' item; do
  sign "$item"
  nested=$((nested + 1))
done < <(find "$app" -depth \( -name '*.framework' -o -name '*.dylib' -o -name '*.appex' -o -name '*.xpc' \) -print0)
sign "$app"

"$codesign_cmd" --verify --deep --strict "$app" || fail "The signature of the app does not verify."

# What the signature says about itself (an ad hoc signature has no team and no certificate).
info=$("$codesign_cmd" -dv "$app" 2>&1 || true)
grep -E '^(Identifier|Format|Signature|TeamIdentifier)=' <<< "$info" || true

echo "The app is signed ad hoc ($nested nested item(s) and the app itself), and the signature verifies."
