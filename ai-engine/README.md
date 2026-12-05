# ai-engine — đánh giá AI offline (QĐ-20)

Không phải service. Không deploy, không nằm trong compose, không bao giờ ở trên
đường request của người dùng. Đây là chỗ đo xem AI của ATP có đáng tin không:
harness, tập dữ liệu, thí nghiệm E01–E05, sau này là fine-tune.
Thiết kế: [`docs/adr-002-ai-engine.md`](../docs/adr-002-ai-engine.md).

Đường chạy thật là Go → Ollama trên máy chủ (`./server/atp.sh ai …`). Thư mục
này chỉ **gọi** Ollama hoặc api như một khách.

## Có gì

| Đường dẫn | Là gì |
|---|---|
| `contracts/investigation-v2.json` | Hợp đồng của investigation agent: system prompt, instruction, JSON schema, trần lượt/tool/token, bảng tool. **Bản sao** của `backend/internal/triage`; `TestInvestigationContract` ở Go đỏ khi hai bên lệch (`UPDATE_CONTRACT=1` ghi lại) |
| `atp_ai/replay.py` | Chạy lại vòng lặp của `runInvestigation` trên một case, với endpoint OpenAI-compatible bất kỳ; tool được trả lời từ evidence lưu trong case thay vì DB |
| `atp_ai/contract.py` | Kiểm câu trả lời như server: hình dạng (như `llm.Validate`) và ý nghĩa (category hợp lệ, evidence chỉ trích nguồn đã quan sát) |
| `atp_ai/metrics.py` | accuracy, macro-F1, percentile, khoảng tin cậy bootstrap 95 % |
| `atp_ai/bench.py` | CLI: chạy mọi case, in từng dòng, ghi báo cáo JSON vào `results/` |
| `atp_ai/score.py` | Chấm một file dự đoán làm ở nơi khác — E01: luật, do `backend/cmd/evalrules` chạy trên cùng case |
| `atp_ai/compare.py` | Bảng Markdown đặt các báo cáo cạnh nhau (dán vào `backend/GATES.md`) |
| `atp_ai/summary.py` | Một trang Markdown từ lần đo trên máy chủ (`./server/atp.sh ai measure`): máy, tốc độ, E03, truy xuất |
| `atp_ai/casegen.py` | Hàm viết case đúng hình evidence của server |
| `datasets/smoke/` | 8 failure **tổng hợp** viết tay. Chỉ để biết model chạy được agent hay không |
| `atp_ai/retrieval.py` | Đo truy xuất: exact (như production), text (BM25), vector, hybrid (RRF), hybrid+rerank (TEI) — Recall@5, MRR, P@1 |
| `datasets/retrieval-v0/` | 34 failure **tổng hợp** chia theo 12 nguyên nhân (`cause`); `docs.jsonl` là document worker sẽ embed, sinh bằng `go run ./cmd/evalrules -docs` và được test Go giữ khớp |
| `datasets/synthetic-v0/` | 32 failure **tổng hợp** (8 smoke + 24), 3–5 mỗi category, mỗi case có `note` giải thích nhãn. Nhiều case cố ý không lộ category qua câu lỗi. Dùng để so E01–E05 trên cùng đầu vào; **không phải golden set**, điểm trên nó không bao giờ được báo là chất lượng |

Chỉ dùng thư viện chuẩn của Python ≥ 3.11: harness chạy trong container
`python:3.12-slim` tạm trên mạng `ainet` của máy chủ, mạng đó không có internet
để cài gì. Thêm thư viện thì ghi lý do ở đây và kèm lockfile.

## Chạy

Trên máy chủ, sau `./server/atp.sh ai setup`, `ai pull`, `up`:

```bash
./server/atp.sh ai bench                    # model đang cấu hình (LLM_MODEL)
./server/atp.sh ai bench qwen2.5:3b         # model khác (phải pull trước)
./server/atp.sh ai bench llama3.2:3b --repeat 3
```

Trên máy dev có Ollama của riêng mình:

```bash
cd ai-engine
python -m atp_ai.bench --base-url http://localhost:11434/v1 --model llama3.2:3b
python -m unittest -v                      # test harness, không cần model
python datasets/smoke/build.py             # sinh lại failures.jsonl sau khi sửa build.py
```

## Thí nghiệm (ADR-002 §3.2)

Cùng một file case cho mọi thí nghiệm; báo cáo ghi `experiment`, `model`, `datasetLabels`.

```bash
# E01 — luật hiện tại (cần Go; không cần model)
cd backend && go run ./cmd/evalrules ../ai-engine/datasets/synthetic-v0/failures.jsonl > ../ai-engine/results/rules.jsonl
cd ../ai-engine && python -m atp_ai.score --experiment E01     --cases datasets/synthetic-v0/failures.jsonl --predictions results/rules.jsonl

# E02 — agent + model cloud (key trong biến môi trường, không trên dòng lệnh)
#   PowerShell: $env:ATP_AI_API_KEY = "sk-..."     cmd: set ATP_AI_API_KEY=sk-...
python -m atp_ai.bench --experiment E02 --base-url https://api.openai.com/v1 --model <model>     --cases datasets/synthetic-v0/failures.jsonl

# E03 — agent + model local, trên máy chủ
./server/atp.sh ai bench llama3.2:3b --experiment E03 --cases datasets/synthetic-v0/failures.jsonl

# Bảng so sánh
python -m atp_ai.compare results/E01-*.json results/E02-*.json results/E03-*.json

# Truy xuất: text chạy được ở mọi nơi; vector + hybrid cần endpoint embedding
python -m atp_ai.retrieval --docs datasets/retrieval-v0/docs.jsonl
./server/atp.sh ai retrieval            # trên máy chủ, model EMBED_MODEL
```

E02 gửi nội dung 32 case **tổng hợp** tới nhà cung cấp — không có dữ liệu thật nào trong đó.

## Đọc báo cáo

`summary` trong `results/bench-<model>-<thời điểm>.json`:

| Trường | Nghĩa |
|---|---|
| `doneRate` | Tỉ lệ case model ra được hypothesis mà server chấp nhận |
| `errors` | Đếm theo lý do: `not_json`, `schema`, `contract`, `invented_source` (trích nguồn chưa quan sát), `unknown_tool`, `turn_limit`, `http` (gồm timeout) |
| `accuracy`, `macroF1`, `macroF1CI95` | So với `expected` của case; case lỗi tính là sai. Với 8 case tổng hợp, khoảng tin cậy rất rộng — đó là ý của nó |
| `secondsP50`, `secondsP95` | Thời gian một investigation (mọi lượt). Trần của server: 3 phút |
| `completionTokensPerSecond` | Token sinh ra / thời gian gọi, **gồm** cả xử lý prompt — thấp hơn "eval rate" của `ai try` |
| `confusion` | nhãn đúng → nhãn dự đoán → số case (`error` khi không ra kết luận) |
| `calibration` | confidence có khớp tỉ lệ đúng không: `ece` (0 là khớp hoàn hảo), `brier` (thấp là tốt; luôn nói 0,5 được 0,25), `bins` cho biểu đồ reliability |
| `promptTokensMax` | Prompt lớn nhất đã gửi; so với `OLLAMA_CONTEXT_LENGTH` (8192) — vượt thì Ollama cắt bớt prompt và model thấy thiếu evidence |

`results/` không vào git. Kết quả đáng giữ được chép tay vào `backend/GATES.md`.
