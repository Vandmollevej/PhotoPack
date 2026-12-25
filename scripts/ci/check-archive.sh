#!/usr/bin/env bash
# Looks inside a finished .xcarchive for the things App Store Connect refuses an upload for, and for the things
# that would make the app fail when it starts. It needs no signing, so it can run on every change.
# It reports every problem it finds, not only the first.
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
echo "The app folder:"
find "$app" -maxdepth 1 | head -n 40

value() { /usr/libexec/PlistBuddy -c "Print :$1" "$plist" 2> /dev/null || true; }

bundle=$(value CFBundleIdentifier)
[ "$bundle" = "$expected" ] || problem "The bundle id in the app is '$bundle', but '$expected' was expected."

version=$(value CFBundleShortVersionString)
build=$(value CFBundleVersion)
[ -n "$version" ] || problem "The app has no version number (CFBundleShortVersionString)."
[ -n "$build" ] || problem "The app has no build number (CFBundleVersion)."

[ "$(value ITSAppUsesNonExemptEncryption)" = "false" ] ||
  problem "ITSAppUsesNonExemptEncryption is not set to false, so App Store Connect would ask about export compliance at every upload."

# Xcode writes the icon name inside CFBundleIcons; older tools wrote it at the top. Either is fine.
icon_name=$(value CFBundleIconName)
[ -n "$icon_name" ] || icon_name=$(value CFBundleIcons:CFBundlePrimaryIcon:CFBundleIconName)
[ -n "$icon_name" ] || problem "The app has no icon name (CFBundleIconName). Is the AppIcon set in the asset catalog?"
[ -f "$app/Assets.car" ] || problem "The compiled asset catalog (Assets.car) is missing, so the app has no icon."

# Exactly the iPhone (1). With the iPad (2) as well, App Store Connect demands all four iPad orientations.
if [ "$(value UIDeviceFamily:0)" != "1" ] || [ -n "$(value UIDeviceFamily:1)" ]; then
  problem "The app is not an iPhone-only app (UIDeviceFamily should be just 1). An app that also runs on iPad must support every iPad orientation."
fi
min_os=$(value MinimumOSVersion)
[ -n "$min_os" ] || problem "The app has no minimum iOS version."

# Compose Multiplatform stops the app at start on an iPhone with a 120 Hz screen without this key.
[ "$(value CADisableMinimumFrameDurationOnPhone)" = "true" ] ||
  problem "CADisableMinimumFrameDurationOnPhone is not true, so the app would stop at start on an iPhone with a 120 Hz screen."

# The texts of the app are Compose resources. They must be copied into the app, or every text is missing at run time.
resources=$(find "$app" -path '*compose-resources*' -type f 2> /dev/null | wc -l | tr -d '[:space:]')
echo "Files under compose-resources in the app: $resources"
find "$app" -path '*compose-resources*' -type f 2> /dev/null | head -n 10
[ "$resources" -gt 0 ] ||
  problem "The app has no Compose resources (compose-resources), so every text in it would be missing at run time. The Xcode project must run the Gradle task embedAndSignAppleFrameworkForXcode."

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
echo "Archive check passed: $bundle, version $version ($build), iOS $min_os or newer, $archs, iPhone only, icon set, texts included, no export-compliance question."
