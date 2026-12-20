#!/usr/bin/env bash
# ATP on your own machine — every server command in one script.
#
# Turns a personal computer (Linux, macOS, or Windows with Docker Desktop +
# Git Bash) into the ATP server: Postgres (TLS), migrate, api, worker,
# Prometheus, daily backups, and Caddy serving the dashboard over HTTPS —
# the stack of backend/deploy/compose.yml, driven from here.
#
#   ./server/atp.sh init [host]     first time: write the config (secrets generated;
#                                   HTTPS_PORT=8443 HTTP_PORT=8080 … init when 443/80 are taken)
#   ./server/atp.sh up              build the dashboard + images, start everything
#   ./server/atp.sh seed            first organization, project, owner account, CI token
#   ./server/atp.sh status          what runs, and is the api healthy
#   ./server/atp.sh doctor [--pilot] read-only deployment prerequisites
#
# Everything else:
#   down | restart | logs [service] | update
#   token <project-id> [name]       a new CI token (or use the dashboard: CI tokens)
#   admin <args…>                   the operator CLI (org/ws/project/user/role/token/audit…)
#   backup | backups | backup-copy <dir>
#   ca [file]                       export Caddy's root certificate for other devices
#   firewall                        open HTTPS_PORT (tcp+udp) and HTTP_PORT: Windows (Git Bash/WSL),
#                                   ufw, firewalld, iptables or nftables
#   reporter                        re-pack the Playwright reporter served at /downloads/ (up does it too)
#   ai setup [model]                self-hosted AI (QĐ-20): Ollama on this machine, the default model,
#                                   AI_GPU=nvidia when nvidia-smi works; then: ai pull, up
#   ai pull [model] | ai status | ai try [model]
#   ai up                           start only the model server (ollama, and tei when RERANK=on)
#   ai bench [model] [args…]        replay the investigation agent on ai-engine's smoke cases
#                                   against the local model; report in ai-engine/results/
#   ai retrieval [model]            text vs vector vs hybrid on ai-engine's retrieval set
#   ai rerank on|off                cross-encoder reranking (tei, CPU): downloads the model, sets RERANK_URL
#   ai measure [model]              all of status, try, bench (E03, 32 cases) and retrieval in one go;
#                                   writes ai-engine/results/measure-<time>.md to send back
#   reset                           stop and DELETE ALL DATA (asks first)
#
# TUNNEL=on in the config: no public port — a named Cloudflare Tunnel brings
# https://$DOMAIN to this machine (compose.tunnel.yml, deploy/README.md).
#
# Requirements: docker (with compose v2; the dashboard is built in a Node
# container, so no Node needed here), git (for update), openssl or /dev/urandom.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEPLOY="$ROOT/backend/deploy"
ENV_FILE="$DEPLOY/.env"
# Git Bash rewrites /app/… arguments into Windows paths; docker must see them as they are.
export MSYS_NO_PATHCONV=1

# Paths handed to docker are native ones (C:/… on Windows): with path
# conversion off, docker would read a Git Bash /c/… or /tmp/… literally.
host_path() { if command -v cygpath >/dev/null 2>&1; then cygpath -m "$1"; else echo "$1"; fi; }
# URLCHECK=on in the config also runs the URL checker, SANDBOX=on sandboxd
# and its two images, AI=on the model server (compose profiles);
# AI_GPU=nvidia gives the model server the GPU (compose.gpu.yml); RERANK=on
# adds the cross-encoder (tei).
dc() {
	local profile=() files=(-f "$(host_path "$DEPLOY/compose.yml")")
	if [ -f "$ENV_FILE" ] && [ "$(grep -E '^URLCHECK=' "$ENV_FILE" | tail -1 | cut -d= -f2- | tr -d '\r')" = on ]; then
		profile=(--profile urlcheck)
	fi
	if [ -f "$ENV_FILE" ] && [ "$(grep -E '^SANDBOX=' "$ENV_FILE" | tail -1 | cut -d= -f2- | tr -d '\r')" = on ]; then
		profile+=(--profile scripts)
	fi
	if [ -f "$ENV_FILE" ] && [ "$(grep -E '^AI=' "$ENV_FILE" | tail -1 | cut -d= -f2- | tr -d '\r')" = on ]; then
		profile+=(--profile ai)
		if [ "$(grep -E '^RERANK=' "$ENV_FILE" | tail -1 | cut -d= -f2- | tr -d '\r')" = on ]; then
			profile+=(--profile rerank)
		fi
		if [ "$(grep -E '^AI_GPU=' "$ENV_FILE" | tail -1 | cut -d= -f2- | tr -d '\r')" = nvidia ]; then
			files+=(-f "$(host_path "$DEPLOY/compose.gpu.yml")")
		fi
	fi
	# TUNNEL=on: reached through a named Cloudflare Tunnel, no public port (compose.tunnel.yml).
	if [ -f "$ENV_FILE" ] && [ "$(grep -E '^TUNNEL=' "$ENV_FILE" | tail -1 | cut -d= -f2- | tr -d '\r')" = on ]; then
		files+=(-f "$(host_path "$DEPLOY/compose.tunnel.yml")")
	fi
	# ${a[@]+…}: an empty array under `set -u` is an error in macOS's bash 3.2.
	docker compose "${files[@]}" --env-file "$(host_path "$ENV_FILE")" ${profile[@]+"${profile[@]}"} "$@"
}
say() { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m!!\033[0m %s\n' "$*" >&2; }
die() { printf '\033[1;31mxx\033[0m %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "$1 is not installed ($2)"; }
need_env() { [ -f "$ENV_FILE" ] || die "no config yet — run: $0 init"; }
# A field ("ProjectID", "Plaintext"…) of the admin CLI's JSON answer.
field() { grep -o "\"$1\": *\"[^\"]*\"" | head -1 | sed 's/.*: *"\(.*\)"/\1/'; }
env_get() { { grep -E "^$1=" "$ENV_FILE" || true; } | tail -1 | cut -d= -f2-; }
# The dashboard's address as browsers see it: the port only when Caddy is not on 443.
https_port() { local p; p=$(env_get HTTPS_PORT); echo "${p:-443}"; }
url_for() { if [ "$2" = 443 ]; then echo "https://$1"; else echo "https://$1:$2"; fi; }
base_url() { url_for "$(env_get DOMAIN)" "$(https_port)"; }
# Asks this machine's Caddy for /healthz under the name it serves ($DOMAIN
# only — it has no certificate for localhost), without depending on the
# machine reaching its own public name.
healthy() {
	local domain port; domain=$(env_get DOMAIN); port=$(https_port)
	curl -skf --resolve "$domain:$port:127.0.0.1" "$(url_for "$domain" "$port")/healthz" >/dev/null 2>&1 ||
		curl -skf "$(url_for "$domain" "$port")/healthz" >/dev/null 2>&1
}

secret() {
	if command -v openssl >/dev/null 2>&1; then openssl rand -hex "$1"
	else head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'; fi
}

# The address other machines on the network reach this one at — a guess to
# confirm, not a truth (VPNs and several network cards fool it).
lan_ip() {
	local ip=""
	if command -v ip >/dev/null 2>&1; then
		ip=$(ip route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p')
	elif command -v ipconfig >/dev/null 2>&1; then
		ip=$(ipconfig 2>/dev/null | tr -d '\r' | grep -iE "IPv4" | grep -oE "([0-9]{1,3}\.){3}[0-9]{1,3}" | grep -vE "^(127|169\.254)\." | head -1)
	fi
	echo "${ip:-localhost}"
}

wait_healthy() {
	say "waiting for $(base_url)/healthz"
	for _ in $(seq 1 60); do
		if healthy; then
			say "api is up"; return 0
		fi
		sleep 3
	done
	dc ps; die "the api did not answer in 3 minutes — look at: $0 logs api"
}

cmd_init() {
	need docker "https://docs.docker.com/get-docker/"
	if [ -f "$ENV_FILE" ]; then
		warn "$ENV_FILE exists — left as it is (delete it to start over; the secrets in it protect your data)"
		return 0
	fi
	local host="${1:-}"
	if [ -z "$host" ]; then
		local guess; guess=$(lan_ip)
		read -r -p "Address other devices will use to open the dashboard [$guess]: " host || true
		host="${host:-$guess}"
	fi
	# Another server owns 443? Run: HTTPS_PORT=8443 HTTP_PORT=8080 $0 init
	local port="${HTTPS_PORT:-443}" hport="${HTTP_PORT:-80}"
	case "$port$hport" in *[!0-9]*) die "HTTPS_PORT and HTTP_PORT must be numbers" ;; esac
	local url; url=$(url_for "$host" "$port")
	local store="memory" endpoint="$url/_objstore" bucket="" key="" skey="" appenv="dev"
	echo
	echo "Artifacts (screenshots, videos, traces) need a bucket to survive a restart."
	echo "  1) none — keep them in memory, lost when the api restarts (fine to try things out)"
	echo "  2) an S3 / R2 / MinIO bucket I have"
	read -r -p "Choose [1]: " choice || true
	if [ "${choice:-1}" = "2" ]; then
		store="s3"; appenv="staging"
		read -r -p "  Endpoint URL (e.g. https://<account>.r2.cloudflarestorage.com): " endpoint
		read -r -p "  Bucket: " bucket
		read -r -p "  Access key: " key
		read -r -s -p "  Secret key: " skey; echo
	fi
	cp "$DEPLOY/.env.example" "$ENV_FILE"
	set_kv() { # key value — replace or append, value taken literally
		local k="$1" v="$2" tmp; tmp=$(mktemp)
		awk -v k="$k" -v v="$v" 'BEGIN{done=0} $0 ~ "^"k"=" {print k"="v; done=1; next} {print} END{if(!done) print k"="v}' "$ENV_FILE" >"$tmp"
		mv "$tmp" "$ENV_FILE"
	}
	set_kv POSTGRES_PASSWORD "$(secret 24)"
	set_kv TOKEN_PEPPER "$(secret 32)"
	# Ready for SANDBOX=on (script runs, QĐ-19): the worker and sandboxd share it.
	set_kv SANDBOX_TOKEN "$(secret 32)"
	set_kv DOMAIN "$host"
	set_kv HTTPS_PORT "$port"
	set_kv HTTP_PORT "$hport"
	# Exactly the origin browsers send — Caddy serves $DOMAIN only, so the
	# server itself opens the dashboard at this address too, not localhost.
	set_kv DASHBOARD_ORIGINS "$url"
	set_kv PUBLIC_URL "$url"
	set_kv APP_ENV "$appenv"
	set_kv OBJSTORE "$store"
	set_kv OBJSTORE_ENDPOINT "$endpoint"
	set_kv OBJSTORE_BUCKET "$bucket"
	set_kv OBJSTORE_ACCESS_KEY "$key"
	set_kv OBJSTORE_SECRET_KEY "$skey"
	chmod 600 "$ENV_FILE" 2>/dev/null || true
	say "wrote $ENV_FILE (secrets generated; back this file up — without TOKEN_PEPPER every token and MFA enrolment is lost)"
	echo "    Sign-in with Google/GitHub, email (invitations, forgot password) and self-serve"
	echo "    sign-up are off; turn them on in that file (OAUTH_*, MAIL=smtp, SIGNUP=on — sign-up"
	echo "    needs MAIL=smtp) and run: $0 restart"
	if [ "$host" != localhost ]; then
		echo "    Other devices reach it at $url — open the ports with: $0 firewall"
		echo "    they must also trust its certificate: after up, run $0 ca"
	fi
	echo "Next: $0 up"
}

# The dashboard is built in a throwaway Node 22 container (the Node CI uses),
# from a copy of frontend/ without its node_modules: the working copy's
# node_modules is never touched — on a machine that is also a developer's,
# `npm ci` there would wipe the modules a running dev server or editor holds
# (and npm 11 would rewrite package-lock.json). Only dist/ comes back.
build_ui() {
	say "building the dashboard in a Node 22 container (frontend/dist)"
	mkdir -p "$ROOT/frontend/dist"
	docker run --rm \
		-v "$(host_path "$ROOT/frontend"):/src:ro" \
		-v "$(host_path "$ROOT/frontend/dist"):/out" \
		-v atp-npm-cache:/root/.npm \
		-e OWNER="$(id -u):$(id -g)" \
		node:22-alpine sh -ec '
			mkdir /build
			cd /src && tar --exclude=./node_modules --exclude=./dist --exclude=./test-results -cf - . | tar -xf - -C /build
			cd /build && npm ci --no-audit --no-fund --loglevel=error && npm run build
			rm -rf /out/* && cp -r dist/. /out/
			# The container is root: hand dist/ back to whoever ran this, or a
			# later npm run build / rm -rf dist on this machine is refused.
			chown -R "$OWNER" /out 2>/dev/null || true'
}

# The Playwright reporter as an npm tarball that Caddy serves at /downloads/
# (QĐ-14): a test project installs it from this server, without a copy of
# the ATP repository. Packed like the dashboard is built, in a throwaway
# Node container from a copy of reporter/playwright; only the tarball and
# index.json come back (reporter/playwright/scripts/pack-for-server.mjs
# explains the file names and why old tarballs stay).
build_reporter() {
	say "packing the Playwright reporter (backend/deploy/downloads)"
	mkdir -p "$DEPLOY/downloads"
	docker run --rm \
		-v "$(host_path "$ROOT/reporter/playwright"):/src:ro" \
		-v "$(host_path "$DEPLOY/downloads"):/out" \
		-v atp-npm-cache:/root/.npm \
		node:22-alpine sh -ec '
			mkdir /build
			cd /src && tar --exclude=./node_modules --exclude=./dist --exclude=./test-results -cf - . | tar -xf - -C /build
			cd /build && npm ci --no-audit --no-fund --loglevel=error && npm run build
			node scripts/pack-for-server.mjs /out'
}

cmd_up() {
	need_env; need docker "https://docs.docker.com/get-docker/"
	case ",$(env_get DASHBOARD_ORIGINS)," in
		*",$(base_url),"*) ;;
		*) warn "DASHBOARD_ORIGINS in $ENV_FILE does not list $(base_url) — signed-in changes from that address will be refused" ;;
	esac
	build_ui
	build_reporter
	say "building images and starting the stack"
	dc up -d --build
	wait_healthy
	cmd_status
}

cmd_status() {
	need_env
	dc ps --format 'table {{.Service}}\t{{.State}}\t{{.Status}}'
	local url; url=$(base_url)
	if healthy; then
		say "dashboard: $url  (reporter: ATP_URL=$url)"
	else
		warn "$url/healthz does not answer from here"
	fi
}

cmd_doctor() {
	local pilot=false failures=0 daemon=false value key
	case "${1:-}" in
		"") [ "$#" -eq 0 ] || die "usage: $0 doctor [--pilot]" ;;
		--pilot) [ "$#" -eq 1 ] || die "usage: $0 doctor [--pilot]"; pilot=true ;;
		*) die "usage: $0 doctor [--pilot]" ;;
	esac
	say "read-only deployment checks (no containers started or config changed)"
	if ! command -v docker >/dev/null 2>&1; then
		warn "FAIL: docker is not installed"; failures=$((failures + 1))
	else
		if docker compose version >/dev/null 2>&1; then say "PASS: Docker Compose available"
		else warn "FAIL: Docker Compose v2 is unavailable"; failures=$((failures + 1)); fi
		if value=$(docker info --format '{{.OSType}}' 2>/dev/null); then
			value=${value//$'\r'/}
			if [ "$value" = linux ]; then daemon=true; say "PASS: Linux Docker engine reachable"
			else warn "FAIL: switch Docker Desktop to Linux containers"; failures=$((failures + 1)); fi
		else warn "FAIL: Docker engine unreachable; start Docker Desktop on the deployment host"; failures=$((failures + 1)); fi
	fi
	if ! command -v curl >/dev/null 2>&1; then
		warn "FAIL: curl is required for deployment health checks"; failures=$((failures + 1))
	fi
	if [ ! -f "$ENV_FILE" ]; then
		warn "FAIL: deployment config missing; run $0 init on the deployment host"
		failures=$((failures + 1))
	else
		for key in POSTGRES_PASSWORD TOKEN_PEPPER DOMAIN DASHBOARD_ORIGINS; do
			value=$(env_get "$key" || true)
			case "$value" in
				""|*change-me*|*'<account>'*) warn "FAIL: $key is missing or still a placeholder"; failures=$((failures + 1)) ;;
			esac
		done
		value=$(env_get TOKEN_PEPPER || true)
		if [ "${#value}" -lt 32 ]; then warn "FAIL: TOKEN_PEPPER must contain at least 32 bytes"; failures=$((failures + 1)); fi
		if [ "$(env_get OBJSTORE || true)" = s3 ]; then
			for key in OBJSTORE_ENDPOINT OBJSTORE_BUCKET OBJSTORE_ACCESS_KEY OBJSTORE_SECRET_KEY; do
				value=$(env_get "$key" || true)
				case "$value" in
					""|*change-me*|*'<'*|*'>'*) warn "FAIL: $key is missing or still a placeholder"; failures=$((failures + 1)) ;;
				esac
			done
			say "S3 storage configured; bucket access and restart persistence still require a real test"
		elif [ "$(env_get OBJSTORE || true)" = memory ]; then
			if $pilot; then warn "FAIL: pilot requires durable S3-compatible artifact storage"; failures=$((failures + 1))
			else warn "Memory artifacts disappear on API restart; this config is only for trying the app"; fi
		else warn "FAIL: OBJSTORE must be memory or s3"; failures=$((failures + 1)); fi
		case "$(env_get TUNNEL | tr -d '\r' || true)" in
			on)
				value=$(env_get TUNNEL_TOKEN | tr -d '\r' || true)
				if [ "${#value}" -lt 32 ]; then warn "FAIL: TUNNEL=on needs the tunnel's TUNNEL_TOKEN"; failures=$((failures + 1))
				else say "PASS: Cloudflare Tunnel configured; its public hostname must point at http://caddy:8081"; fi
				case "$(env_get DOMAIN | tr -d '\r' || true)" in
					""|localhost|127.0.0.1) warn "FAIL: TUNNEL=on needs DOMAIN set to the tunnel's public hostname"; failures=$((failures + 1)) ;;
				esac ;;
			""|off) ;;
			*) warn "FAIL: TUNNEL must be on or off"; failures=$((failures + 1)) ;;
		esac
		if $pilot; then
			case "$(env_get APP_ENV || true)" in
				staging|prod) ;;
				*) warn "FAIL: pilot requires APP_ENV=staging or prod"; failures=$((failures + 1)) ;;
			esac
			if [ "$(env_get COOKIE_SECURE || true)" != true ]; then warn "FAIL: pilot requires COOKIE_SECURE=true"; failures=$((failures + 1)); fi
		fi
		if $daemon; then
			# Never print compose's resolved config: it contains credentials.
			if dc config --quiet >/dev/null 2>&1; then say "PASS: Compose configuration validates"
			else warn "FAIL: Compose configuration invalid; review deploy/.env and compose.yml locally"; failures=$((failures + 1)); fi
		fi
	fi
	warn "Manual acceptance still required: trusted HTTPS/LAN, bucket access, restart persistence, off-host DB/artifact backup and restore"
	if [ "$failures" -ne 0 ]; then warn "$failures prerequisite check(s) failed"; return 1; fi
	say "prerequisites passed; this is not pilot or production acceptance"
}

cmd_seed() {
	need_env
	local org ws project email password
	read -r -p "Organization name [My Company]: " org; org="${org:-My Company}"
	read -r -p "Workspace name [Engineering]: " ws; ws="${ws:-Engineering}"
	read -r -p "First project name [web-app]: " project; project="${project:-web-app}"
	read -r -p "Your email: " email
	case "$email" in ?*@?*) ;; *) die "that is not an email address" ;; esac
	read -r -s -p "Your password (12–256 characters): " password; echo
	[ "${#password}" -ge 12 ] || die "the password needs at least 12 characters"
	[ "$(printf %s "$password" | wc -c)" -le 256 ] || die "the password can be at most 256 bytes"
	local slug; slug=$(echo "$org" | tr '[:upper:]' '[:lower:]' | sed 's/[^a-z0-9]\{1,\}/-/g; s/^-//; s/-$//')
	say "organization $org, owner $email"
	# One admin call, one transaction: if anything is refused nothing is kept,
	# so seed can be run again. The password goes on stdin (printf is a shell
	# builtin), never in an argument that ps would show.
	local out errf; errf=$(mktemp)
	if ! out=$(printf '%s\n' "$password" | dc run --rm -T admin org bootstrap -name "$org" -slug "${slug:-org}" \
		-ws "$ws" -project "$project" -email "$email" -token first-ci 2>"$errf"); then
		local why; why=$(grep '^admin:' "$errf" | tail -1)
		[ -n "$why" ] || why=$(tail -5 "$errf")
		rm -f "$errf"
		die "nothing was created: ${why:-the admin command failed} (a taken slug '$slug' or email? run seed again with other values)"
	fi
	rm -f "$errf"
	local project_id token url
	project_id=$(echo "$out" | field ProjectID)
	token=$(echo "$out" | field Plaintext)
	url=$(base_url)
	echo
	say "done"
	cat <<EOF
  Dashboard   $url   (sign in as $email)
              Organization owners must turn on two-factor authentication at first sign-in.
  Project     $project  ($project_id)
  CI token    $token
              Shown once. Put it in your CI as the secret ATP_TOKEN, with ATP_URL=$url
              More tokens: dashboard → project → CI tokens.
EOF
}

cmd_token() {
	need_env
	local project="${1:?usage: $0 token <project-id> [name]}" name="${2:-ci}"
	dc run --rm -T admin token issue -project "$project" -name "$name"
}

cmd_backup() {
	need_env
	say "backing up the database now"
	dc exec -T backup /backup/backup.sh
}

cmd_backups() {
	need_env
	dc exec -T backup ls -lh /backups
}

cmd_backup_copy() {
	need_env
	local dir="${1:?usage: $0 backup-copy <dir>}"
	mkdir -p "$dir"
	# A backup beside the database is not a backup: copy the dumps off this disk.
	dc cp backup:/backups/. "$(host_path "$dir")"
	say "dumps copied to $dir — keep them on another disk or machine"
}

cmd_ca() {
	need_env
	local out="${1:-$ROOT/server/atp-root-ca.crt}"
	dc cp caddy:/data/caddy/pki/authorities/local/root.crt "$(host_path "$out")"
	say "Caddy's root certificate: $out"
	cat <<EOF
  Install it as a trusted root on each device that opens the dashboard or runs a reporter,
  or browsers warn and CI reporters refuse the connection:
    Windows  certutil -addstore -f Root "$out"   (admin prompt)
    macOS    sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain "$out"
    Linux    sudo cp "$out" /usr/local/share/ca-certificates/atp.crt && sudo update-ca-certificates
    Node CI  NODE_EXTRA_CA_CERTS=/path/to/atp-root-ca.crt
  (A real DNS name in DOMAIN gets a public Let's Encrypt certificate instead — nothing to install.)
EOF
}

# Opens the ports Caddy publishes (HTTPS_PORT tcp + udp for HTTP/3, HTTP_PORT
# for the http→https redirect and Let's Encrypt) in whichever firewall this
# machine runs: Windows (from Git Bash or WSL, via one UAC prompt), ufw,
# firewalld, or plain iptables/nftables. Rules are idempotent, so it can run
# again. It never switches a firewall on — enabling ufw from a script can
# lock out the SSH session running it. A router, cloud security group or
# VPN in front of this machine is not reached from here.
cmd_firewall() {
	need_env
	local https http; https=$(https_port); http=$(env_get HTTP_PORT); http="${http:-80}"
	case "$https$http" in *[!0-9]*) die "HTTPS_PORT/HTTP_PORT in $ENV_FILE must be numbers" ;; esac
	case "$(uname -s)" in
	MINGW* | MSYS* | CYGWIN*) fw_windows "$https" "$http" ;;
	Linux)
		if [ -n "${WSL_DISTRO_NAME:-}" ] || grep -qi microsoft /proc/version 2>/dev/null; then
			# Other devices reach WSL only through Windows: its firewall is the one that counts.
			fw_windows "$https" "$http"
		else
			fw_linux "$https" "$http"
		fi
		;;
	Darwin)
		say "macOS filters by app, not by port: when asked, allow Docker to accept incoming connections"
		echo "    (System Settings → Network → Firewall → Options → Docker: Allow incoming connections)"
		;;
	*) die "unknown system $(uname -s) — open TCP $https, UDP $https and TCP $http in its firewall yourself" ;;
	esac
	echo "    Other devices: $(base_url)"
}

# Windows Defender Firewall, from Git Bash or WSL alike: one elevated
# PowerShell (a single UAC prompt) replaces the three "ATP …" rules. The
# script travels as -EncodedCommand (base64 UTF-16LE), so no quoting layer
# between bash, PowerShell and Start-Process can mangle it.
fw_windows() {
	local https="$1" http="$2" ps
	command -v powershell.exe >/dev/null 2>&1 || die "powershell.exe not found — open TCP $https, UDP $https and TCP $http in Windows Defender Firewall yourself"
	need iconv "part of glibc/Git for Windows"
	ps="\$ErrorActionPreference='Stop'; try {"
	local r name proto port
	for r in "ATP HTTPS TCP|TCP|$https" "ATP HTTPS UDP|UDP|$https" "ATP HTTP|TCP|$http"; do
		IFS='|' read -r name proto port <<<"$r"
		ps="$ps Remove-NetFirewallRule -DisplayName '$name' -ErrorAction SilentlyContinue;"
		ps="$ps New-NetFirewallRule -DisplayName '$name' -Direction Inbound -Action Allow -Protocol $proto -LocalPort $port -Profile Any | Out-Null;"
	done
	ps="$ps } catch { exit 1 }"
	local enc; enc=$(printf '%s' "$ps" | iconv -t UTF-16LE | base64 | tr -d '\r\n')
	say "Windows firewall: approve the administrator prompt (UAC) that opens now"
	powershell.exe -NoProfile -Command "try { \$p = Start-Process powershell -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ArgumentList '-NoProfile','-EncodedCommand','$enc'; exit \$p.ExitCode } catch { exit 2 }" ||
		die "the firewall rules were not added (prompt declined, or PowerShell refused)"
	say "Windows firewall: TCP $https, UDP $https, TCP $http allowed (rules \"ATP HTTPS TCP\", \"ATP HTTPS UDP\", \"ATP HTTP\")"
	if [ -n "${WSL_DISTRO_NAME:-}" ] && ! docker info 2>/dev/null | grep -qi "docker desktop"; then
		warn "Docker runs inside WSL, not Docker Desktop: Windows must also forward $https/$http into WSL"
		echo "    (WSL mirrored networking, or netsh interface portproxy) — the firewall alone is not enough."
	fi
}

fw_linux() {
	local https="$1" http="$2" sudo=""
	if [ "$(id -u)" != 0 ]; then need sudo "or run this as root"; sudo=sudo; fi
	if command -v ufw >/dev/null 2>&1 && $sudo ufw status 2>/dev/null | grep -q "Status: active"; then
		$sudo ufw allow "$https/tcp" >/dev/null
		$sudo ufw allow "$https/udp" >/dev/null
		$sudo ufw allow "$http/tcp" >/dev/null
		say "ufw: $https/tcp, $https/udp, $http/tcp allowed"
	elif command -v firewall-cmd >/dev/null 2>&1 && $sudo firewall-cmd --state >/dev/null 2>&1; then
		$sudo firewall-cmd --permanent --add-port="$https/tcp" --add-port="$https/udp" --add-port="$http/tcp" >/dev/null
		$sudo firewall-cmd --reload >/dev/null
		say "firewalld: $https/tcp, $https/udp, $http/tcp allowed (permanent)"
	else
		local opened=0
		fw_iptables "$sudo" "$https" "$http" && opened=1
		fw_nft "$sudo" "$https" "$http" && opened=1
		if [ "$opened" = 0 ]; then
			say "no firewall on this machine blocks $https/$http (no active ufw/firewalld, no blocking iptables/nftables input rule)"
			echo "    Still unreachable? Check the router, the cloud security group, or a VPN."
		fi
	fi
}

# iptables/ip6tables INPUT (iptables-nft included): only when it blocks
# (policy DROP, or a DROP/REJECT rule), accept rules go first. Returns 1
# when there was nothing to do.
fw_iptables() {
	local sudo="$1" https="$2" http="$3" t did=1
	for t in iptables ip6tables; do
		command -v "$t" >/dev/null 2>&1 || continue
		$sudo "$t" -S INPUT 2>/dev/null | grep -qE -- "^-P INPUT DROP|-j (DROP|REJECT)" || continue
		local rule
		for rule in "tcp $https" "udp $https" "tcp $http"; do
			set -- $rule
			$sudo "$t" -C INPUT -p "$1" --dport "$2" -j ACCEPT 2>/dev/null ||
				$sudo "$t" -I INPUT -p "$1" --dport "$2" -j ACCEPT || die "$t refused the rule for $2/$1"
		done
		say "$t: $https/tcp, $https/udp, $http/tcp accepted in INPUT"
		did=0
	done
	[ "$did" = 0 ] || return 1
	if command -v netfilter-persistent >/dev/null 2>&1; then
		$sudo netfilter-persistent save >/dev/null 2>&1 && say "saved (netfilter-persistent)"
	elif [ -x /usr/libexec/iptables/iptables.init ]; then
		$sudo /usr/libexec/iptables/iptables.init save >/dev/null 2>&1 && say "saved (iptables-services)"
	else
		warn "iptables rules last until reboot — save them with your distribution's tool (e.g. iptables-persistent)"
	fi
}

# Native nftables (e.g. /etc/nftables.conf's "table inet filter"): every
# input base chain that blocks gets the accept rules at its top. Tables
# iptables-nft owns (chains named INPUT) are left to fw_iptables.
fw_nft() {
	local sudo="$1" https="$2" http="$3" did=1 fam tbl chain
	command -v nft >/dev/null 2>&1 || return 1
	while read -r fam tbl chain; do
		local body; body=$($sudo nft list chain "$fam" "$tbl" "$chain" 2>/dev/null) || continue
		echo "$body" | grep -qE "policy drop|[[:space:]](drop|reject)([[:space:];]|$)" || continue
		local r
		for r in "tcp $https" "udp $https" "tcp $http"; do
			set -- $r
			echo "$body" | grep -qE "$1 dport $2 accept" ||
				$sudo nft insert rule "$fam" "$tbl" "$chain" "$1" dport "$2" accept || die "nft refused the rule for $2/$1"
		done
		say "nftables $fam $tbl $chain: $https/tcp, $https/udp, $http/tcp accepted"
		did=0
	done < <($sudo nft list ruleset 2>/dev/null | awk '
		$1 == "table" { fam = $2; tbl = $3 }
		$1 == "chain" { chain = $2 }
		/hook input/ && chain != "INPUT" { print fam, tbl, chain }')
	[ "$did" = 0 ] || return 1
	warn "nftables rules added at runtime — add the same accept rules to /etc/nftables.conf to keep them after reboot"
}

cmd_update() {
	need_env; need git "https://git-scm.com"
	say "pulling the latest code"
	git -C "$ROOT" pull --ff-only
	cmd_backup || warn "backup before update failed — continuing"
	cmd_up
}

# ---- self-hosted AI (QĐ-20, docs/adr-002-ai-engine.md) -------------------
# The model answering investigations by default: small enough to sit whole
# in a 4 GB laptop GPU with an 8k context (ADR-002 §2.1b). Week 10 compares
# others; any Ollama tag works: ./server/atp.sh ai setup <tag>.
AI_DEFAULT_MODEL=llama3.2:3b
# The embedding model for "similar failures by meaning" (EMBED, QĐ-20 week 4):
# multilingual, ~1.2 GB, no query/document prefixes to get wrong.
AI_EMBED_MODEL=bge-m3
# The cross-encoder for reranking (week 7): multilingual, ~2.2 GB on disk.
AI_RERANK_MODEL=BAAI/bge-reranker-v2-m3

# env_set KEY VALUE: replace the key's line in the config, or append it.
env_set() {
	local tmp; tmp=$(mktemp)
	{ grep -vE "^$1=" "$ENV_FILE" || true; } >"$tmp"
	printf '%s=%s
' "$1" "$2" >>"$tmp"
	cat "$tmp" >"$ENV_FILE"; rm -f "$tmp"
}

ai_model() { local m; m=$(env_get LLM_MODEL | tr -d '\r'); echo "${1:-${m:-$AI_DEFAULT_MODEL}}"; }

cmd_ai() {
	need_env; need docker "https://docs.docker.com/get-docker/"
	local sub="${1:-status}"; shift || true
	case "$sub" in
		setup)
			local model; model=$(ai_model "${1:-}")
			local current; current=$(env_get LLM_PROVIDER | tr -d '\r')
			if [ -n "$current" ] && [ "$current" != openai-compatible ] && [ -n "$(env_get LLM_API_KEY | tr -d '\r')" ]; then
				warn "this replaces the server's AI key for $current with the local model (organizations' own keys stay)"
			fi
			env_set AI on
			env_set LLM_PROVIDER openai-compatible
			env_set LLM_BASE_URL http://ollama:11434/v1
			env_set LLM_MODEL "$model"
			# Ollama ignores the key, but the server key is what makes "use the
			# server's AI" available to organizations (QĐ-18).
			env_set LLM_API_KEY local-ollama
			env_set EMBED on
			env_set EMBED_BASE_URL http://ollama:11434/v1
			env_set EMBED_MODEL "$(env_get EMBED_MODEL | tr -d '\r' | grep . || echo "$AI_EMBED_MODEL")"
			if command -v nvidia-smi >/dev/null 2>&1 && nvidia-smi -L >/dev/null 2>&1; then
				env_set AI_GPU nvidia
				say "NVIDIA GPU found: $(nvidia-smi --query-gpu=name,memory.total --format=csv,noheader | head -1)"
			else
				env_set AI_GPU none
				warn "no NVIDIA GPU answered nvidia-smi — the model runs on the CPU (slow)"
			fi
			say "AI=on, model $model, embeddings $(env_get EMBED_MODEL) in $ENV_FILE — next: $0 ai pull, then $0 up"
			;;
		pull)
			local model; model=$(ai_model "${1:-}")
			say "downloading $model into the ollama volume (the only step that uses the internet)"
			dc run --rm ollama-pull "$model"
			# Without an explicit model, the embedding model comes too.
			local emb; emb=$(env_get EMBED_MODEL | tr -d '\r')
			if [ -z "${1:-}" ] && [ "$(env_get EMBED | tr -d '\r')" = on ] && [ -n "$emb" ] && [ "$emb" != "$model" ]; then
				say "downloading the embedding model $emb"
				dc run --rm ollama-pull "$emb"
			fi
			;;
		status)
			[ "$(env_get AI | tr -d '\r')" = on ] || { warn "AI is off — run: $0 ai setup"; return 1; }
			say "models on this server:"; dc exec -T ollama ollama list
			say "loaded now (PROCESSOR shows GPU or CPU):"; dc exec -T ollama ollama ps
			if [ "$(env_get AI_GPU | tr -d '\r')" = nvidia ]; then
				dc exec -T ollama nvidia-smi --query-gpu=name,memory.used,memory.total --format=csv 					|| warn "the GPU is not visible inside the container — see server/README.md, Self-hosted AI"
			fi
			;;
		try)
			local model; model=$(ai_model "${1:-}")
			say "one answer from $model with timings (eval rate = tokens/s)"
			dc exec -T ollama ollama run --verbose "$model" 				'In one sentence: why would a Playwright locator.click time out after 30000ms?'
			;;
		bench)
			local model; model=$(ai_model "${1:-}"); shift || true
			say "replaying the investigation agent with $model (ai-engine/, report in ai-engine/results/)"
			# A throwaway Python container on ainet: it reaches ollama and nothing
			# else; the harness is stdlib only, so nothing is installed.
			docker run --rm --network atp_ainet -v "$(host_path "$ROOT/ai-engine"):/w" -w /w 				"${AI_BENCH_IMAGE:-python:3.12.10-slim}" python -m atp_ai.bench 				--base-url http://ollama:11434/v1 --model "$model" --out results "$@"
			;;
		rerank)
			case "${1:-}" in
				on)
					[ "$(env_get EMBED | tr -d '\r')" = on ] || die "reranking needs embeddings: run $0 ai setup first"
					local dir; dir="${AI_RERANK_MODEL##*/}"
					say "downloading $AI_RERANK_MODEL into the tei volume (the only step that uses the internet)"
					dc run --rm tei-pull "$AI_RERANK_MODEL" "$dir"
					env_set RERANK on
					env_set RERANK_URL http://tei:80
					env_set RERANK_MODEL_DIR "$dir"
					say "RERANK=on — next: $0 up"
					;;
				off)
					env_set RERANK off
					env_set RERANK_URL ""
					say "RERANK=off — next: $0 up (tei stops, investigations use cosine thresholds)"
					;;
				*) die "usage: $0 ai rerank on|off" ;;
			esac
			;;
		up)
			[ "$(env_get AI | tr -d '\r')" = on ] || die "AI is off — run: $0 ai setup"
			local svc=(ollama)
			[ "$(env_get RERANK | tr -d '\r')" = on ] && svc+=(tei)
			say "starting ${svc[*]} (the rest of ATP is not needed to measure)"
			dc up -d "${svc[@]}"
			;;
		measure)
			local model; model=$(ai_model "${1:-}")
			local res="$ROOT/ai-engine/results" stamp; stamp=$(date -u +%Y%m%dT%H%M%SZ)
			mkdir -p "$res"
			say "1/4 machine and models"
			{ dc exec -T ollama ollama list; dc exec -T ollama ollama ps
			  if [ "$(env_get AI_GPU | tr -d '\r')" = nvidia ]; then dc exec -T ollama nvidia-smi --query-gpu=name,memory.used,memory.total --format=csv; fi
			} 2>&1 | tee "$res/status-$stamp.txt" || true
			say "2/4 generation speed with $model"
			dc exec -T ollama ollama run --verbose "$model" 'In one sentence: why would a Playwright locator.click time out after 30000ms?' 2>&1 \
				| tee "$res/try-$stamp.txt" || true
			say "3/4 investigation agent on 32 synthetic cases (several minutes)"
			"$0" ai bench "$model" --experiment E03 --cases datasets/synthetic-v0/failures.jsonl || warn "bench failed — the summary says so"
			if [ "$(env_get EMBED | tr -d '\r')" = on ]; then
				say "4/4 retrieval: text vs vector vs hybrid"
				"$0" ai retrieval || warn "retrieval failed — the summary says so"
			else
				warn "4/4 skipped: EMBED is off (ai setup turns it on)"
			fi
			docker run --rm -v "$(host_path "$ROOT/ai-engine"):/w" -w /w "${AI_BENCH_IMAGE:-python:3.12.10-slim}" \
				python -m atp_ai.summary --results results --status "results/status-$stamp.txt" --try "results/try-$stamp.txt" \
				--out "results/measure-$stamp.md" >/dev/null
			say "send this file back: ai-engine/results/measure-$stamp.md"
			;;
		retrieval)
			local emb; emb="${1:-$(env_get EMBED_MODEL | tr -d '\r')}"
			[ -n "$emb" ] || die "no embedding model: run $0 ai setup, or name one"
			say "retrieval with $emb (ai-engine/datasets/retrieval-v0, report in ai-engine/results/)"
			docker run --rm --network atp_ainet -v "$(host_path "$ROOT/ai-engine"):/w" -w /w \
				"${AI_BENCH_IMAGE:-python:3.12.10-slim}" python -m atp_ai.retrieval \
				--docs datasets/retrieval-v0/docs.jsonl --base-url http://ollama:11434/v1 --model "$emb" --out results \
				$([ "$(env_get RERANK | tr -d '\r')" = on ] && echo "--rerank-url http://tei:80")
			;;
		*) die "usage: $0 ai setup [model] | pull [model] | status | try [model] | bench [model] | retrieval [model] | rerank on|off | measure [model] | up" ;;
	esac
}

cmd_reset() {
	need_env
	warn "This stops ATP and DELETES every run, result, account and backup volume on this machine."
	read -r -p "Type DELETE to continue: " ok
	[ "$ok" = "DELETE" ] || die "nothing deleted"
	dc down -v
	say "stopped and wiped; $ENV_FILE is kept (delete it too to change the secrets)"
}

case "${1:-help}" in
	init) shift; cmd_init "$@" ;;
	up | start) cmd_up ;;
	down | stop) need_env; dc down ;;
	restart) need_env; dc up -d; wait_healthy ;;
	status | ps) cmd_status ;;
	doctor) shift; cmd_doctor "$@" ;;
	logs) need_env; shift; dc logs -f --tail=200 "$@" ;;
	seed) cmd_seed ;;
	token) shift; cmd_token "$@" ;;
	admin) need_env; shift; dc run --rm -T admin "$@" ;;
	backup) cmd_backup ;;
	backups) cmd_backups ;;
	backup-copy) shift; cmd_backup_copy "$@" ;;
	ca) shift; cmd_ca "$@" ;;
	firewall) cmd_firewall ;;
	update) cmd_update ;;
	ai) shift; cmd_ai "$@" ;;
	reporter) need docker "https://docs.docker.com/get-docker/"; build_reporter ;;
	reset) cmd_reset ;;
	help | -h | --help) sed -n '2,34p' "$0" | sed 's/^# \{0,1\}//' ;;
	*) die "unknown command '$1' — see: $0 help" ;;
esac
