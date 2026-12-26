#!/bin/sh
# Tests the nginx file of the package with a real nginx, in a container:
#   1. nginx accepts it inside a server block (where DSM puts it),
#   2. only private addresses (the home network) are let in to /photopack/, and everything else is refused with 403 before
#      the PhotoPack server is asked, and
#   3. a request for /photopack/... from the home network reaches the server on port 8765 as /..., with the headers that
#      PhotoPack needs. The server on 8765 is a second server block of the same nginx that only answers what it was asked.
# It cannot tell how DSM's own configuration treats the file: that is tried on a real NAS (docs/NAS-TEST-PLAN.md).
# The check pretends to come from other addresses with the realip module, which takes the client's address from a header.
# That is in the test's own server block only: the file of the package never trusts a header for the address.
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
    # Only in this test: the address of the client comes from a header, so that the check can pretend to be anyone.
    set_real_ip_from 127.0.0.1;
    real_ip_header X-Test-Client;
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

# Asks for /photopack/hello.txt as if the request came from the address in $1, and prints what wget says.
ask() { wget -O- --header "X-Test-Client: $1" http://127.0.0.1:5001/photopack/hello.txt 2>&1 || true; }
let_in() { case "$(ask "$1")" in *photo-bytes*) ;; *) fail "$1 must be let in";; esac; }
refuse() {
  case "$(ask "$1")" in
    *photo-bytes*) fail "$1 got through, it must be refused";;
    *"403 Forbidden"*) ;;
    *) fail "$1 must be answered with 403 Forbidden";;
  esac
}

# The home network: the ends of the three private IPv4 ranges, the private IPv6 ranges, and IPv4 inside IPv6.
for ip in 10.0.0.1 10.255.255.254 172.16.0.1 172.31.255.254 192.168.0.1 192.168.255.254 \
  fc00::1 fd12:3456:789a::1 fe80::1 febf::1 ::ffff:192.168.1.20; do
  let_in "$ip"
done
# Everything else, just outside each range included: the internet, the NAS itself (loopback), shared and link-local IPv4.
for ip in 8.8.8.8 1.1.1.1 9.255.255.255 11.0.0.1 172.15.255.255 172.32.0.1 192.167.255.255 192.169.0.1 \
  100.64.0.1 169.254.1.1 127.0.0.1 ::1 2001:db8::1 2a00:1450::1 fbff::1 fe00::1 fec0::1 ::ffff:8.8.8.8; do
  refuse "$ip"
done
# Without any address at all the request comes from the loopback address, and is refused too.
case "$(wget -O- http://127.0.0.1:5001/photopack/hello.txt 2>&1 || true)" in
  *photo-bytes*) fail "the loopback address got through, it must be refused";;
esac
# A refused request never reaches the PhotoPack server.
case "$(wget -O- --header 'X-Test-Client: 8.8.8.8' http://127.0.0.1:5001/photopack/echo 2>&1 || true)" in
  *uri=*) fail "a refused request reached the PhotoPack server";;
esac

# From the home network, the request goes through, with the headers that PhotoPack needs.
[ "$(wget -qO- --header 'X-Test-Client: 192.168.1.20' http://127.0.0.1:5001/photopack/hello.txt)" = "photo-bytes" ] || fail "/photopack/hello.txt did not reach the server as /hello.txt"
line=$(wget -qO- --header 'X-Test-Client: 192.168.1.20' --header 'X-Real-IP: 192.0.2.1' http://127.0.0.1:5001/photopack/echo)
echo "$line"
case "$line" in *"uri=/echo "*) ;; *) fail "the prefix was not removed";; esac
case "$line" in *"real=192.168.1.20 "*) ;; *) fail "X-Real-IP is not the address nginx saw (a caller must not be able to choose it)";; esac
case "$line" in *"host=127.0.0.1:5001 "*) ;; *) fail "the Host header was not passed on";; esac
case "$line" in *"proto=http"*) ;; *) fail "X-Forwarded-Proto was not passed on";; esac

# The limit is for /photopack/ only: the rest of DSM answers everyone, as it did before.
[ "$(wget -qO- http://127.0.0.1:5001/other)" = "dsm" ] || fail "other paths must still go to DSM"
[ "$(wget -qO- --header 'X-Test-Client: 8.8.8.8' http://127.0.0.1:5001/other)" = "dsm" ] || fail "other paths must still go to DSM, from any address"
echo "the nginx file works"
CHECK
docker run --rm -v "$W_DOCKER/nginx.conf:/etc/nginx/nginx.conf:ro" -v "$W_DOCKER/photopack-dsm.conf:/snippet/photopack-dsm.conf:ro" \
  -v "$W_DOCKER/check.sh:/check.sh:ro" nginx:stable-alpine sh /check.sh
