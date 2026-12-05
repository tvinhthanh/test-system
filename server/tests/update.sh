#!/usr/bin/env bash
# `atp.sh update` migrates forward only, so the backup taken before it is the
# only rollback point. A failed backup must stop the update before anything is
# pulled or started.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
temp_root="$(cd "${TMPDIR:-/tmp}" && pwd -P)"
sandbox=$(mktemp -d "$temp_root/atp-update.XXXXXXXX")
sandbox=$(cd "$sandbox" && pwd -P)
case "$sandbox" in "$temp_root"/atp-update.*) ;; *) exit 1 ;; esac
trap 'rm -rf -- "$sandbox"' EXIT
mkdir -p "$sandbox/repo/server" "$sandbox/repo/backend/deploy" "$sandbox/bin"
cp "$ROOT/server/atp.sh" "$sandbox/repo/server/atp.sh"
cp "$ROOT/server/tests/fixtures/doctor.env" "$sandbox/repo/backend/deploy/.env"
log="$sandbox/calls"
# Fake docker and git: record every call; the backup exec fails on request.
cat >"$sandbox/bin/docker" <<'FAKE'
#!/usr/bin/env bash
printf 'docker %s\n' "$*" >>"$CALLS"
case "$*" in *' exec -T backup '*) [ "${BACKUP_FAILS:-0}" != 1 ] || exit 1 ;; esac
exit 0
FAKE
cat >"$sandbox/bin/git" <<'FAKE'
#!/usr/bin/env bash
printf 'git %s\n' "$*" >>"$CALLS"
case "$*" in *'rev-parse HEAD') echo 0123456789abcdef ;; esac
exit 0
FAKE
printf '#!/usr/bin/env bash
exit 0
' >"$sandbox/bin/curl"   # the api answers /healthz
chmod +x "$sandbox/bin/docker" "$sandbox/bin/git" "$sandbox/bin/curl"
export PATH="$sandbox/bin:$PATH" CALLS="$log"

: >"$log"; status=0
BACKUP_FAILS=1 bash "$sandbox/repo/server/atp.sh" update >"$sandbox/out" 2>&1 || status=$?
[ "$status" -ne 0 ] || { echo 'FAIL: update succeeded although the backup failed'; cat "$sandbox/out"; exit 1; }
if grep -qE 'git .*pull|docker .* up( |$)' "$log"; then
  echo 'FAIL: update pulled or started the stack without a rollback point'; cat "$log"; exit 1
fi
grep -q 'no rollback point' "$sandbox/out" || { echo 'FAIL: refusal does not say why'; cat "$sandbox/out"; exit 1; }
echo 'PASS: failed backup stops update before pull/up'

: >"$log"
bash "$sandbox/repo/server/atp.sh" update >"$sandbox/out" 2>&1 || true
backup_line=$(grep -n ' exec -T backup ' "$log" | head -1 | cut -d: -f1)
pull_line=$(grep -n 'git .*pull' "$log" | head -1 | cut -d: -f1)
[ -n "$backup_line" ] && [ -n "$pull_line" ] && [ "$backup_line" -lt "$pull_line" ] ||
  { echo 'FAIL: backup must come before pull'; cat "$log"; exit 1; }
echo 'PASS: backup is taken before the code changes'
