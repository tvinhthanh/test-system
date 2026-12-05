#!/usr/bin/env bash
# Every tracked script must check out with LF, Windows (core.autocrlf=true)
# included: a CRLF copy mounted into a Linux container stops bash at
# `set -o pipefail\r` (restore drill, 2026-12-03).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"
bad=0
while IFS= read -r -d '' f; do
  [ -f "$f" ] || continue
  head -c2 "$f" | grep -q '^#!' || continue
  eol=$(git check-attr eol -- "$f" | sed 's/.*: eol: //')
  if [ "$eol" != lf ]; then printf 'FAIL: %s checks out without eol=lf (%s)\n' "$f" "$eol"; bad=1; fi
done < <(git ls-files -z)
[ "$bad" = 0 ] || exit 1
echo 'PASS: every tracked script checks out with LF'
