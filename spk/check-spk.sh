#!/bin/sh
# Looks inside the finished .spk and checks what DSM refuses, or quietly ignores, when it is wrong.
#   check-spk.sh <the .spk file>
set -e
SPK=${1:?the .spk file}
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
fail() { echo "FAILED: $1"; exit 1; }

tar -tf "$SPK" | grep -q '^\./' && fail "a name inside the .spk starts with ./ (DSM rejects that)"
tar -xf "$SPK" -C "$W"
for f in INFO package.tgz conf/privilege conf/resource scripts/start-stop-status; do
  [ -f "$W/$f" ] || fail "$f is missing in the .spk"
done
mkdir "$W/target"
tar -xzf "$W/package.tgz" -C "$W/target"
for f in bin/photopack nginx/photopack-dsm.conf ui/config; do
  [ -f "$W/target/$f" ] || fail "$f is missing in the package"
done
# The face models are not in the package (they are 39 MB, and the package has to stay small): the server fetches them, and
# checks their SHA-256, when face recognition is switched on. Their licence texts are in the package.
for f in YuNet-LICENSE.txt SFace-LICENSE.txt; do
  [ -f "$W/target/share/models/$f" ] || fail "share/models/$f is missing in the package"
done
[ -z "$(find "$W/target" -name '*.onnx')" ] || fail "a face model (.onnx) is in the package: the server fetches them, or the package grows past 10 MB"
# The tool that puts packages on the NAS takes about 10 MB, so the package must stay under 10,000,000 bytes.
SIZE=$(wc -c < "$SPK" | tr -d ' ')
[ "$SIZE" -lt 10000000 ] || fail "the .spk is $SIZE bytes: it must be under 10,000,000 (10 MB)"
jq -e . "$W/conf/privilege" "$W/conf/resource" "$W/target/ui/config" > /dev/null || fail "a file that must be JSON is not"

# The resource must hand DSM's web server a file that is in the package, as a path inside the package's target folder.
[ "$(jq -r '."web-config"."nginx-static-config".enable | length' "$W/conf/resource")" = 1 ] || fail "conf/resource: one nginx file is expected"
[ "$(jq -r '."web-config"."nginx-static-config".enable[0].type' "$W/conf/resource")" = dsm ] || fail "conf/resource: the type must be dsm"
rel=$(jq -r '."web-config"."nginx-static-config".enable[0].relpath' "$W/conf/resource")
case "$rel" in /*|*..*) fail "conf/resource: relpath must stay inside the package: $rel";; esac
[ -f "$W/target/$rel" ] || fail "conf/resource: relpath $rel is not a file in the package"

# The package is closed to the internet until the owner opens it: the nginx file lets only the five private ranges in
# and refuses the rest. To open it, take the allow and deny lines out of the nginx file and these checks out of here.
conf="$W/target/$rel"
grep -q '^ *deny all;$' "$conf" || fail "$rel: the limit to the home network is missing (deny all)"
others=$(grep -E '^ *allow ' "$conf" | grep -v -E '^ *allow (10\.0\.0\.0/8|172\.16\.0\.0/12|192\.168\.0\.0/16|fc00::/7|fe80::/10);$' || true)
[ -z "$others" ] || fail "$rel: only private addresses may be let in, but it says: $others"
[ "$(grep -c -E '^ *allow ' "$conf")" = 5 ] || fail "$rel: the five private ranges must be let in, and no more"

# DSM has to restart its web server for the file to count.
for key in instuninst_restart_services startstop_restart_services; do
  grep -q "^$key=\"nginx.service\"$" "$W/INFO" || fail "INFO: $key must be nginx.service"
done
grep -q '^package="PhotoPack"$' "$W/INFO" || fail "INFO: package"
grep -q '^extractsize="[0-9]*"$' "$W/INFO" || fail "INFO: extractsize"
echo "the .spk looks right: $(tar -tf "$SPK" | wc -l) files, $SIZE bytes, nginx file $rel"
