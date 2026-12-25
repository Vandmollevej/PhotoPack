#!/usr/bin/env python3
"""Asks App Store Connect whether the app exists, before the long build starts.

    asc_check_app.py <bundle id>

It reads ASC_KEY_FILE, ASC_KEY and ASC_ISSUER from the environment (asc-credentials.sh puts them there) and
uses only the Python standard library and the openssl command.

What it does with the answer:
  * The app exists:               the build goes on.
  * App Store Connect answers that there is no such app: the build stops, because the upload would fail at the end.
  * Anything else (the key is rejected, no network, a slow answer): only a warning. The signing step of the build
    does its own login and will fail with its own message, so a mistake in this check can never block a release.
"""
import base64
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

API = "https://api.appstoreconnect.apple.com"


def b64url(data):
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def der_to_raw(der, size=32):
    """Turns an ECDSA signature from OpenSSL (DER) into the r||s form that a JWT wants."""

    def read_length(buf, i):
        n = buf[i]
        i += 1
        if n < 0x80:
            return n, i
        count = n & 0x7F
        return int.from_bytes(buf[i:i + count], "big"), i + count

    if len(der) < 8 or der[0] != 0x30:
        raise ValueError("the signature is not a DER sequence")
    _, i = read_length(der, 1)
    out = b""
    for _ in range(2):
        if der[i] != 0x02:
            raise ValueError("the signature has no INTEGER where one is expected")
        n, i = read_length(der, i + 1)
        value = der[i:i + n].lstrip(b"\x00")
        i += n
        if len(value) > size:
            raise ValueError("a number in the signature is too long")
        out += value.rjust(size, b"\x00")
    return out


def make_token(key_file, key_id, issuer, now=None, lifetime=600):
    """A JWT as App Store Connect wants it: ES256, the key id in the header, valid for ten minutes."""
    now = int(time.time()) if now is None else int(now)
    header = {"alg": "ES256", "kid": key_id, "typ": "JWT"}
    payload = {"iss": issuer, "iat": now, "exp": now + lifetime, "aud": "appstoreconnect-v1"}
    signing_input = (
        b64url(json.dumps(header, separators=(",", ":")).encode())
        + "."
        + b64url(json.dumps(payload, separators=(",", ":")).encode())
    )
    der = subprocess.run(
        ["openssl", "dgst", "-sha256", "-sign", key_file],
        input=signing_input.encode(),
        capture_output=True,
        check=True,
    ).stdout
    return signing_input + "." + b64url(der_to_raw(der))


def fetch(path, params, token):
    """GET from the API. Returns (HTTP status, decoded JSON)."""
    url = API + path + "?" + urllib.parse.urlencode(params)
    request = urllib.request.Request(url, headers={"Authorization": "Bearer " + token, "Accept": "application/json"})
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            return response.status, json.load(response)
    except urllib.error.HTTPError as error:
        try:
            body = json.load(error)
        except Exception:  # an error page that is not JSON
            body = {}
        return error.code, body


def say(level, message):
    print("::%s title=App Store Connect::%s" % (level, message))


def run(bundle_id, env, fetch_fn=fetch, token_fn=make_token):
    try:
        token = token_fn(env["ASC_KEY_FILE"], env["ASC_KEY"], env["ASC_ISSUER"])
        status, body = fetch_fn("/v1/apps", {"filter[bundleId]": bundle_id, "limit": "1"}, token)
    except Exception as error:  # no network, no openssl, a missing variable: never block the build for this
        say("warning", "Could not ask App Store Connect (%s). The build goes on without this check." % type(error).__name__)
        return 0

    if status == 200:
        apps = body.get("data") or []
        if apps:
            name = (apps[0].get("attributes") or {}).get("name") or "?"
            print("App Store Connect has an app record for %s (%s)." % (bundle_id, name))
            return 0
        say(
            "error",
            "No app with the bundle ID %s exists in App Store Connect yet, so an upload would fail at the end of the build. "
            "Create it: App Store Connect -> Apps -> + -> New App, platform iOS, and choose this bundle ID "
            "(register it first under developer.apple.com -> Certificates, Identifiers & Profiles -> Identifiers if it is not in the list). "
            "Then run this workflow again." % bundle_id,
        )
        return 1
    if status in (401, 403):
        say(
            "warning",
            "App Store Connect did not accept the API key for this check (HTTP %d). The build goes on, but if signing fails next, "
            "check that ASC_KEY_ID, ASC_ISSUER_ID and the .p8 file belong together, and that the key has the role Admin or App Manager." % status,
        )
        return 0
    say("warning", "App Store Connect answered HTTP %d to the check. The build goes on without it." % status)
    return 0


def main(argv):
    if len(argv) != 2 or not argv[1].strip():
        print("usage: asc_check_app.py <bundle id>", file=sys.stderr)
        return 2
    return run(argv[1].strip(), os.environ)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
