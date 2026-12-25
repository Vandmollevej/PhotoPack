#!/usr/bin/env bash
# Looks inside a finished .xcarchive for the things App Store Connect refuses an upload for.
# It needs no signing, so it can run on every change. It reports every problem it finds, not only the first.
#
#   check-archive.sh <path to PhotoPack.xcarchive> <expected bundle id>
set -euo pipefail
export LC_ALL=C

archive=${1:?usage: check-archive.sh <xcarchive> <bundle id>}
expected=${2:?usage: check-archive.sh <xcarchive> <bundle id>}

problems=()
problem() { problems+=("$1"); }

app=""
for candidate in "$archive"/Products/Applications/*.app; do
  if [ -d "$candidate" ]; then
    app=$candidate
    break
  fi
done
if [ -z "$app" ]; then
  echo "::error title=Archive check::No .app was found inside $archive."
  exit 1
fi

plist="$app/Info.plist"
if [ ! -f "$plist" ]; then
  echo "::error title=Archive check::The app has no Info.plist."
  exit 1
fi
echo "Info.plist of the app (no secrets in it):"
plutil -p "$plist" || true

value() { /usr/libexec/PlistBuddy -c "Print :$1" "$plist" 2> /dev/null || true; }

bundle=$(value CFBundleIdentifier)
[ "$bundle" = "$expected" ] || problem "The bundle id in the app is '$bundle', but '$expected' was expected."

version=$(value CFBundleShortVersionString)
build=$(value CFBundleVersion)
[ -n "$version" ] || problem "The app has no version number (CFBundleShortVersionString)."
[ -n "$build" ] || problem "The app has no build number (CFBundleVersion)."

[ "$(value ITSAppUsesNonExemptEncryption)" = "false" ] ||
  problem "ITSAppUsesNonExemptEncryption is not set to false, so App Store Connect would ask about export compliance at every upload."

[ -n "$(value CFBundleIconName)" ] || problem "The app has no icon name (CFBundleIconName). Is the AppIcon set in the asset catalog?"
[ -f "$app/Assets.car" ] || problem "The compiled asset catalog (Assets.car) is missing, so the app has no icon."

[ "$(value UIDeviceFamily:0)" = "1" ] || problem "The app is not an iPhone app (UIDeviceFamily should be 1)."
min_os=$(value MinimumOSVersion)
[ -n "$min_os" ] || problem "The app has no minimum iOS version."

executable=$(value CFBundleExecutable)
archs=""
if [ -n "$executable" ] && [ -f "$app/$executable" ]; then
  archs=$(lipo -archs "$app/$executable")
  [ "$archs" = "arm64" ] || problem "The app is built for '$archs', but it should be arm64 only."
else
  problem "The executable '$executable' is missing."
fi

if [ "${#problems[@]}" -gt 0 ]; then
  for p in "${problems[@]}"; do
    echo "::error title=Archive check::$p"
  done
  exit 1
fi
echo "Archive check passed: $bundle, version $version ($build), iOS $min_os or newer, $archs, icon set, no export-compliance question."
