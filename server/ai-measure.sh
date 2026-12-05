#!/usr/bin/env bash
# One file to run on the AI server (the Vivobook): fetches the code, sets up
# self-hosted AI (QĐ-20), downloads the models, starts the model server and
# runs every measurement. At the end it prints one Markdown file to send back.
#
#   bash ai-measure.sh
#
# Works from Git Bash on Windows (Docker Desktop, WSL 2 backend), Linux or
# macOS. Needs git and Docker; an NVIDIA GPU is used when nvidia-smi sees it.
# Knobs (environment variables, all optional):
#   DIR=~/test-system       where the repository is (cloned there if missing);
#                           ignored when the script runs inside a checkout
#   BRANCH=claude/qd20-measure  branch to measure (main when it no longer exists)
#   MODEL=llama3.2:3b       answering model (an Ollama tag)
#   RERANK=1                also download and measure the cross-encoder (~2.2 GB, CPU)
#   FULL=1                  start the whole ATP stack, not only the model server
#   HTTPS_PORT=8443 HTTP_PORT=8080  ports written by a first-time init
set -euo pipefail

REPO_URL="${REPO_URL:-https://github.com/tvinhthanh/test-system.git}"
BRANCH="${BRANCH:-claude/qd20-measure}"
DIR="${DIR:-$HOME/test-system}"
MODEL="${MODEL:-}"

say() { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31mxx\033[0m %s\n' "$*" >&2; exit 1; }

# ---- 0. what this machine has
command -v git >/dev/null 2>&1 || die "git is not installed (https://git-scm.com)"
command -v docker >/dev/null 2>&1 || die "Docker is not installed (https://docs.docker.com/get-docker/)"
docker compose version >/dev/null 2>&1 || die "Docker Compose v2 is missing (update Docker Desktop)"
os=$(docker info --format '{{.OSType}}' 2>/dev/null | tr -d '\r') || die "Docker is not running: start Docker Desktop and run this again"
[ "$os" = linux ] || die "Docker Desktop is in Windows-container mode: switch to Linux containers"
if command -v nvidia-smi >/dev/null 2>&1 && nvidia-smi -L >/dev/null 2>&1; then
	say "GPU: $(nvidia-smi --query-gpu=name,memory.total --format=csv,noheader | head -1)"
else
	say "no NVIDIA GPU answered nvidia-smi: the model will run on the CPU (slow, still measurable)"
fi

# ---- 1. the code
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [ -f "$here/atp.sh" ] && [ -d "$here/../.git" ]; then
	DIR="$(cd "$here/.." && pwd)"
elif [ ! -d "$DIR/.git" ]; then
	say "cloning $REPO_URL into $DIR"
	git clone "$REPO_URL" "$DIR"
fi
cd "$DIR"
say "repository: $DIR"
git fetch -q origin
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
	die "uncommitted changes in $DIR — commit or stash them, or use another DIR"
fi
if git rev-parse -q --verify "refs/remotes/origin/$BRANCH" >/dev/null; then
	git checkout -q -B "$BRANCH" "origin/$BRANCH"
else
	say "$BRANCH is not on GitHub any more (merged?): measuring main"
	git checkout -q -B main origin/main
fi
say "code: $(git log --oneline -1)"
grep -q 'ai measure' server/atp.sh || die "this branch has no 'ai measure' — set BRANCH to one that does"

atp() { bash server/atp.sh "$@"; }

# ---- 2. configuration (first time only; an existing one is kept)
if [ ! -f backend/deploy/.env ]; then
	say "first-time config for localhost (ports ${HTTPS_PORT:-8443}/${HTTP_PORT:-8080}, no bucket)"
	printf '1\n' | HTTPS_PORT="${HTTPS_PORT:-8443}" HTTP_PORT="${HTTP_PORT:-8080}" atp init localhost
fi

# ---- 3. AI on, models down, model server up
atp ai setup ${MODEL:+"$MODEL"}
atp ai pull
if [ "${RERANK:-0}" = 1 ]; then
	atp ai rerank on
fi
if [ "${FULL:-0}" = 1 ]; then
	atp up
else
	atp ai up
fi
say "waiting for the model server"
for i in $(seq 1 60); do
	if atp ai status >/dev/null 2>&1; then break; fi
	[ "$i" = 60 ] && die "the model server did not come up: bash server/atp.sh logs ollama"
	sleep 2
done

# ---- 4. measure
log="ai-engine/results/ai-measure-run-$(date -u +%Y%m%dT%H%M%SZ).log"
mkdir -p ai-engine/results
atp ai measure ${MODEL:+"$MODEL"} 2>&1 | tee "$log"
report=$(ls -t ai-engine/results/measure-*.md 2>/dev/null | head -1 || true)
[ -n "$report" ] || die "no summary was written — send back $DIR/$log"
cp "$report" "$HOME/atp-measure-latest.md"
say "done. Send back this file: $HOME/atp-measure-latest.md"
say "(the same as $DIR/$report; full log: $DIR/$log)"
