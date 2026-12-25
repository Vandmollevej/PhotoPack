#!/bin/sh
# Tests the nginx file of the package with a real nginx, in a container:
#   1. nginx accepts it inside a server block (where DSM puts it), and
#   2. a request for /photopack/... reaches the server on port 8765 as /..., with the headers that PhotoPack needs.
#      The server on 8765 is a second server block of the same nginx that only answers what it was asked.
# It cannot tell how DSM's own configuration treats the file: that is tried on a real NAS (docs/NAS-TEST-PLAN.md).
set -e
HERE=$(cd "$(dirname "$0")" && pwd)
W=$(mktemp -d)
W_DOCKER=$(cd "$W" && { pwd -W 2>/dev/null || pwd; }) # in Git Bash on Windows, Docker needs the Windows form of the path
trap 'rm -rf "$W"' EXIT
cat > "$W/nginx.conf" <<'CONF'
events {}
http {
  access_log off;
  error_log /dev/stderr;
  # DSM's own server block, with the file of the package inside it
  server {
    listen 127.0.0.1:5001;
    server_name _;
    include /snippet/photopack-dsm.conf;
    location / { return 200 "dsm\n"; }
  }
  # What the file hands requests to: the PhotoPack server
  server {
    listen 127.0.0.1:8765;
    location /hello.txt { return 200 "photo-bytes\n"; }
    location /echo { return 200 "uri=$request_uri real=$http_x_real_ip forwarded=$http_x_forwarded_for host=$http_host proto=$http_x_forwarded_proto\n"; }
  }
}
CONF
cp "$HERE/package/nginx/photopack-dsm.conf" "$W/photopack-dsm.conf"
cat > "$W/check.sh" <<'CHECK'
set -e
nginx -t
nginx
sleep 1
fail() { echo "FAILED: $1"; exit 1; }
[ "$(wget -qO- http://127.0.0.1:5001/photopack/hello.txt)" = "photo-bytes" ] || fail "/photopack/hello.txt did not reach the server as /hello.txt"
line=$(wget -qO- --header 'X-Real-IP: 192.0.2.1' http://127.0.0.1:5001/photopack/echo)
echo "$line"
case "$line" in *"uri=/echo "*) ;; *) fail "the prefix was not removed";; esac
case "$line" in *"real=127.0.0.1 "*) ;; *) fail "X-Real-IP is not the address nginx saw (a caller must not be able to choose it)";; esac
case "$line" in *"host=127.0.0.1:5001 "*) ;; *) fail "the Host header was not passed on";; esac
case "$line" in *"proto=http"*) ;; *) fail "X-Forwarded-Proto was not passed on";; esac
[ "$(wget -qO- http://127.0.0.1:5001/other)" = "dsm" ] || fail "other paths must still go to DSM"
echo "the nginx file works"
CHECK
docker run --rm -v "$W_DOCKER/nginx.conf:/etc/nginx/nginx.conf:ro" -v "$W_DOCKER/photopack-dsm.conf:/snippet/photopack-dsm.conf:ro" \
  -v "$W_DOCKER/check.sh:/check.sh:ro" nginx:stable-alpine sh /check.sh
