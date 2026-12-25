#!/bin/sh
# Assembles the .spk file. Needs only sh and tar, so it runs in CI and in Docker.
#   build-spk.sh <directory with the built program tree (bin/photopack)> <output directory> [version]
set -e
TREE=${1:?directory with the built program tree}
OUTDIR=$(mkdir -p "${2:?output directory}" && cd "$2" && pwd)
VERSION=${3:-0.1.0-0001}
HERE=$(cd "$(dirname "$0")" && pwd)
W=$(mktemp -d)

# 1) package.tgz = everything that ends up in the package "target" folder
mkdir -p "$W/pkg"
cp -a "$TREE/." "$W/pkg/"
mkdir -p "$W/pkg/ui"
cp -a "$HERE/package/spk/ui/." "$W/pkg/ui/"
cp "$HERE/package/spk/PACKAGE_ICON_256.PNG" "$W/pkg/ui/PACKAGE_ICON_256.PNG"
mkdir -p "$W/pkg/nginx"
cp "$HERE/package/nginx/photopack-dsm.conf" "$W/pkg/nginx/photopack-dsm.conf"
chmod 755 "$W"/pkg/bin/* 2>/dev/null || true
( cd "$W/pkg" && tar -czf "$W/package.tgz" $(ls -A) )
EXTRACT=$(du -sk "$W/pkg" | cut -f1)

# 2) the .spk itself: INFO, scripts, conf, icons and package.tgz
mkdir -p "$W/spk"
sed -e "s|@VERSION@|$VERSION|" "$HERE/package/spk/INFO.in" > "$W/spk/INFO"
echo "extractsize=\"$EXTRACT\"" >> "$W/spk/INFO"
cp -a "$HERE/package/spk/scripts" "$HERE/package/spk/conf" "$W/spk/"
chmod 755 "$W"/spk/scripts/*
for icon in PACKAGE_ICON.PNG PACKAGE_ICON_256.PNG; do
  [ -f "$HERE/package/spk/$icon" ] && cp "$HERE/package/spk/$icon" "$W/spk/"
done
mv "$W/package.tgz" "$W/spk/package.tgz"

# file names inside the archive must not start with "./" (DSM rejects that as an invalid format)
( cd "$W/spk" && tar -cf "$OUTDIR/PhotoPack-$VERSION.spk" INFO $(ls -A | grep -v '^INFO$') )
rm -rf "$W"
ls -la "$OUTDIR/PhotoPack-$VERSION.spk"
