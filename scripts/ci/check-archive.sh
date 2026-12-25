#!/usr/bin/env bash
# Looks inside a finished .xcarchive for the things App Store Connect refuses an upload for.
# It needs no signing, so it can run on every change.
#
#   check-archive.sh <path to PhotoPack.xcarchive> <expected bundle id>
set -euo pipefail
export LC_ALL=C

archive=${1:?usage: check-archive.sh <xcarchive> <bundle id>}
expected=${2:?usage: check-archive.sh <xcarchive> <bundle id>}

fail() {
  echo "::error title=Archive check::$*" >&2
  exit 1
}

app=""
for candidate in "$archive"/Products/Applications/*.app; do
  [ -d "$candidate" ] && app=$candidate && break
done
[ -n "$app" ] || fail "No .app was found inside $archive."

plist="$app/Info.plist"
[ -f "$plist" ] || fail "The app has no Info.plist."
value() { /usr/libexec/PlistBuddy -c "Print :$1" "$plist" 2> /dev/null || true; }

bundle=$(value CFBundleIdentifier)
[ "$bundle" = "$expected" ] || fail "The bundle id in the app is '$bundle', but '$expected' was expected."

version=$(value CFBundleShortVersionString)
build=$(value CFBundleVersion)
[ -n "$version" ] || fail "The app has no version number (CFBundleShortVersionString)."
[ -n "$build" ] || fail "The app has no build number (CFBundleVersion)."

[ "$(value ITSAppUsesNonExemptEncryption)" = "false" ] ||
  fail "ITSAppUsesNonExemptEncryption is not set to false, so App Store Connect would ask about export compliance at every upload."

[ -n "$(value CFBundleIconName)" ] || fail "The app has no icon name (CFBundleIconName). Is the AppIcon set in the asset catalog?"
[ -f "$app/Assets.car" ] || fail "The compiled asset catalog (Assets.car) is missing, so the app has no icon."

[ "$(value UIDeviceFamily:0)" = "1" ] || fail "The app is not an iPhone app (UIDeviceFamily should be 1)."
min_os=$(value MinimumOSVersion)
[ -n "$min_os" ] || fail "The app has no minimum iOS version."

executable=$(value CFBundleExecutable)
[ -f "$app/$executable" ] || fail "The executable '$executable' is missing."
archs=$(lipo -archs "$app/$executable")
[ "$archs" = "arm64" ] || fail "The app is built for '$archs', but it should be arm64 only."

echo "Archive check passed: $bundle, version $version ($build), iOS $min_os or newer, $archs, icon set, no export-compliance question."
