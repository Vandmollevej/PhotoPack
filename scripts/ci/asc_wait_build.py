#!/usr/bin/env python3
"""Waits until App Store Connect has processed an uploaded build, and says whether TestFlight can use it.

    asc_wait_build.py <bundle id> <build number>

An upload is accepted within a minute. Then Apple spends a few minutes (sometimes much longer) processing it, and only
after that does the build show up in TestFlight. A build that Apple finds something wrong with is turned down during
that time, and the reason comes by e-mail only. This script asks App Store Connect until it knows how it went.

It reads ASC_KEY_FILE, ASC_KEY and ASC_ISSUER from the environment (asc-credentials.sh puts them there), and uses only
the Python standard library and the openssl command.

Exit status:
  0  the build is ready, or the question could not be answered (a warning: the upload itself has worked)
  1  Apple says the build is unusable, or something has to be done in App Store Connect before it can be used
"""
import os
import sys
import time

import asc_check_app as asc

READY_STATES = ("READY_FOR_BETA_TESTING", "IN_BETA_TESTING")
FAILED_PROCESSING = ("FAILED", "INVALID")


class Stop(Exception):
    """Asking again would not help."""


class Retry(Exception):
    """Worth asking again later."""


def judge(processing, internal, expired=False):
    """What the states mean. Returns ("wait" | "ready" | "fail", a sentence)."""
    if expired:
        return "fail", "The build has expired."
    if processing in FAILED_PROCESSING:
        return "fail", (
            "Apple could not process the build (state %s). The reason is in the e-mail that Apple sends to the "
            "account holder, and under the build in App Store Connect -> TestFlight." % processing
        )
    if internal == "MISSING_EXPORT_COMPLIANCE":
        return "fail", (
            "The build waits for the export compliance answer. In App Store Connect -> TestFlight -> the build, "
            "answer the question about encryption (the app uses only what the operating system offers). "
            "ITSAppUsesNonExemptEncryption in the app should have made that unnecessary."
        )
    if internal in ("PROCESSING_EXCEPTION", "EXPIRED"):
        return "fail", "TestFlight cannot use the build (state %s). Look under the build in App Store Connect." % internal
    if processing == "VALID" and (internal in READY_STATES or internal == ""):
        return "ready", "The build is processed and ready for testing in TestFlight."
    if processing == "VALID" and internal != "PROCESSING":
        return "ready", "The build is processed (TestFlight state %s)." % internal
    return "wait", "Apple is still processing the build (%s, %s)." % (processing or "not listed yet", internal or "no TestFlight state yet")


def _get(fetch_fn, path, params, token):
    status, body = fetch_fn(path, params, token)
    if status == 200:
        return body
    if status == 429 or status >= 500:
        raise Retry("HTTP %d" % status)
    raise Stop("App Store Connect answered HTTP %d" % status)


def _build_and_state(body):
    """The first build in an answer, and the TestFlight state that came with it. (None, "") when the build is not listed yet."""
    builds = body.get("data") or []
    if not builds:
        return None, ""
    build = builds[0]
    wanted = (((build.get("relationships") or {}).get("buildBetaDetail") or {}).get("data") or {}).get("id")
    internal = ""
    for item in body.get("included") or []:
        if item.get("type") == "buildBetaDetails" and (wanted is None or item.get("id") == wanted):
            internal = (item.get("attributes") or {}).get("internalBuildState") or ""
            break
    return build, internal


def _finish(level, message, build_number, env, say):
    """Prints the outcome as a workflow annotation, and into the job summary when there is one."""
    if level == "error":
        say("::error title=TestFlight::%s" % message)
        code = 1
    elif level == "warning":
        say("::warning title=TestFlight::%s" % message)
        code = 0
    else:
        say(message)
        code = 0
    summary = env.get("GITHUB_STEP_SUMMARY")
    if summary:
        heading = {"error": "TestFlight build %s is not usable", "warning": "TestFlight build %s: not confirmed"}.get(
            level, "TestFlight build %s is ready"
        )
        with open(summary, "a", encoding="utf-8") as f:
            f.write("### %s\n\n%s\n" % (heading % build_number, message))
    return code


def run(
    bundle_id,
    build_number,
    env,
    fetch_fn=asc.fetch,
    token_fn=asc.make_token,
    sleep_fn=time.sleep,
    now_fn=time.monotonic,
    timeout=2400,
    interval=30,
    say=print,
):
    started = now_fn()
    app_id = None
    failures = 0
    last = None

    while True:
        try:
            # A token lasts only ten minutes, and this may go on for much longer: make a new one every time.
            token = token_fn(env["ASC_KEY_FILE"], env["ASC_KEY"], env["ASC_ISSUER"])
            if app_id is None:
                apps = _get(fetch_fn, "/v1/apps", {"filter[bundleId]": bundle_id, "limit": "1"}, token).get("data") or []
                if not apps:
                    raise Stop("App Store Connect has no app with the bundle ID %s" % bundle_id)
                app_id = apps[0]["id"]
            body = _get(
                fetch_fn,
                "/v1/builds",
                {
                    "filter[app]": app_id,
                    "filter[version]": str(build_number),
                    "sort": "-uploadedDate",
                    "limit": "5",
                    "include": "buildBetaDetail",
                },
                token,
            )
            build, internal = _build_and_state(body)
            failures = 0
        except Stop as stop:
            return _finish(
                "warning",
                "%s, so the build cannot be followed here. The upload itself has worked: look under TestFlight in App Store Connect." % stop,
                build_number,
                env,
                say,
            )
        except Exception as error:  # a network hiccup, a server error, an answer in a shape that was not expected
            failures += 1
            if failures >= 5:
                return _finish(
                    "warning",
                    "App Store Connect could not be asked (%s). The upload itself has worked: look under TestFlight in App Store Connect."
                    % type(error).__name__,
                    build_number,
                    env,
                    say,
                )
            sleep_fn(interval)
            continue

        attributes = (build or {}).get("attributes") or {}
        verdict, text = judge(attributes.get("processingState"), internal, attributes.get("expired") is True)
        if verdict == "ready":
            return _finish("ok", "Build %s: %s" % (build_number, text), build_number, env, say)
        if verdict == "fail":
            return _finish("error", "Build %s: %s" % (build_number, text), build_number, env, say)
        if text != last:
            say(text)
            last = text
        if now_fn() - started >= timeout:
            return _finish(
                "warning",
                "Apple had not finished processing build %s after %d minutes. The upload itself has worked: look under TestFlight in App Store Connect later."
                % (build_number, timeout // 60),
                build_number,
                env,
                say,
            )
        sleep_fn(interval)


def main(argv):
    if len(argv) != 3 or not argv[1].strip() or not argv[2].strip().isdigit():
        print("usage: asc_wait_build.py <bundle id> <build number>", file=sys.stderr)
        return 2
    return run(argv[1].strip(), int(argv[2].strip()), os.environ)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
