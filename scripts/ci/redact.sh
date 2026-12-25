#!/usr/bin/env bash
# A filter for log output that ends up in a public place: the logs of a public repository's workflow runs can be read
# by anyone. It hides what could name a person: the name inside a signing identity ("Apple Distribution: Name (TEAMID)"),
# e-mail addresses, and the names of teams and accounts.
#
#   some-command 2>&1 | bash scripts/ci/redact.sh
#
# It is a best-effort filter and no guarantee. Print only what is needed, and never a whole certificate or profile.
set -euo pipefail
export LC_ALL=C

script=$(mktemp)
trap 'rm -f "$script"' EXIT
cat > "$script" <<'SED'
s/(Apple Development|Apple Distribution|iPhone Developer|iPhone Distribution|iOS Development|iOS Distribution|Mac Developer|Mac App Distribution|Developer ID Application|Developer ID Installer|3rd Party Mac Developer Application|3rd Party Mac Developer Installer): [^()"]*\([A-Za-z0-9]{10}\)/\1: <name hidden>/g
s/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/<email hidden>/g
s/([Tt]eam|[Aa]ccount|[Pp]rovider|[Pp]ublisher)( [Nn]ame)? (['"])[^'"]*(['"])/\1\2 \3<name hidden>\4/g
s/(Team Name|Developer Name|Account Holder|Account Name|Provider Name|Full Name|Legal Name|Organization Name): .*/\1: <name hidden>/g
SED
sed -E -f "$script"
