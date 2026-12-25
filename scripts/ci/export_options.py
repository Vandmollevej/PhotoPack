#!/usr/bin/env python3
"""Writes the export options that make xcodebuild sign an archive for the App Store and upload it to TestFlight.

    export_options.py <team id> <output file>

The file is written with plistlib, so it is always a valid property list, whatever the team id looks like.
"""
import plistlib
import re
import sys


def build(team_id):
    if not re.fullmatch(r"[A-Z0-9]{10}", team_id or ""):
        raise ValueError("the team id must be exactly 10 capital letters and digits")
    return {
        # The App Store build, which is also what TestFlight takes. The certificate and the profile are the
        # distribution ones. Xcode fetches them from Apple, or has Apple make them (cloud signing), when the archive is
        # exported, and they need no registered iPhone.
        "method": "app-store-connect",
        # Upload straight to App Store Connect instead of leaving a file behind.
        "destination": "upload",
        "teamID": team_id,
        "signingStyle": "automatic",
        "uploadSymbols": True,
        # The build number is the run number of the workflow, and Xcode must leave it alone.
        "manageAppVersionAndBuildNumber": False,
    }


def main(argv):
    if len(argv) != 3:
        print("usage: export_options.py <team id> <output file>", file=sys.stderr)
        return 2
    try:
        options = build(argv[1].strip())
    except ValueError as error:
        print("export_options.py: %s" % error, file=sys.stderr)
        return 2
    with open(argv[2], "wb") as f:
        plistlib.dump(options, f)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
