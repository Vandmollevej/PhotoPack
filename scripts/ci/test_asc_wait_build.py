import contextlib
import io
import os
import tempfile
import unittest

import asc_wait_build as wait

ENV = {"ASC_KEY_FILE": "/nonexistent", "ASC_KEY": "ABCDE12345", "ASC_ISSUER": "12345678-1234-1234-1234-123456789abc"}


def build(number="21", processing="VALID", internal="READY_FOR_BETA_TESTING", expired=False):
    """An answer of /v1/builds with one build and its TestFlight details."""
    body = {
        "data": [
            {
                "type": "builds",
                "id": "B1",
                "attributes": {"version": number, "processingState": processing, "expired": expired},
                "relationships": {"buildBetaDetail": {"data": {"type": "buildBetaDetails", "id": "D1"}}},
            }
        ]
    }
    if internal is not None:
        body["included"] = [{"type": "buildBetaDetails", "id": "D1", "attributes": {"internalBuildState": internal}}]
    return 200, body


NOT_LISTED = (200, {"data": []})


class Harness:
    """A scripted App Store Connect, and a clock that only moves when the code sleeps."""

    def __init__(self, answers):
        self.answers = list(answers)
        self.calls = []
        self.tokens = []
        self.clock = 0
        self.sleeps = []
        self.said = []

    def fetch(self, path, params, token):
        self.calls.append((path, dict(params)))
        if path == "/v1/apps":
            return 200, {"data": [{"id": "APP1"}]}
        answer = self.answers.pop(0)
        if isinstance(answer, Exception):
            raise answer
        return answer

    def token(self, key_file, key_id, issuer):
        self.tokens.append((key_file, key_id, issuer))
        return "token-%d" % len(self.tokens)

    def sleep(self, seconds):
        self.sleeps.append(seconds)
        self.clock += seconds

    def run(self, env=None, **kwargs):
        return wait.run(
            "io.example.app",
            21,
            ENV if env is None else env,
            fetch_fn=self.fetch,
            token_fn=self.token,
            sleep_fn=self.sleep,
            now_fn=lambda: self.clock,
            say=self.said.append,
            **kwargs
        )

    @property
    def builds_calls(self):
        return [c for c in self.calls if c[0] == "/v1/builds"]


class Judge(unittest.TestCase):
    def test_what_the_states_mean(self):
        for processing, internal, expected in [
            ("VALID", "READY_FOR_BETA_TESTING", "ready"),
            ("VALID", "IN_BETA_TESTING", "ready"),
            ("VALID", "", "ready"),
            ("VALID", "IN_EXPORT_COMPLIANCE_REVIEW", "ready"),
            ("VALID", "PROCESSING", "wait"),
            ("PROCESSING", "", "wait"),
            ("PROCESSING", "PROCESSING", "wait"),
            (None, "", "wait"),
            ("INVALID", "", "fail"),
            ("FAILED", "PROCESSING", "fail"),
            ("VALID", "MISSING_EXPORT_COMPLIANCE", "fail"),
            ("VALID", "PROCESSING_EXCEPTION", "fail"),
            ("VALID", "EXPIRED", "fail"),
        ]:
            self.assertEqual(wait.judge(processing, internal)[0], expected, (processing, internal))
        self.assertEqual(wait.judge("VALID", "READY_FOR_BETA_TESTING", expired=True)[0], "fail")


class Run(unittest.TestCase):
    def test_a_build_that_is_ready_at_once(self):
        h = Harness([build()])
        self.assertEqual(h.run(), 0)
        self.assertEqual(h.sleeps, [])
        path, params = h.builds_calls[0]
        self.assertEqual(params["filter[app]"], "APP1")
        self.assertEqual(params["filter[version]"], "21")
        self.assertEqual(params["include"], "buildBetaDetail")
        self.assertEqual(h.tokens, [("/nonexistent", "ABCDE12345", "12345678-1234-1234-1234-123456789abc")] * 1)
        self.assertTrue(any("ready for testing" in line for line in h.said), h.said)

    def test_it_waits_while_apple_is_processing(self):
        h = Harness([NOT_LISTED, NOT_LISTED, build(processing="PROCESSING", internal=None), build(internal="PROCESSING"), build()])
        self.assertEqual(h.run(), 0)
        self.assertEqual(len(h.builds_calls), 5)
        self.assertEqual(h.sleeps, [30, 30, 30, 30])
        self.assertEqual(len(h.tokens), 5, "a new token for every round")

    def test_a_build_that_apple_turns_down(self):
        for processing in ("INVALID", "FAILED"):
            h = Harness([build(processing="PROCESSING", internal=None), build(processing=processing, internal=None)])
            self.assertEqual(h.run(), 1, processing)
            self.assertTrue(any(line.startswith("::error title=TestFlight::") for line in h.said), h.said)
            self.assertTrue(any("e-mail" in line for line in h.said))

    def test_a_build_that_needs_the_export_compliance_answer(self):
        h = Harness([build(internal="MISSING_EXPORT_COMPLIANCE")])
        self.assertEqual(h.run(), 1)
        self.assertTrue(any("export compliance" in line for line in h.said))

    def test_it_gives_up_waiting_with_a_warning_not_an_error(self):
        h = Harness([build(processing="PROCESSING", internal=None)] * 100)
        self.assertEqual(h.run(timeout=300, interval=30), 0)
        self.assertGreaterEqual(h.clock, 300)
        self.assertLess(h.clock, 400)
        self.assertTrue(any(line.startswith("::warning title=TestFlight::") and "5 minutes" in line for line in h.said), h.said)

    def test_the_same_message_is_not_repeated(self):
        h = Harness([build(processing="PROCESSING", internal=None)] * 3 + [build()])
        self.assertEqual(h.run(), 0)
        processing_lines = [line for line in h.said if "still processing" in line]
        self.assertEqual(len(processing_lines), 1, h.said)

    def test_a_key_that_is_not_accepted_only_warns(self):
        for status in (400, 401, 403, 404):
            h = Harness([(status, {})])
            self.assertEqual(h.run(), 0, status)
            self.assertEqual(len(h.builds_calls), 1, "asking again would not help")
            self.assertTrue(any("::warning" in line and "HTTP %d" % status in line for line in h.said), h.said)

    def test_server_errors_and_network_errors_are_tried_again(self):
        h = Harness([(503, {}), OSError("no network"), (429, {}), build()])
        self.assertEqual(h.run(), 0)
        self.assertEqual(len(h.builds_calls), 4)
        self.assertEqual(h.sleeps, [30, 30, 30])

    def test_five_failures_in_a_row_give_a_warning(self):
        h = Harness([(500, {})] * 10)
        self.assertEqual(h.run(), 0)
        self.assertEqual(len(h.builds_calls), 5)
        self.assertTrue(any("::warning" in line for line in h.said))

    def test_a_answer_in_an_unexpected_shape_never_crashes(self):
        h = Harness([(200, {"data": "oops"}), (200, {"data": [None]}), (200, ["not", "an", "object"])] * 3)
        self.assertEqual(h.run(), 0)
        self.assertTrue(any("::warning" in line for line in h.said))

    def test_an_app_that_does_not_exist_only_warns(self):
        h = Harness([])
        h.fetch = lambda path, params, token: (200, {"data": []})
        out = []
        code = wait.run("io.example.missing", 21, ENV, fetch_fn=h.fetch, token_fn=h.token, sleep_fn=h.sleep, now_fn=lambda: 0, say=out.append)
        self.assertEqual(code, 0)
        self.assertTrue(any("no app with the bundle ID io.example.missing" in line for line in out), out)

    def test_the_job_summary_is_written(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "summary.md")
            env = dict(ENV, GITHUB_STEP_SUMMARY=path)
            self.assertEqual(Harness([build()]).run(env=env), 0)
            self.assertEqual(Harness([build(processing="INVALID", internal=None)]).run(env=env), 1)
            with open(path, encoding="utf-8") as f:
                text = f.read()
            self.assertIn("TestFlight build 21 is ready", text)
            self.assertIn("TestFlight build 21 is not usable", text)

    def test_the_beta_details_are_matched_by_id(self):
        body = {
            "data": [
                {
                    "id": "B1",
                    "attributes": {"processingState": "VALID"},
                    "relationships": {"buildBetaDetail": {"data": {"id": "D2"}}},
                }
            ],
            "included": [
                {"type": "buildBetaDetails", "id": "D1", "attributes": {"internalBuildState": "EXPIRED"}},
                {"type": "buildBetaDetails", "id": "D2", "attributes": {"internalBuildState": "READY_FOR_BETA_TESTING"}},
            ],
        }
        self.assertEqual(Harness([(200, body)]).run(), 0)


class Main(unittest.TestCase):
    def test_wrong_use(self):
        with contextlib.redirect_stderr(io.StringIO()):
            for argv in (["x"], ["x", "id"], ["x", "id", "abc"], ["x", " ", "21"], ["x", "id", "21", "extra"], ["x", "id", ""]):
                self.assertEqual(wait.main(argv), 2, argv)


if __name__ == "__main__":
    unittest.main()
