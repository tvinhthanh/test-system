# Internal Demo Deployment

Use Linux/macOS or Windows with Docker Desktop in Linux-container mode and
Git Bash. Run commands from the repository root. The deployment host needs
enough capacity for the Compose stack; the development laptop does not have
to be that host. Do not start Docker on a constrained laptop just to run the
checks below.

## Read-Only Preflight

```bash
bash server/atp.sh doctor
bash server/atp.sh doctor --pilot
```

`doctor` checks Docker Compose, a reachable Linux engine, curl, required config
and secrets, object-store fields, and Compose validation when the engine is
available. It does not start containers, edit config, install certificates,
open the firewall, contact the bucket or print credential values. Exit 0 means
the checked prerequisites passed; exit 1 means at least one failed.

The default permits a memory-store/dev configuration with a warning for trying
the app. `--pilot` additionally requires S3-compatible storage, staging/prod mode
and secure cookies. Neither mode certifies security, bucket access, available
capacity, backup quality or application health.

## Prepare The Deployment Host

1. Check out the intended commit on the deployment host.
2. Run `bash server/atp.sh init <hostname-or-LAN-IP>` there. Select an existing
   S3/R2/MinIO bucket for artifacts that must survive restart. Use a dedicated
   bucket/account scope and do not commit `backend/deploy/.env`.
3. Run `bash server/atp.sh doctor --pilot`. Resolve every failure before starting
   the pilot stack. A syntactically valid config does not prove S3 access.
4. Run `bash server/atp.sh up`, then `bash server/atp.sh seed` once for the first
   tenant. Seed prints the initial account and ingest token; treat that output
   as secret. Do not seed a second tenant accidentally during upgrades.
5. Configure the intended LAN/firewall access. For an internal Caddy CA, export
   it with `bash server/atp.sh ca` and trust it on the client machines/reporters.
   A test runner's localhost TLS bypass is not the tester deployment setup.

See [deployment configuration](../backend/deploy/README.md) for TLS, object
storage, monitoring and the production/staging differences.

## Acceptance Evidence

These checks must be performed on the intended deployment, not inferred from
the CI memory-store stack. Record commit, host, date, result and evidence in
the table when actually performed. Do not store passwords/tokens in evidence.

| Check | Required Result | Status |
| --- | --- | --- |
| Preflight | `doctor --pilot` passes on the deployment host | Pass 2026-12-03 (laptop pilot, see below) |
| Tester access | A second device signs in over trusted HTTPS at the configured address | Pending: tunnel serves Cloudflare HTTPS; sign-in from a second device not yet done |
| Daily workflow | Requirement -> case -> plan -> assignment -> failure/bug/evidence -> retest -> named release decision | Scripted pass 2026-12-03 (`live-manual-history.mjs`); team run is #5 |
| Restart persistence | Record IDs and evidence bytes, restart API/worker, then reopen the same history and download identical evidence | Pass 2026-12-03: unplanned engine crash, api/worker restart, full stack + S3 restart |
| Database backup | `backup`, list dumps with `backups`, and `backup-copy <off-host-destination>`; verify the destination is actually outside this host | Partial: `backup`/`backups`/`backup-copy` pass to a local folder; off-host copy (USB) pending |
| Artifact backup | Separate durable backup/versioning/retention for the object store, including config/key recovery | Partial: S3 volume tarball + credentials file taken with the store stopped; off-host copy pending, no versioning/retention |
| Restore drill | Restore DB and artifacts in an isolated environment; verify history, access, evidence bytes and worker recovery | Pass 2026-12-03 and 2026-12-06 (api answering 101 s after backup start, counts and 126/126 artifact bytes equal); worker started on the copy but job recovery not yet shown end to end ([drills](../docs/pilot-drills-2026-12-06.md)) |
| Team acceptance | Testers complete their own project cycle and record gaps/critical issues | Pending |
| Migration rollback | Update with a pre-update backup, then roll back to the previous commit and that backup | Pass 2026-12-06 in an isolated network: 57 s trigger to verified, counts equal; `update` now refuses to migrate without a backup ([drills](../docs/pilot-drills-2026-12-06.md)) |

`backup-copy` copies database dumps only. It does not copy the object-store
bucket, guarantee an off-host destination or perform a restore. Keep deployment
secrets recoverable through an approved secure backup; TOKEN_PEPPER is needed
for existing tokens and MFA enrollment. Never run `reset` on retained demo or
pilot data: it deletes the Compose data and backup volumes.

### Laptop pilot run, 2026-12-03

Commit `13e644e` (main `f8818ec` + docs). Host: the project laptop, Windows 10
Pro, 16 logical CPUs, 15.4 GB RAM (8 GB to Docker Desktop, Linux engine),
Docker Compose v5.1.4. Address: a Cloudflare quick tunnel
(`https://<random>.trycloudflare.com`, Cloudflare's certificate) to Caddy on
`https://localhost:8443`; no LAN port opened. Whether this laptop counts as
the pilot host is the project owner's call — issue #4 asks for a suitable
internal host.

- Config: `APP_ENV=staging`, `COOKIE_SECURE=true`, `MAIL=off` (staging
  refuses the plaintext mail catcher), `OBJSTORE=s3`. The bucket is a local
  SeaweedFS 4.56 container (the MinIO images are no longer pullable) with
  its own volume, reached through a local-only Caddy route on the tunnel
  host so the presigned URLs work from outside. That route needs
  `Cache-Control: no-transform`: Cloudflare otherwise compresses text
  objects and drops `Content-Length`, the api reads size 0 and the upload
  fails with `SIZE_MISMATCH`.
- `doctor --pilot`: pass. Reporter `npm run example` through the tunnel:
  13/13 artifacts. `live-check`, `live-manual-history`, `live-case-bulk`,
  `live-specialized-results` (system Chrome, via `https://localhost:8443`):
  all pass, with a dedicated tenant and maintainer.
- Persistence: 4 runs and 31 verified artifacts, every object's sha256 equal
  to the database row, unchanged after an unplanned Docker Desktop crash,
  after `restart api worker`, and after stopping the whole stack and the
  store. A quick tunnel gets a new name on every start, so DOMAIN,
  DASHBOARD_ORIGINS, PUBLIC_URL and OBJSTORE_ENDPOINT must be rewritten and
  api/worker/caddy recreated after cloudflared restarts.
- Backup and restore drill: `backup` (1.3 MB dump), `backup-copy` to a local
  folder, store volume tarred with the store stopped. Restored into a new
  network with a new Postgres (`restore.sh`: 38 runs, 116 results, 55
  migrations), a new store from the tarball and a new api: `migrate` applied
  0, the same 31/31 byte matches, sign-in, run list and an evidence download
  with the stored sha256. 92 s from backup start to verified restore.
- Found: `restore.sh` and `atp.sh` are checked out with CRLF on Windows
  (`core.autocrlf=true`), and bash in the Linux containers stops on
  `set -o pipefail`; the drill used a copy with CR removed. The `backups`
  volume holds zero-byte `.partial` dumps from earlier failed daily runs.
- Pending: sign-in from a second device, a copy of the backups off this
  host, artifact versioning/retention, and who accepts this host.

## For Testers Without The Source (QĐ-14)

- `bash server/atp.sh up` also packs the Playwright reporter into
  `backend/deploy/downloads/`; Caddy serves it at `https://<host>/downloads/`
  and the dashboard's CI tokens page prints the `npm install` line.
  `bash server/atp.sh reporter` re-packs it alone. Tarball names carry the
  version and a content hash; old ones are kept because lockfiles pin them.
- URL checks are off by default. Set `URLCHECK=on` in `backend/deploy/.env`
  and run `bash server/atp.sh up`: the script adds the compose profile
  `urlcheck`, which builds and starts the `checker` service (headless
  Chromium, about 1 GB of image). It runs on its own Docker network with the
  worker only and never opens loopback or link-local (cloud metadata)
  addresses. Private ranges stay closed unless `URLCHECK_ALLOW_PRIVATE=on`,
  which lets anyone who may run a check make this host open pages on those
  networks — turn it on only for a staging site on the office LAN.

## Self-Serve Sign-Up (QĐ-17)

Off by default. With `SIGNUP=on` (which needs `MAIL=smtp`; the api refuses
to start otherwise), anyone can ask to join an organization, workspace or
project by its id with a role. The form answers the same for every address
and mails a link (`https://<host>/signup#…`, one use, 24 hours); the account
exists only once that link is opened, and it sees nothing until an admin of
that node approves the request. Run `bash server/atp.sh restart` after
changing it.

## AI-Drafted Test Cases (QĐ-15)

Optional. `LLM_API_KEY` in `backend/deploy/.env` is the operator's Anthropic
API key, offered to every organization; leave it empty and only
organizations that save their own key can draft. The model, and whether an
organization uses its own key or the server's, are chosen in the dashboard
(Team → organization → AI settings) — there is no model setting in `.env`.
Run `bash server/atp.sh restart` after changing the key. The worker sends
the test type, the tester's description and, with URL checks on, the page's
structure to Anthropic; nothing is sent until a tester asks for drafts.

## Self-Hosted AI (QĐ-20)

Optional. Runs the model on this machine with Ollama, so investigations and
AI drafts never send anything to a cloud provider
([ADR-002](../docs/adr-002-ai-engine.md)).

```bash
bash server/atp.sh ai setup          # AI=on, default model llama3.2:3b, AI_GPU from nvidia-smi
bash server/atp.sh ai pull           # download the model (the only step that uses the internet)
bash server/atp.sh up                # start the stack with the ollama service
bash server/atp.sh ai status         # models present, loaded on GPU or CPU, GPU memory
bash server/atp.sh ai try            # one answer with timings: "eval rate" is tokens/s
bash server/atp.sh ai bench          # replay the investigation agent on ai-engine's smoke cases
bash server/atp.sh ai measure        # everything above in one go → ai-engine/results/measure-<time>.md
```

**On another machine, one file:** `server/ai-measure.sh` does all of it —
clones or updates the repository, writes a first-time localhost config
without questions, `ai setup`, `ai pull`, starts only the model server
(`ai up`), runs `ai measure` and copies the summary to
`~/atp-measure-latest.md`. Download it and run it from Git Bash:

```bash
curl -fsSLO https://raw.githubusercontent.com/tvinhthanh/test-system/main/server/ai-measure.sh
bash ai-measure.sh
```

Options as environment variables: `MODEL=…`, `RERANK=1` (also the
cross-encoder), `FULL=1` (whole stack), `BRANCH=…`, `DIR=…`.

`ai measure` is the one to run after setting up: it records the models and
GPU, the generation speed, the agent on 32 synthetic cases (E03) and, with
embeddings on, text vs vector vs hybrid retrieval (plus rerank when on), and
writes one Markdown page to send back.

`ai setup` also turns on failure embeddings (`EMBED=on`, model `bge-m3`):
the worker embeds failed results of the last 30 days, and investigations see
the failures closest in meaning that people already decided.

Optional reranking: `bash server/atp.sh ai rerank on` downloads the
cross-encoder `BAAI/bge-reranker-v2-m3` (~2.2 GB) into the `tei` volume and
sets `RERANK_URL`; `up` then starts `tei` on the CPU. It scores the closest
failures again before an investigation sees them. `ai rerank off` turns it
off.

Another model: `ai setup <tag>` then `ai pull`, `restart`. Sizing for a 4 GB
GPU (ADR-002 §2.1b): 3–4B models at 4-bit fit whole; 7–8B spill onto the CPU
and slow down sharply. Ollama sits on the internal `ainet` network with the
api and worker only; `ai pull` uses a separate one-off container with
egress.

**Monitoring.** With `EMBED=on` the worker exports
`triage_embed_last_success_timestamp_seconds` and `triage_embed_errors_total`;
Prometheus raises `EmbeddingsStalled` after 15 minutes without a successful
embedding sweep (usually: the ollama service is down or the model is not
pulled — `ai status`).

**Postgres image.** Since QĐ-20 week 4, `up` builds `atp/postgres:17.5-pgvector`
(`backend/deploy/postgres/Dockerfile`): the same `postgres:17.5-alpine` with
the pgvector extension compiled in (the build clones pgvector from GitHub).
Same base on purpose: an existing data volume keeps its collation, so
`update` needs no dump and restore.

**GPU on Windows.** Docker Desktop with the WSL 2 backend and a current
NVIDIA driver passes the GPU through; `ai status` shows `GPU` under
PROCESSOR and the card's memory. If it shows `CPU` or the GPU query fails,
fall back: install Ollama for Windows directly, set `AI=off` and
`LLM_BASE_URL=http://host.docker.internal:11434/v1` in `backend/deploy/.env`,
and block port 11434 from the network in Windows Firewall (Ollama has no
authentication).

## Auto Test, Site Scans And Runs From CI (QĐ-16)

Needs `URLCHECK=on`: cases run in browser sessions of the `checker`
service (`CHECKER_SESSIONS`, default 4, about 150 MB each). Testers keep
test accounts per environment in the dashboard; their passwords are sealed
with a key derived from `TOKEN_PEPPER` (changing the pepper means saving
them again) and never reach a model. AI drafting, step repairs and finding
sign-in steps use the organization's AI settings (see above); without a
key, cases written by hand still run. Steps really happen on the site — a
message is really sent — so point environments at staging. A deploy
pipeline starts runs with a token issued with **Start auto runs**
(`project:autorun`); the dashboard's Auto test page has the step.

## Local Dev Stack Without Owner MFA

On a throwaway local stack (`APP_ENV=dev`), `bash server/dev-owner-mfa.sh off`
turns org owners who have no MFA into `org_admin`, so the dashboard opens
without the TOTP enrolment screen; `on <email>` restores the owner role and
`status` lists organization roles. It edits the database directly (no audit
row) and refuses any other `APP_ENV`. Never use it on a pilot or shared host.

## Regression Tests

```bash
bash -n server/atp.sh
bash server/tests/doctor.sh
```

The regression suite uses a fake Docker CLI and a temporary repository with
spaces in its path. It checks stopped/non-Linux engines, missing Compose,
invalid config, memory-store restrictions, cookie settings, placeholders and
missing secrets/config. It verifies no credential is printed and config is
unchanged. Passing these tests is not evidence of a successful deployment.
