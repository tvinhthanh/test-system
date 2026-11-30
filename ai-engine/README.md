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
| `contracts/investigation-v1.json` | Hợp đồng của investigation agent: system prompt, instruction, JSON schema, trần lượt/tool/token, bảng tool. **Bản sao** của `backend/internal/triage`; `TestInvestigationContract` ở Go đỏ khi hai bên lệch (`UPDATE_CONTRACT=1` ghi lại) |
| `atp_ai/replay.py` | Chạy lại vòng lặp của `runInvestigation` trên một case, với endpoint OpenAI-compatible bất kỳ; tool được trả lời từ evidence lưu trong case thay vì DB |
| `atp_ai/contract.py` | Kiểm câu trả lời như server: hình dạng (như `llm.Validate`) và ý nghĩa (category hợp lệ, evidence chỉ trích nguồn đã quan sát) |
| `atp_ai/metrics.py` | accuracy, macro-F1, percentile, khoảng tin cậy bootstrap 95 % |
| `atp_ai/bench.py` | CLI: chạy mọi case, in từng dòng, ghi báo cáo JSON vào `results/` |
| `datasets/smoke/` | 8 failure **tổng hợp** viết tay (`build.py` sinh `failures.jsonl`). Chỉ để biết model chạy được agent hay không — **không phải golden set**, điểm trên nó không bao giờ được báo là chất lượng |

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

## Đọc báo cáo

`summary` trong `results/bench-<model>-<thời điểm>.json`:

| Trường | Nghĩa |
|---|---|
| `doneRate` | Tỉ lệ case model ra được hypothesis mà server chấp nhận |
| `errors` | Đếm theo lý do: `not_json`, `schema`, `contract`, `invented_source` (trích nguồn chưa quan sát), `unknown_tool`, `turn_limit`, `http` (gồm timeout) |
| `accuracy`, `macroF1`, `macroF1CI95` | So với `expected` của case; case lỗi tính là sai. Với 8 case tổng hợp, khoảng tin cậy rất rộng — đó là ý của nó |
| `secondsP50`, `secondsP95` | Thời gian một investigation (mọi lượt). Trần của server: 3 phút |
| `completionTokensPerSecond` | Token sinh ra / thời gian gọi, **gồm** cả xử lý prompt — thấp hơn "eval rate" của `ai try` |
| `promptTokensMax` | Prompt lớn nhất đã gửi; so với `OLLAMA_CONTEXT_LENGTH` (8192) — vượt thì Ollama cắt bớt prompt và model thấy thiếu evidence |

`results/` không vào git. Kết quả đáng giữ được chép tay vào `backend/GATES.md`.
