# Pilot drills, 2026-12-06 (issues #3–#7)

What an agent could actually run and verify on the laptop pilot stack
(Compose project `atp`, Cloudflare quick tunnel) for the open GĐ1–GĐ6
issues, and what is still missing. Nothing here is a team acceptance, a
soak, or a staging VPS; those stay open in their issues.

## Setup

- Repo: `main` `1b03143` + this branch. Host: the project laptop (Windows 10
  Pro, Docker Engine 29.5.2, Compose 5.1.4). Same host as the
  [2026-12-03 laptop pilot run](../server/README.md#laptop-pilot-run-2026-12-03).
- Live stack: `APP_ENV=staging`, `COOKIE_SECURE=true`, `OBJSTORE=s3`
  (SeaweedFS 4.56 in container `minio`), reached through
  `https://<random>.trycloudflare.com`.
- Images: "new" = `atp/backend:local` as running, tagged `drill-new`
  (`sha256:ea89377…`); "prev" = built from `11bed8b` (migrations up to
  0055), tagged `drill-prev` (`sha256:b139902…`).
- Drills ran in an isolated Docker network `atpdrill` with their own
  Postgres (`atp/postgres:17.5-pgvector`), their own SeaweedFS and their own
  api/worker containers. The live `api`, `worker` and `checker` were **not**
  restarted (another session was using them); restart persistence keeps its
  2026-12-03 evidence.
- Drill accounts (`*@drill.test`) were created only in the restored copies,
  with generated passwords that were never written to the repo.

## Finding: 49 "verified" artifacts have no bytes

Every `artifacts` row with `status='verified'` was fetched from the live
bucket over S3 and hashed:

| Artifacts | Created | Result |
| --- | --- | --- |
| 126 | 2026-12-03 → 2026-12-05 (since `OBJSTORE=s3`) | 126/126 sha256 equal to the row |
| 49 | 2026-11-16 → 2026-11-24 (memory-store demo) | 404 in the bucket |

The 49 rows were written while the demo ran with `OBJSTORE=memory`; their
bytes went with that process. The rows still say `verified`, so those
results show evidence that cannot be downloaded. Not changed here: whether
to mark them missing or delete those runs is the owner's decision. Every
artifact written since the S3 switch survived the crash and restarts of
2026-12-03 and today's checks.

## Drill A: backup → new environment → verify (#4, #7)

| Step | Result |
| --- | --- |
| `backup.sh` in the live `backup` container | 15.1 MB dump in 2 s |
| Artifact export over S3 (by key, stored by sha256) | 126 objects, 84 distinct files, 19 MB with the dump; 15 s for both |
| New Postgres + `restore.sh` | 3 s; 61 runs, 216 results, 0 pending jobs, 56 migrations |
| New SeaweedFS, objects PUT back by key | 126/126, then 126/126 sha256 match |
| `migrate` (new image) on the restored copy | applied 0 |
| api + worker (new image) | api `/healthz` 200; worker pools started |
| **Backup start → api answering on the copy** | **101 s** |
| Sign-in (viewer, CSRF double submit) | 200 |
| Run list / evidence download through the api | 200 / 200, sha256 equal to the row |
| Counts live vs restored | 61 runs, 216 results, 175 verified artifacts, 102 cases, migration 56 — equal |

The restore needed the `.gitattributes` fix below: the worktree's
`restore.sh` was checked out with CRLF and stopped at
`set: pipefail: invalid option name`, exactly as on 2026-12-03; after
re-checkout with `eol=lf` it ran unmodified.

Worker on the restored copy: **not proven end to end.** It started its
`run.finished`, `ai.investigation` and `aisuggest.draft` pools against the
copy and reported healthy on its own port (`:9090`; the image's default
healthcheck probes the api port, which compose overrides). The one job
still `running` at backup time (`autotest.draft`, 30 min lease) was not
picked up after its lease ran out. That is expected here: that pool only
starts with `URLCHECK=on`, which the drill turned off. A fresh ingest
(create → events → finish → `run.finished`) was then sent to the copy, but
the Docker engine stopped answering at about 00:35 UTC (see below) before
the result could be read. `backend/test/restore` covers worker recovery in
CI against a seeded world; on a real host this step still has to be
repeated with the full set of worker pools.

## Drill B: migration and rollback (#7)

Prev = `11bed8b` (no 0056), new = current (0056 adds two columns to
`auto_drafts`). The pre-update database is the live dump with 0056 undone
exactly (`DROP COLUMN rejected, try_drafts`; delete version 56): prev
`migrate` applied 0 on it and the prev api served it.

1. Pre-update: 61 runs, 216 results, 175 verified artifacts, 102 cases,
   migration 55. Rollback point D0 taken with `backup.sh` (15.1 MB, 4 s).
2. Update: new `migrate` applied `0056_auto_draft_review`; new api healthy.
   One write after the update (a user `after-update@drill.test`).
3. Rollback trigger (simulated: "smoke fails after update"). Code-only
   rollback is impossible: prev `migrate` on the updated database exits 1
   with `database has 0056_auto_draft_review applied but this binary does
   not know it — older binary against newer schema`.
4. Rollback: `restore.sh` D0 into a new database (5 s), prev `migrate`
   applied 0, prev api + worker started, viewer sign-in 200, run list 200,
   evidence download sha256 equal.
5. **Trigger → verified rollback: 57 s.** Counts equal to step 1; the
   post-update user is gone (0 rows), as a rollback to D0 must do.

Rollback rule this gives (for the staging runbook, #7): trigger = smoke or
E2E fails after `update`, or the api does not answer `/healthz`, or the
owner calls it; owner = whoever ran `update` (the project owner until a
staging operator is named). Action = previous commit + previous image +
D0 restored into a **new** database, then switch `DATABASE_URL`. Writes
made after the update are lost; say so before rolling back.

## Fixes in this branch

- `server/atp.sh update` ran migrations even when the backup before it
  failed (`warn … continuing`), leaving no rollback point for forward-only
  migrations. It now backs up **before** pulling, stops when the backup
  fails, and prints the previous commit as the rollback point.
  `server/tests/update.sh` fails without the change (verified red, then green).
- `.gitattributes` pins `eol=lf` for `*.sh` and the fake-docker fixture.
  `server/tests/eol.sh` checks every tracked script with a shebang; it
  failed on 9 scripts before the change. Both tests run in the CI `server`
  job.

## Security checks through the tunnel (#6, partial)

| Check | Result |
| --- | --- |
| HTTP → HTTPS | 301 to `https://` |
| Session/CSRF cookies | `Secure; SameSite=Lax` (session also `HttpOnly`, by code) |
| Login without CSRF token / from a foreign `Origin` | 403 / 403 |
| Runs and artifact content without a session | 401 / 401 |
| Ingest with a bogus token | 401 |
| Bucket path without signature (`/atp-artifacts`, `?list-type=2`) | 403 |
| `/metrics`, `/debug/pprof/`, Prometheus API paths | only the SPA's `index.html` (fallback); nothing internal exposed |
| API responses | HSTS, `nosniff`, `X-Frame-Options: DENY`, `no-referrer` |
| **Dashboard HTML (`/`)** | **no CSP, no `X-Frame-Options`/`frame-ancestors`, no `nosniff`, no HSTS** |

The last row is a finding: the committed `backend/deploy/caddy/Caddyfile`
adds only `Cache-Control` to the static site, so ATP's own dashboard
would be flagged by ATP's own `check_security` step (SPEC §1.18b QĐ-19:
HSTS, CSP, clickjacking, nosniff). The session cookie being `SameSite=Lax` limits
clickjacking of a signed-in page, but the gate should not rely on it. Not
changed here (the Caddyfile on this host carries local-only tunnel edits);
it is listed as remaining work in #6.

## Other findings

- The live `backups` volume holds 8 zero-byte `atp-*.dump.partial` files
  from failed daily runs: `backup.sh` does not remove its partial file when
  `pg_dump` fails, and nothing reports the failure. Not changed here.
- The live SeaweedFS reads its S3 credentials file from a temporary
  scratchpad folder bind-mounted from the host. When that folder is cleaned
  (reboot, temp cleanup) the store will not start. Move it to a durable,
  backed-up path before relying on this host.
- Backups made today are on this laptop (scratchpad and the `backups`
  volume). That is not an off-host backup.

## Laptop capacity incident (during this session)

At about 00:35 UTC the Docker Desktop engine stopped answering (API 500s,
`docker ps` hung), and the live stack returned 502 through the tunnel and
on `https://localhost:8443`. `vmmem` stood at about 7.2 GB of the 8 GB
given to Docker. At the same moment the host was running the full `atp`
stack, Ollama, a Supabase stack, another project's containers, another
session's Go test Postgres and the six drill containers. The drill
containers were removed once the engine answered again. This is
evidence for #4 and #6: a shared 8 GB laptop is not a pilot host, and
drills of this size need a host of their own.

## What is still missing, by issue

- **#3**: nothing; CI 46982931476 on `f8818ec` passed all jobs including
  E2E with `live-specialized-results.mjs` (see `frontend/PLAN.md`).
- **#4**: owner names/accepts the host and firewall scope; sign-in from a
  second device; DB dump and artifact copy actually stored off this host;
  host (not container) restart; acceptor recorded.
- **#5**: a tester team running their own project cycle; cannot be done by
  an agent.
- **#6**: agreed workload/thresholds; load/stress/spike and a 24–72 h soak
  on a licensed host that is not this laptop (`backend/test/soak` says so
  itself); dashboard security headers; authorised pentest; two pilot
  cycles.
- **#7**: a VPS (none exists); staging HTTPS/secrets/durable storage,
  monitoring/alerting, off-host backup; repeat Drills A and B there with
  real smoke/E2E and capacity numbers; team approval.
