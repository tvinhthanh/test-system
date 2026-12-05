#!/usr/bin/env bash
# atp.sh ai (QĐ-20): setup writes the self-hosted model config without
# touching other keys or duplicating its own; pull and the stack commands
# hand docker compose the ai profile and, with a GPU, compose.gpu.yml.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
temp_root="$(cd "${TMPDIR:-/tmp}" && pwd -P)"
sandbox=$(mktemp -d "$temp_root/atp-ai.XXXXXXXX")
sandbox=$(cd "$sandbox" && pwd -P)
case "$sandbox" in "$temp_root"/atp-ai.*) ;; *) exit 1 ;; esac
trap 'rm -rf -- "$sandbox"' EXIT
mkdir -p "$sandbox/repo/server" "$sandbox/repo/backend/deploy" "$sandbox/bin" "$sandbox/gpu"
cp "$ROOT/server/atp.sh" "$sandbox/repo/server/atp.sh"
script="$sandbox/repo/server/atp.sh"
env="$sandbox/repo/backend/deploy/.env"
log="$sandbox/docker.log"
cat >"$sandbox/bin/docker" <<EOF
#!/usr/bin/env bash
printf '%s\n' "\$*" >>"$log"
EOF
cat >"$sandbox/gpu/nvidia-smi" <<'EOF'
#!/usr/bin/env bash
case "$*" in
  -L) echo 'GPU 0: NVIDIA GeForce RTX 3050 Laptop GPU' ;;
  *) echo 'NVIDIA GeForce RTX 3050 Laptop GPU, 4096 MiB' ;;
esac
EOF
chmod +x "$sandbox/bin/docker" "$sandbox/gpu/nvidia-smi"
# A PATH with docker but without any nvidia-smi the host may have.
nogpu="$sandbox/bin:/usr/bin:/bin"

pass() { printf 'PASS: %s\n' "$1"; }
fail() { printf 'FAIL: %s\n' "$1"; exit 1; }
value() { grep -E "^$1=" "$env" | tail -1 | cut -d= -f2-; }
count() { grep -cE "^$1=" "$env" || true; }

printf 'DOMAIN=atp.test\nLLM_PROVIDER=openai\nLLM_API_KEY=sk-test-only\nURLCHECK=on\n' >"$env"
PATH="$nogpu" bash "$script" ai setup >"$sandbox/out" 2>&1 || fail "setup without a GPU"
[ "$(value AI)" = on ] && [ "$(value AI_GPU)" = none ] || fail "setup without a GPU: AI/AI_GPU"
[ "$(value LLM_PROVIDER)" = openai-compatible ] && [ "$(value LLM_BASE_URL)" = http://ollama:11434/v1 ] || fail "setup: provider"
[ "$(value LLM_MODEL)" = llama3.2:3b ] && [ "$(value LLM_API_KEY)" = local-ollama ] || fail "setup: model and key"
[ "$(value DOMAIN)" = atp.test ] && [ "$(value URLCHECK)" = on ] || fail "setup: other keys kept"
grep -q "replaces the server's AI key for openai" "$sandbox/out" || fail "setup: warns about the replaced key"
grep -q 'CPU' "$sandbox/out" || fail "setup: says the model runs on the CPU"
pass "setup without a GPU"

PATH="$sandbox/gpu:$nogpu" bash "$script" ai setup phi4-mini >"$sandbox/out" 2>&1 || fail "setup with a GPU"
[ "$(value AI_GPU)" = nvidia ] && [ "$(value LLM_MODEL)" = phi4-mini ] || fail "setup with a GPU: values"
[ "$(value EMBED)" = on ] && [ "$(value EMBED_MODEL)" = bge-m3 ] && [ "$(value EMBED_BASE_URL)" = http://ollama:11434/v1 ] || fail "setup: embeddings"
for k in AI AI_GPU LLM_PROVIDER LLM_BASE_URL LLM_MODEL LLM_API_KEY EMBED EMBED_BASE_URL EMBED_MODEL DOMAIN; do
	[ "$(count "$k")" = 1 ] || fail "setup twice: $k appears $(count "$k") times"
done
grep -q 'RTX 3050' "$sandbox/out" || fail "setup: names the GPU"
pass "setup with a GPU, run twice"

: >"$log"
PATH="$nogpu" bash "$script" ai pull >/dev/null 2>&1 || fail "pull"
grep -q 'compose.yml -f .*compose.gpu.yml .*--profile ai run --rm ollama-pull phi4-mini' "$log" || fail "pull: $(cat "$log")"
grep -q 'run --rm ollama-pull bge-m3' "$log" || fail "pull: no embedding model: $(cat "$log")"
: >"$log"
PATH="$nogpu" bash "$script" ai pull qwen2.5:3b >/dev/null 2>&1 || fail "pull one"
[ "$(grep -c 'ollama-pull' "$log")" = 1 ] || fail "pull <model> must pull only that model: $(cat "$log")"
pass "pull uses the configured models, the ai profile and the GPU file"

: >"$log"
sed -i 's/^AI_GPU=.*/AI_GPU=none/' "$env"
PATH="$nogpu" bash "$script" down >/dev/null 2>&1 || fail "down"
grep -q -- '--profile ai' "$log" && ! grep -q 'compose.gpu.yml' "$log" || fail "no GPU: $(cat "$log")"
pass "AI_GPU=none leaves compose.gpu.yml out"

: >"$log"
sed -i 's/^AI=.*/AI=off/' "$env"
PATH="$nogpu" bash "$script" down >/dev/null 2>&1 || fail "down with AI off"
! grep -q -- '--profile ai' "$log" || fail "AI=off: $(cat "$log")"
PATH="$nogpu" bash "$script" ai status >/dev/null 2>&1 && fail "status with AI off must fail"
pass "AI=off: no ai profile, status says so"

: >"$log"
PATH="$nogpu" bash "$script" ai bench qwen2.5:3b --repeat 3 >/dev/null 2>&1 || fail "bench"
grep -q 'run --rm --network atp_ainet .*python -m atp_ai.bench --base-url http://ollama:11434/v1 --model qwen2.5:3b --out results --repeat 3' "$log" || fail "bench: $(cat "$log")"
pass "bench runs the harness on ainet with the model and extra args"

: >"$log"
PATH="$nogpu" bash "$script" ai retrieval >/dev/null 2>&1 || fail "retrieval"
grep -q 'run --rm --network atp_ainet .*python -m atp_ai.retrieval --docs datasets/retrieval-v0/docs.jsonl --base-url http://ollama:11434/v1 --model bge-m3' "$log" || fail "retrieval: $(cat "$log")"
pass "retrieval uses the configured embedding model on ainet"

# A .env saved with Windows line endings (CRLF): every value ends in \r,
# which the script must strip before comparing (a week 1 regression).
: >"$log"
printf 'DOMAIN=atp.test\r\nAI=on\r\nAI_GPU=nvidia\r\nLLM_MODEL=llama3.2:3b\r\nEMBED=on\r\nEMBED_MODEL=bge-m3\r\n' >"$env"
PATH="$nogpu" bash "$script" down >/dev/null 2>&1
grep -q -- '--profile ai' "$log" && grep -q 'compose.gpu.yml' "$log" || fail "CRLF .env: AI/AI_GPU not read: $(cat "$log")"
: >"$log"
PATH="$nogpu" bash "$script" ai pull >/dev/null 2>&1 || fail "CRLF pull"
grep -q 'ollama-pull llama3.2:3b$' "$log" && grep -q 'ollama-pull bge-m3$' "$log" || fail "CRLF .env: models carry a CR: $(cat -A "$log")"
pass "a CRLF .env is read like an LF one"

: >"$log"
sed -i 's/^AI=.*/AI=on/' "$env"
PATH="$nogpu" bash "$script" ai rerank on >/dev/null 2>&1 || fail "rerank on"
grep -q 'run --rm tei-pull BAAI/bge-reranker-v2-m3 bge-reranker-v2-m3' "$log" || fail "rerank pull: $(cat "$log")"
[ "$(value RERANK)" = on ] && [ "$(value RERANK_URL)" = http://tei:80 ] || fail "rerank on: config"
: >"$log"
PATH="$nogpu" bash "$script" down >/dev/null 2>&1
grep -q -- '--profile rerank' "$log" || fail "RERANK=on: no rerank profile: $(cat "$log")"
PATH="$nogpu" bash "$script" ai rerank off >/dev/null 2>&1 || fail "rerank off"
[ "$(value RERANK)" = off ] && [ -z "$(value RERANK_URL)" ] || fail "rerank off: config"
: >"$log"
PATH="$nogpu" bash "$script" down >/dev/null 2>&1
! grep -q -- '--profile rerank' "$log" || fail "RERANK=off still adds the profile"
pass "rerank on/off downloads the model, sets RERANK_URL and the profile"

: >"$log"
printf 'DOMAIN=atp.test\nAI=on\nAI_GPU=none\nLLM_MODEL=llama3.2:3b\nEMBED=on\nEMBED_MODEL=bge-m3\n' >"$env"
PATH="$nogpu" bash "$script" ai measure >/dev/null 2>&1 || fail "measure"
for want in 'exec -T ollama ollama list' 'ollama run --verbose llama3.2:3b' 'python -m atp_ai.bench --base-url http://ollama:11434/v1 --model llama3.2:3b --out results --experiment E03 --cases datasets/synthetic-v0/failures.jsonl' 'python -m atp_ai.retrieval' 'python -m atp_ai.summary --results results'; do
	grep -q -- "$want" "$log" || fail "measure: missing $want: $(cat "$log")"
done
pass "measure runs status, try, bench E03, retrieval and the summary"

: >"$log"
PATH="$nogpu" bash "$script" ai up >/dev/null 2>&1 || fail "ai up"
grep -q -- '--profile ai .*up -d ollama$' "$log" || fail "ai up: $(cat "$log")"
printf 'RERANK=on\n' >>"$env"
: >"$log"
PATH="$nogpu" bash "$script" ai up >/dev/null 2>&1 || fail "ai up with rerank"
grep -q -- 'up -d ollama tei$' "$log" || fail "ai up with rerank: $(cat "$log")"
pass "ai up starts only the model server (and tei with RERANK=on)"
