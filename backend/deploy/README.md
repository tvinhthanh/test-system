# deploy/ — hình dạng triển khai (SPEC §6.1, §11.5)

Một image, mọi binary (`Dockerfile`); một `compose.yml` dựng đủ staging:
Postgres 17.5 (locale UTF-8 — điều kiện của identity; **chỉ nhận TLS**, cert do
`pgtls` chạy một lần tạo), `migrate` chạy một lần
rồi thoát, `api`, `worker`, Prometheus với rule §6.4 (`prometheus/alerts.yml`),
Caddy là listener TLS duy nhất (phục vụ `frontend/dist`, proxy `/v1`), và
container `backup` chạy `backup/backup.sh` mỗi ngày. Đã dựng và kiểm thật
17-09-2026 trên Docker Desktop (xem cuối file).

## Dựng staging

> Trên một máy cá nhân, `server/atp.sh` ở gốc repo làm các bước dưới đây (sinh secret, build dashboard trong container, up, tenant đầu tiên, backup, xuất CA). Phần này là các lệnh thô nếu muốn tự làm.

```bash
cd backend
cp deploy/.env.example deploy/.env        # điền POSTGRES_PASSWORD, TOKEN_PEPPER, DOMAIN, DASHBOARD_ORIGINS, OBJSTORE_*
(cd ../frontend && npm ci && npm run build)   # Caddy mount ../frontend/dist
docker compose -f deploy/compose.yml --env-file deploy/.env up -d --build
docker compose -f deploy/compose.yml --env-file deploy/.env ps      # api, worker, postgres: healthy

# tenant đầu tiên — admin là container chạy một lần
C="docker compose -f deploy/compose.yml --env-file deploy/.env run --rm admin"
$C org create -name Acme -slug acme                 # → ID
$C ws create -org <org> -name Payments              # → ID
$C project create -ws <ws> -name checkout           # → ID
$C user create -email alice@example.com -password '…' -verified
$C role grant -user <user> -level project -scope <project> -role member
$C token issue -project <project> -name github-actions   # Plaintext in một lần
```

Dashboard: `https://$DOMAIN`. Reporter: `ATP_URL=https://$DOMAIN`. Prometheus
chỉ nghe loopback của host (`127.0.0.1:9091`); `/metrics` của api/worker không
bao giờ ra khỏi mạng compose (label theo project là dữ liệu nội bộ).

Deploy lại: `up -d --build` — `migrate` chạy lại (idempotent), `api`/`worker`
chờ nó xong (`service_completed_successfully`) rồi mới lên.

## Những gì §11.5 đòi và ở đâu

| §11.5 | Ở đâu |
|---|---|
| TLS mọi nơi + HSTS | Caddy tự lấy cert cho `DOMAIN` (Let's Encrypt; `localhost` → CA nội bộ), http→https; HSTS do api phát (`httpx.BrowserPolicy`, khi `COOKIE_SECURE=true`) |
| CORS chỉ origin dashboard | `DASHBOARD_ORIGINS` — config từ chối `*` |
| Không leak stack/SQL | `httpx.Cause` → log một dòng ERROR, client nhận thông điệp chung |
| TLS tới Postgres | `pgtls` (`cmd/pgtls`) tạo CA + cert server vào volume `pgtls`; `postgres/pg_hba.conf` chỉ `hostssl` + SCRAM; mọi client `sslmode=verify-full&sslrootcert=/tls/ca.crt` |
| Secrets qua env, có `.env.example` | `deploy/.env.example`; `deploy/.env` bị `.gitignore` |
| Log có correlation id, không token | access log `request_id`; T3 kiểm log không lộ bí mật |
| Container non-root, image pin, healthcheck | distroless `nonroot` (uid 65532), mọi image pin tag, `HEALTHCHECK` bằng `cmd/healthcheck` (distroless không có curl); `read_only`, `cap_drop ALL`, `no-new-privileges` |
| Backup hằng ngày + restore thử | container `backup` (volume `backups`), `test/restore/` + `backup/restore.sh` |

**Không có bucket (dev/CI):** `OBJSTORE=memory`, `OBJSTORE_MEMORY_ADDR=:9100` (đã đặt
trong compose) và `OBJSTORE_ENDPOINT=https://$DOMAIN/_objstore` — Caddy chuyển
`/_objstore/*` vào bucket giả trong process api, reporter ngoài container upload
được thật (kiểm 17-09: `npm run example` qua `https://localhost` → 6/6 artifact).
Object mất khi api restart; chỉ để demo và cho job `e2e` của CI. Đổi Caddyfile
phải `docker compose restart caddy` — bind mount không tự reload.

**Tải reporter và URL check (QĐ-14):** `server/atp.sh up` đóng gói reporter
Playwright vào `deploy/downloads/` (bị `.gitignore`), Caddy mount thư mục đó
read-only và phục vụ `/downloads/` công khai (tarball `immutable`, `index.json`
`no-cache`). URL check tắt mặc định: `URLCHECK=on` làm `atp.sh` thêm
`--profile urlcheck`, compose build `../../checker` thành service `checker`
(Chromium headless, không publish cổng, `cap_drop ALL`, `no-new-privileges`)
trên network `checknet` chỉ có worker — Postgres/api/Prometheus không cùng
network. Proxy trong checker chặn loopback/link-local luôn, dải private trừ khi
`URLCHECK_ALLOW_PRIVATE=on`. Worker gọi `URLCHECK_URL` (mặc định
`http://checker:8090`) qua `platform/outbound`. Chạy compose tay thì nhớ
`--profile urlcheck` khi đã bật.

**AI soạn case (QĐ-15):** api và worker đọc `LLM_API_KEY` (key của người vận hành; trống = chỉ organization có key riêng mới dùng được) qua `env_file`; model và nguồn key chọn trên dashboard. Worker gọi `api.anthropic.com` (hoặc `LLM_BASE_URL`) từ network `default` — cần egress HTTPS. Key riêng của organization nằm trong bảng `ai_settings`, niêm phong bằng khóa dẫn từ `TOKEN_PEPPER` (đổi pepper = phải lưu lại key).

**Auto test (QĐ-16):** chạy trong checker (`URLCHECK=on`): worker mở phiên trình duyệt qua `POST /sessions` của checker (tối đa `CHECKER_SESSIONS`, mặc định 4) và gửi từng bước; bước là dữ liệu, checker diễn giải bằng locator Playwright và giữ trình duyệt trong site của environment. Mật khẩu tài khoản test nằm trong `environment_accounts`, niêm phong bằng khóa dẫn từ `TOKEN_PEPPER`; chỉ worker mở ra để gửi cho checker. Kết quả vào plan (execution + ảnh, object store như bằng chứng thủ công) và test run (JUnit import nội bộ). CI gọi `POST /v1/auto-runs` với token `project:autorun`.

**Prod khác staging ở đâu:** `APP_ENV=prod` đòi `DATABASE_URL` có
`sslmode=verify-full` (hoặc `verify-ca`) — compose này đã nối như vậy, nên prod
chạy nguyên trạng khi có `OBJSTORE=s3` thật và `COOKIE_SECURE=true`. CA của
`pgtls` sống trong volume `pgtls` (20 năm, không bao giờ tự thay); cert server 5
năm, `pgtls` cấp lại khi còn < 30 ngày ở lần `up` kế tiếp — sau đó
`docker compose restart postgres` (Postgres đọc cert lúc khởi động). Dùng
Postgres managed thì bỏ service `postgres` + `pgtls`, đặt `DATABASE_URL` với
`sslmode=verify-full&sslrootcert=<CA của nhà cung cấp>`. Volume `backups` phải được copy ra
khỏi host (object storage có versioning) — backup cùng đĩa với DB không phải
backup. WAF/bot management: §11.7, chưa cần ở quy mô design partner.

## Máy không có cổng public (laptop, máy văn phòng): `TUNNEL=on`

Một named Cloudflare Tunnel đưa `https://$DOMAIN` về máy này: không mở cổng
router, không cần IP tĩnh, và tên miền **không đổi** khi khởi động lại (quick
tunnel đổi tên mỗi lần, kéo theo DOMAIN, mail và cấu hình CI đã phát đi).
`server/atp.sh` thêm `compose.tunnel.yml` khi `TUNNEL=on`:

- `cloudflared` gọi ra Cloudflare bằng `TUNNEL_TOKEN`; Cloudflare giữ cert
  public của `$DOMAIN`.
- Caddy đọc `caddy/Caddyfile.tunnel`: HTTP `:8081` chỉ trong mạng compose cho
  `cloudflared` (báo api `X-Forwarded-Proto: https`, tin `X-Forwarded-For` từ
  tunnel để giới hạn theo IP đếm đúng người dùng), và cùng site đó trên
  `127.0.0.1:443` bằng CA nội bộ cho người vận hành và health check. 80/443
  **chỉ** mở trên 127.0.0.1; không xin cert Let's Encrypt.
- Định tuyến dùng chung `caddy/routes.caddy` với `Caddyfile` thường, nên hai
  chế độ không lệch nhau.

Các bước (một lần):

1. Một tên miền đã gắn vào Cloudflare (DNS do Cloudflare quản lý).
2. Zero Trust → Networks → Tunnels → **Create a tunnel** (Cloudflared) → chép
   token ở bước "install connector" (chỉ token, không chạy lệnh cài).
3. Trong tunnel đó: **Public hostname** `atp.<tên-miền>` → service
   `HTTP` `caddy:8081`.
4. Artifact: R2 → tạo bucket (vd. `atp-artifacts-pilot`) → **Manage R2 API
   tokens** → token *Object Read & Write* chỉ cho bucket đó. Presigned URL của
   reporter đi thẳng tới R2, không qua laptop và tunnel.
5. `deploy/.env`:

   ```
   TUNNEL=on
   TUNNEL_TOKEN=<token bước 2>
   DOMAIN=atp.<tên-miền>
   DASHBOARD_ORIGINS=https://atp.<tên-miền>
   PUBLIC_URL=https://atp.<tên-miền>
   APP_ENV=staging
   COOKIE_SECURE=true
   OBJSTORE=s3
   OBJSTORE_ENDPOINT=https://<account-id>.r2.cloudflarestorage.com
   OBJSTORE_REGION=auto
   OBJSTORE_BUCKET=atp-artifacts-pilot
   OBJSTORE_ACCESS_KEY=…
   OBJSTORE_SECRET_KEY=…
   ```

   `APP_ENV=staging` từ chối `MAIL` dạng mail catcher: để `MAIL=off` hoặc SMTP
   thật.
6. `bash server/atp.sh doctor --pilot` → `bash server/atp.sh up`. Reporter
   trong CI của khách: `ATP_URL=https://atp.<tên-miền>`.

Máy phải luôn chạy khi cắm sạc (không ngủ, gập máy không làm gì) và Docker
Desktop tự khởi động khi đăng nhập; mọi service có `restart: unless-stopped`.
Tắt máy thì CI của khách vẫn chạy (reporter không đổi verdict của Playwright)
nhưng run trong lúc đó không vào ATP. Backup vẫn phải copy ra khỏi máy
(`atp.sh backup-copy`).

Đã kiểm 20-12-2026 (Docker Desktop 29.0.1, Windows 11): `caddy validate` cho
cả hai Caddyfile; compose ghép đúng (cổng 127.0.0.1, `cloudflared` chỉ có khi
`TUNNEL=on`); Caddy chế độ tunnel trả 200 cho `/healthz`, `/`, `/v1/session`
qua `http://caddy:8081` từ mạng compose và qua `https://localhost`. **Chưa**
kiểm với tunnel và tên miền thật.

## Chạy gate T5 / T2 trên host

`test/soak` và `test/load` tự build binary và cần Postgres — chúng **không**
chạy trong compose mà chạy cạnh nó, trỏ vào Postgres của compose (mở tạm
`ports: ["127.0.0.1:5432:5432"]` cho service `postgres`, hoặc chạy trên cùng
host qua `docker compose exec`). Ví dụ soak 24 h với S3 thật:

```bash
docker compose -f deploy/compose.yml --env-file deploy/.env cp pgtls:/tls/ca.crt ./pg-ca.crt   # CA để kiểm server
export TEST_DATABASE_URL="postgres://atp:$POSTGRES_PASSWORD@127.0.0.1:5432/atp?sslmode=verify-full&sslrootcert=$PWD/pg-ca.crt"
SOAK_TEST=1 SOAK_DURATION=24h SOAK_SAMPLE=1m SOAK_JOB_RETENTION=1h \
SOAK_OBJSTORE=s3 OBJSTORE_ENDPOINT=… OBJSTORE_BUCKET=… OBJSTORE_ACCESS_KEY=… OBJSTORE_SECRET_KEY=… \
go test -count=1 -v -timeout 80h ./test/soak/ | tee soak-24h.log
```

(`SOAK_OBJSTORE` đưa `OBJSTORE=s3` và các `OBJSTORE_*` vào binary mà harness
khởi động; không đặt thì harness dùng `memory` như trên laptop.) Máy phát tải
nên là máy khác với Postgres — số của T2 đo trên laptop là số chỉ dấu
(`GATES.md` §T2).

## Đã kiểm 17-09-2026 (Docker Desktop 29.0.1, Windows)

`docker build`: image 19,8 MB, `USER nonroot:nonroot`, healthcheck `/app/healthcheck`.
Config validation chạy trong container (`OBJSTORE=memory` với `APP_ENV=staging`
→ thoát mã 2 với thông điệp đúng). `compose up` với `APP_ENV=dev`/`memory`
(không có S3 trên laptop): `migrate` áp 12 migration rồi thoát 0; `api`,
`worker`, `postgres` **healthy**; `backup` chạy dump đầu tiên ngay khi lên
(12 KB, có `schema_migrations`); DB tạo với `en_US.UTF-8`. Qua Caddy
`https://localhost`: `/` → SPA 200, `/healthz` → ok, `/v1/session` → 200 với
`Strict-Transport-Security`, `X-Content-Type-Options: nosniff`, cookie
`Secure`. Prometheus: 3 target `up`, rule §6.4 + `atp-soak` nạp đủ. Tenant tạo
qua `run --rm admin`; ingest một run qua Caddy → 201/200/200; worker resolve
xong (`stable_test_id` có, job `done`); `sum(ingest_requests_total)` thấy
được từ Prometheus. `down -v` sạch. Lần hai (cùng ngày): reporter thật qua `https://localhost`
với `OBJSTORE_ENDPOINT=https://localhost/_objstore` → 6/6 artifact upload;
`frontend/scripts/live-check.mjs` với `ATP_UI=https://localhost` → 10 bước, 30 call
`/v1` sạch — đúng chuỗi mà job `e2e` của `.github/workflows/ci.yml` chạy mỗi push.
