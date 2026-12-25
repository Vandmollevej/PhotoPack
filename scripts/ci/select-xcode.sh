#!/usr/bin/env bash
# Picks the newest stable Xcode on the runner and checks that it has the iOS 26 SDK or newer,
# which Apple requires for uploads to App Store Connect.
#
# Environment (all optional):
#   MIN_XCODE_MAJOR       the oldest major version that is accepted (default 26)
#   XCODE_APPS_DIR        where the Xcode_*.app folders are (default /Applications)
#   SELECT_XCODE_DRY_RUN  when set, do not run xcodebuild or xcrun (used by the self-test)
set -euo pipefail
export LC_ALL=C

min_major=${MIN_XCODE_MAJOR:-26}
apps_dir=${XCODE_APPS_DIR:-/Applications}

fail() {
  echo "::error title=Xcode::$*" >&2
  exit 1
}

# 26 -> 260000, 26.2.1 -> 260201, 26.10 -> 261000: a number that sorts like the version
rank() { awk -F. '{ printf "%d%02d%02d\n", $1, $2, $3 }' <<<"$1"; }

best=""
best_ver=""
best_rank=0
for app in "$apps_dir"/Xcode_*.app; do
  [ -d "$app" ] || continue
  name=${app##*/}
  ver=${name#Xcode_}
  ver=${ver%.app}
  # Releases only: 26, 26.2, 26.2.1. Not 26.3_Release_Candidate and not 27_beta.
  case "$ver" in
    "" | *[!0-9.]* | .* | *.) continue ;;
  esac
  r=$(rank "$ver")
  if [ "$r" -gt "$best_rank" ]; then
    best=$app
    best_ver=$ver
    best_rank=$r
  fi
done

[ -n "$best" ] || fail "No Xcode release is installed in $apps_dir on this runner."

major=${best_ver%%.*}
if [ "$major" -lt "$min_major" ]; then
  fail "The newest Xcode on this runner is $best_ver, but Apple requires Xcode $min_major or newer (the iOS $min_major SDK) for uploads to App Store Connect. Use a newer runner image."
fi

developer_dir="$best/Contents/Developer"
export DEVELOPER_DIR=$developer_dir
echo "Using Xcode $best_ver ($best)"

if [ -z "${SELECT_XCODE_DRY_RUN:-}" ]; then
  xcodebuild -version
  sdk=$(xcrun --sdk iphoneos --show-sdk-version)
  if [ "${sdk%%.*}" -lt "$min_major" ]; then
    fail "The iPhone SDK is $sdk, but SDK $min_major or newer is needed."
  fi
  echo "iPhone SDK $sdk"
fi

# The later steps of the job use the same Xcode.
if [ -n "${GITHUB_ENV:-}" ]; then
  echo "DEVELOPER_DIR=$developer_dir" >> "$GITHUB_ENV"
fi
