import contextlib
import io
import os
import random
import shutil
import subprocess
import tempfile
import unittest

import asc_check_app as app


def der_integer(value):
    """An independent DER encoder, so the test does not just repeat the code it tests."""
    raw = value.to_bytes((value.bit_length() + 7) // 8 or 1, "big")
    if raw[0] & 0x80:
        raw = b"\x00" + raw
    return b"\x02" + bytes([len(raw)]) + raw


def der_signature(r, s):
    body = der_integer(r) + der_integer(s)
    return b"\x30" + (bytes([len(body)]) if len(body) < 0x80 else b"\x81" + bytes([len(body)])) + body


class DerToRaw(unittest.TestCase):
    def test_numbers_of_every_length(self):
        rng = random.Random(1)
        cases = [(1, 1), (255, 256), (2**255, 2**255 + 1), (2**256 - 1, 2**256 - 1)]
        cases += [(rng.getrandbits(bits_r), rng.getrandbits(bits_s)) for bits_r in (8, 100, 248, 255, 256) for bits_s in (8, 100, 248, 255, 256)]
        for r, s in cases:
            r, s = max(r, 1), max(s, 1)
            raw = app.der_to_raw(der_signature(r, s))
            self.assertEqual(len(raw), 64)
            self.assertEqual(raw, r.to_bytes(32, "big") + s.to_bytes(32, "big"))

    def test_garbage_is_refused(self):
        for data in (b"", b"\x00" * 10, b"\x30\x06\x03\x01\x00\x03\x01\x00", der_signature(2**260, 1)):
            with self.assertRaises(ValueError):
                app.der_to_raw(data)


@unittest.skipUnless(shutil.which("openssl"), "openssl is not installed")
class Token(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.key = os.path.join(self.dir, "key.p8")
        self.pub = os.path.join(self.dir, "key.pub")
        subprocess.run(["openssl", "genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-out", self.key], check=True, capture_output=True)
        subprocess.run(["openssl", "pkey", "-in", self.key, "-pubout", "-out", self.pub], check=True, capture_output=True)

    def tearDown(self):
        shutil.rmtree(self.dir, ignore_errors=True)

    def verify(self, token):
        header_and_payload, signature = token.rsplit(".", 1)
        raw = app.base64.urlsafe_b64decode(signature + "=" * (-len(signature) % 4))
        self.assertEqual(len(raw), 64)
        sig_file = os.path.join(self.dir, "sig.der")
        with open(sig_file, "wb") as f:
            f.write(der_signature(int.from_bytes(raw[:32], "big"), int.from_bytes(raw[32:], "big")))
        result = subprocess.run(
            ["openssl", "dgst", "-sha256", "-verify", self.pub, "-signature", sig_file],
            input=header_and_payload.encode(),
            capture_output=True,
        )
        return result.returncode == 0

    def test_the_signature_is_valid_every_time(self):
        # Signatures differ in length from time to time (30 to 33 byte numbers), so try many.
        for i in range(60):
            token = app.make_token(self.key, "ABCDE12345", "12345678-1234-1234-1234-123456789abc", now=1_800_000_000 + i)
            self.assertTrue(self.verify(token), "signature %d did not verify" % i)

    def test_the_claims(self):
        token = app.make_token(self.key, "ABCDE12345", "12345678-1234-1234-1234-123456789abc", now=1_800_000_000)
        header, payload, _ = token.split(".")
        decode = lambda part: app.json.loads(app.base64.urlsafe_b64decode(part + "=" * (-len(part) % 4)))
        self.assertEqual(decode(header), {"alg": "ES256", "kid": "ABCDE12345", "typ": "JWT"})
        self.assertEqual(
            decode(payload),
            {"iss": "12345678-1234-1234-1234-123456789abc", "iat": 1_800_000_000, "exp": 1_800_000_600, "aud": "appstoreconnect-v1"},
        )
        self.assertNotIn("=", token)


class Decisions(unittest.TestCase):
    env = {"ASC_KEY_FILE": "/nonexistent", "ASC_KEY": "ABCDE12345", "ASC_ISSUER": "12345678-1234-1234-1234-123456789abc"}

    def go(self, status, body, bundle="io.example.app"):
        out = io.StringIO()
        seen = {}

        def fetch(path, params, token):
            seen.update(path=path, params=params, token=token)
            if isinstance(status, Exception):
                raise status
            return status, body

        with contextlib.redirect_stdout(out):
            code = app.run(bundle, self.env, fetch_fn=fetch, token_fn=lambda *a: "token")
        return code, out.getvalue(), seen

    def test_the_app_exists(self):
        code, out, seen = self.go(200, {"data": [{"attributes": {"name": "PhotoPack"}}]})
        self.assertEqual(code, 0)
        self.assertIn("PhotoPack", out)
        self.assertNotIn("::error", out)
        self.assertEqual(seen["path"], "/v1/apps")
        self.assertEqual(seen["params"]["filter[bundleId]"], "io.example.app")
        self.assertEqual(seen["token"], "token")

    def test_the_app_is_missing_and_that_is_the_only_hard_stop(self):
        for body in ({"data": []}, {}):
            code, out, _ = self.go(200, body)
            self.assertEqual(code, 1)
            self.assertIn("::error", out)
            self.assertIn("io.example.app", out)
            self.assertIn("New App", out)

    def test_everything_else_only_warns(self):
        for status in (401, 403, 404, 429, 500, 503):
            code, out, _ = self.go(status, {})
            self.assertEqual(code, 0, status)
            self.assertIn("::warning", out)
            self.assertNotIn("::error", out)
        for error in (OSError("no network"), TimeoutError(), KeyError("ASC_KEY")):
            code, out, _ = self.go(error, {})
            self.assertEqual(code, 0)
            self.assertIn("::warning", out)

    def test_a_broken_token_function_never_blocks(self):
        def broken(*_):
            raise RuntimeError("boom")

        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            code = app.run("io.example.app", self.env, fetch_fn=lambda *a: (200, {}), token_fn=broken)
        self.assertEqual(code, 0)
        self.assertIn("::warning", out.getvalue())

    def test_usage(self):
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(app.main(["asc_check_app.py"]), 2)
            self.assertEqual(app.main(["asc_check_app.py", "  "]), 2)


if __name__ == "__main__":
    unittest.main()
