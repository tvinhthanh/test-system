# ADR-002: AI Engine — tìm failure tương tự theo nghĩa, RAG cho investigation, đo được trước khi tin

**Status:** Hướng đi **Accepted** (chủ dự án 30-11-2026: phát triển tiếp repo này, 3 tháng 12-2026 → 02-2027 dồn vào AI); sửa cùng ngày: model **tự host trên máy chủ** (Ollama trong compose), Python chỉ chạy offline. Thiết kế dưới đây **Proposed** — từng lát chuyển sang "đã build" ở SPEC §0.5 khi có bằng chứng trong `backend/GATES.md`.
**Date:** 2026-11-30
**Deciders:** Chủ dự án (tvinhthanh)
**Tương ứng SPEC:** QĐ-20 (§1.18c). Mở rộng QĐ-4 (§1.4, §1.4.1), giữ nguyên QĐ-15 điều kiện 1–5 và QĐ-18.

## 1. Context

### 1.1 Đã có gì (kiểm bằng code ngày 30-11, không phải README)

| Có rồi | Ở đâu | Giới hạn hôm nay |
|---|---|---|
| Investigation agent có trần (4 lượt model, 6 tool, 3 phút) | `internal/triage/investigation.go`, migration 0051/0052, PR #21/#24 | Tool chỉ đọc: `failure_context`, `stable_history`, `compare_last_pass`, `triage_history`. `text_artifact` của thiết kế chưa build |
| Investigation **không cần key AI** — luật cố định ra cùng dạng hypothesis | `internal/triage/rules.go` (`RulesModel`) | Confidence hiệu chỉnh theo tỉ lệ người accept từng category (≤ 0,85 trước khi có track record, ≤ 0,95 sau) |
| `similar_failures` — "lỗi này team đã giải thích rồi" | `query.similarFailures` | **Chỉ khớp chính xác** error message đã chuẩn hóa (`errorKey`). `TimeoutError ... 30000ms` và `TimeoutError ... 15000ms` trên locator khác là hai lỗi khác nhau |
| 8 nhà cung cấp LLM + endpoint `openai-compatible` (Ollama, vLLM, LiteLLM) | `platform/llm`, QĐ-18 | Chưa ai chạy thử investigation với model local; schema JSON nghiêm có thể làm model nhỏ fail |
| Phản hồi người | `triage_events`: `HYPOTHESIS_ACCEPTED/REJECTED`, `MARKED_FLAKY`, `MARKED_KNOWN_ISSUE`, `RESOLVED` | Chưa có tập dữ liệu nào rút ra từ đó để đo |
| AI soạn case, AI sửa bước mất phần tử | QĐ-15, QĐ-16 | Nằm ngoài ADR này — "AI test generation" và "self-healing" trong các đề xuất bên ngoài đã có bản đầu |

### 1.2 Vấn đề

1. **Tìm lại failure cũ quá cứng.** Hai lỗi cùng nguyên nhân nhưng khác timeout, khác selector, khác số dòng stack sẽ không gặp nhau. Đây là chỗ "bộ nhớ dài hạn" (§2.1) yếu nhất.
2. **Chưa đo được AI có hơn luật hay không.** §1.4.1 có evaluation gate (20–30 case) nhưng chưa có tập case, chưa có harness. Mọi tuyên bố "RAG tốt hơn" hôm nay là giả thuyết.
3. **Dữ liệu chỉ ra được ngoài qua provider cloud.** Organization không muốn gửi stack trace ra ngoài thì chỉ còn luật.

## 2. Decision

### 2.1 Ranh giới: model tự host trên máy chủ, Go giữ dữ liệu, Python chỉ offline

Chủ dự án muốn **tự host AI trên máy chủ của mình** (30-11). Vì vậy đường chạy thật không có bước nào cần Python: model chạy trong một model server, Go gọi nó bằng HTTP.

```text
máy chủ (server/atp.sh, compose)            ┌──── mạng ainet: internal, không ra internet ────┐
dashboard ─► api / worker (Go)                                                                │
               ├─► query: SQL pgvector + full-text, RRF  (Postgres 17 + pgvector)             │
               ├─► platform/embed ──HTTP /v1/embeddings──────► ollama  (model embedding)      │
               ├─► platform/llm   ──HTTP /v1/chat/completions► ollama  (model sinh câu trả lời)│
               └─► platform/embed ──HTTP /rerank (tùy chọn)──► tei     (cross-encoder)        │
                                                             └────────────────────────────────┘
ai-engine/ (Python) — không deploy: harness đánh giá, golden set, benchmark, fine-tune sau này;
                      chạy trên máy dev/CI, gọi api và ollama như một khách.
```

- **Ollama là model server**, chạy cùng compose trên máy chủ (service `ollama`, profile `ai`, volume giữ model). Nó vừa sinh câu trả lời vừa embed, cả hai qua API tương thích OpenAI. Nếu có GPU NVIDIA thì compose cấp GPU; không có thì chạy CPU, chậm hơn — tuần 1 và tuần 10 đo thật.
- **LLM:** Go gọi qua `LLM_PROVIDER=openai-compatible` + `LLM_BASE_URL=http://ollama:11434/v1` đã có (QĐ-18). Không cần code mới cho đường này.
- **Embedding:** client mới `platform/embed` nói `/v1/embeddings` chuẩn OpenAI, nên Ollama, vLLM, Text Embeddings Inference hay gateway công ty đều thay được bằng cấu hình.
- **Rerank (tùy chọn):** service `tei` (Hugging Face Text Embeddings Inference, có `/rerank` cho cross-encoder), chỉ thêm ở tuần 7 nếu E05 cho thấy có lợi.
- **Vector nằm trong chính Postgres 17 bằng `pgvector`**, bảng do `triage` sở hữu, có `project_id NOT NULL`, mọi truy vấn lọc `project_id` trước. Purge project/run xóa vector cùng đường purge hiện có — không có index thứ hai để quên xóa.
- **Truy xuất là SQL trong `query`**: ứng viên từ vector (HNSW, cosine) + ứng viên từ full-text (`tsvector` trên error + stack đã chuẩn hóa) → trộn bằng Reciprocal Rank Fusion → (tùy chọn) rerank top-k. `query` đã là chỗ đọc xuyên domain cho investigation.
- **Model server không có dữ liệu, không có tenant.** Nó nhận đoạn text đã redact và trả vector/điểm/câu trả lời; không có chuỗi kết nối DB, không key, mạng `ainet` không ra internet. Model được kéo về một lần lúc cài (`atp.sh ai pull <model>`, chỉ lệnh này mở đường ra ngoài), sau đó chạy kín.
- **`ai-engine/` (Python) chỉ offline**: `datasets/`, `benchmarks/`, `experiments/`, sau này fine-tune. Đọc bản export đã redact, gọi api và ollama như khách, ghi kết quả. Không nằm trong compose, không bao giờ nằm trên đường request của người dùng. Đây là phần chiếm phần lớn công sức AI của 3 tháng.

**Vì sao không làm khác:**

| Phương án | Bỏ vì |
|---|---|
| Service Python trên đường request để embed/rerank | Ollama và TEI đã có sẵn các API đó; thêm một service phải deploy, bảo mật, theo dõi mà không thêm năng lực nào |
| Python sở hữu retrieval + có DB riêng | Hai service ghi cùng một nghiệp vụ, phá §6.9 (một module một chủ); tenant isolation và purge phải viết lại lần hai bằng ngôn ngữ khác |
| Vector DB riêng (Qdrant, Weaviate…) | Thêm một datastore phải backup, TLS, purge, cross-tenant test. Quy mô (≤ vài trăm nghìn failure một organization) vừa HNSW của pgvector |
| Viết lại backend sang Python | Không có lý do kỹ thuật; mất test kiến trúc, tenant walk, gate T0–T4 đã đạt |
| Embedding qua API cloud | Stack trace rời server, trái mục tiêu tự host; model embedding nhỏ chạy CPU đủ cho đoạn text ≤ 2 KB |

### 2.1b Máy chủ mục tiêu và cỡ model

Chủ dự án chốt 30-11: máy chủ là **laptop ASUS Vivobook Pro 15, Ryzen 7, RTX 3050 Laptop**. Bản phổ biến của dòng này có **4 GB VRAM** và 16 GB RAM — **chưa xác nhận** trên máy thật (`nvidia-smi`, dung lượng RAM). Cùng máy đó còn chạy Postgres, api, worker, checker (Chromium) và có thể cả sandbox, nên RAM là tài nguyên chung.

| Việc | Cỡ model | Chạy ở đâu | Ghi chú |
|---|---|---|---|
| Sinh câu trả lời (investigation) | **3–4B tham số, lượng tử 4-bit** (~2–3 GB) | GPU, nằm trọn trong 4 GB VRAM | Lựa chọn chính. Model 7–8B 4-bit (~4,5–5 GB) **không vừa** 4 GB: phải chia GPU/CPU, chậm hơn nhiều — chỉ đưa vào benchmark tuần 10 để so |
| Embedding | ≤ ~600M tham số | CPU | Để GPU dành trọn cho model sinh; đoạn text ngắn nên CPU đủ nhanh cho backfill theo lô |
| Rerank (nếu có) | cross-encoder nhỏ | CPU | Chỉ top-k ≤ 20 mỗi investigation |

Hệ quả vận hành:

- **Một investigation chạy model cùng lúc** (concurrency 1 trên queue khi provider là local); các yêu cầu khác chờ. Trần 3 phút / 4 lượt của §1.4.1 giữ nguyên — tuần 1 đo xem model 3–4B có hoàn thành trong trần đó không.
- Ollama chỉ giữ một model sinh trong VRAM; embedding chạy CPU nên không đẩy nó ra.
- GPU trong Docker trên Windows cần Docker Desktop + WSL2 + driver NVIDIA. Nếu GPU passthrough không chạy được, phương án lùi là Ollama cài thẳng trên Windows, compose gọi qua `host.docker.internal` — khi đó firewall phải chặn cổng 11434 từ mạng ngoài. Tuần 1 chọn một trong hai và ghi vào `server/README.md`.
- Laptop làm máy chủ: cắm sạc, chế độ hiệu năng, tắt sleep; nhiệt độ GPU cao kéo dài làm giảm xung — tuần 10 đo khi chạy liên tục, không chỉ một lần.
- Cổng §3.4 "p95 ≤ 60 s **trên máy mục tiêu**" nghĩa là đo trên chính laptop này.

### 2.2 Embed cái gì

Một **failure document** cho mỗi kết quả fail đã resolve identity:

- error message đã chuẩn hóa (bỏ số, đường dẫn tạm, id — cùng hàm với `errorKey`) + message gốc cắt 1 KB;
- tối đa 8 frame stack đầu thuộc code của test (bỏ `node_modules`, nội bộ Playwright);
- tên test, file, project Playwright, environment;
- **không**: ảnh, video, trace, HAR, log thô, header, cookie, biến môi trường. Redaction của `text_artifact` (§1.4.1) chạy trước khi cắt.

Một **knowledge entry** cho mỗi quyết định của người: category, ghi chú, nhãn độ tin (§2.5). Investigation trích dẫn knowledge entry chứ không trích dẫn suy đoán của model.

Mỗi vector ghi `embedding_model` + `dim`. Một thời điểm chỉ một model hoạt động; đổi model = job backfill nền, đọc vẫn dùng model cũ đến khi xong.

### 2.3 Đưa vào investigation thế nào

Không thêm vòng agent mới. Thêm **một tool chỉ đọc** cho agent hiện có và cho luật:

| Tool | Input | Output |
|---|---|---|
| `similar_failures` (nâng cấp) | optional `limit` 1–10 | top-k failure khác trong cùng project: điểm, test, ngày, đoạn error, **quyết định của team** nếu có (category + nhãn độ tin), id nguồn để trích dẫn |
| `known_issues` (mới, P1) | none | issue đã `MARKED_KNOWN_ISSUE` còn mở có failure gần nghĩa |
| `code_context` (P1, sau review riêng) | none | file/hàm liên quan từ index mã nguồn — cần kết nối repository, cùng cổng với `github_change_context` (§1.4.1, "P3") |

Luật cũ giữ nguyên làm đường không-AI: khớp chính xác vẫn thắng; khớp ngữ nghĩa chỉ được đề xuất category khi điểm ≥ ngưỡng đã hiệu chỉnh trên tập đánh giá, và confidence của nó không vượt trần chưa hiệu chỉnh.

### 2.4 Công tắc và triển khai

- `EMBED=off|on` (mặc định `off`). `off`: mọi thứ chạy như hôm nay, `similar_failures` khớp chính xác. `on` cần `EMBED_BASE_URL` + `EMBED_MODEL`; thiếu thì api không khởi động (cùng kiểu `OAUTH_*`). `RERANK_URL` tùy chọn.
- LLM local không có công tắc mới: người vận hành đặt `LLM_PROVIDER=openai-compatible`, `LLM_BASE_URL=http://ollama:11434/v1`, `LLM_MODEL=<model>` như QĐ-18.
- Compose: Postgres là `postgres:17.5-alpine` **cộng pgvector build vào** (`backend/deploy/postgres/Dockerfile`, sửa 01-12). Không dùng image `pgvector/pgvector`: nó là Debian (glibc), volume hiện có do Alpine (musl) ghi — collation khác nhau, đổi image dưới dữ liệu cũ có thể làm index text sai mà không báo lỗi. CI build và chạy đúng image đó.
- Migration 0053 chỉ tạo `failure_embeddings` khi Postgres có pgvector; nơi không có (Postgres của máy dev), bảng không tồn tại, test vector tự bỏ qua, `EMBED=on` từ chối khởi động. Extension ở schema `public`, luôn gọi kèm schema, như `pg_trgm`.
- **Full-text** (tuần 6, migration 0054): `doc_tsv` = `to_tsvector('simple', document)` + GIN, cùng hàng với vector. Parser `simple` vì câu lỗi là code và định danh, nhiều ngôn ngữ, và `checkout-btn` phải tìm được đúng như viết. Truy vấn = OR các từ của document; trộn với vector bằng RRF (k = 60, mỗi danh sách 20).
- **Rerank** (tuần 7): TEI `/rerank` với `BAAI/bge-reranker-v2-m3` trên CPU (service `tei`, profile `rerank`, bật bằng `atp.sh ai rerank on`); cần văn bản của ứng viên nên migration 0055 lưu `doc_text` (document đã redact, cùng loại dữ liệu với vector và `doc_tsv`). Ngưỡng 0,5 trên điểm sigmoid, chưa hiệu chỉnh. Luật chưa dùng điểm rerank: chờ số đo.
- **Chưa có index ANN** (sửa 01-12): truy vấn đọc vector của một project, một model — quét chính xác. HNSW thêm khi số đo trên project thật cho thấy quét chậm, và theo từng model (index cần số chiều cố định, cột thì không).
- Service `ollama` (và `tei` nếu bật rerank) ở profile `ai` (như `sandboxd` ở `scripts`), mạng `ainet` `internal: true` chỉ api + worker thấy. `atp.sh ai up|pull|status` bật profile, kéo model, báo model nào đang có và có GPU không.
- Chỉ `platform/embed` và `platform/llm` được gọi model server (test kiến trúc), HTTP qua `platform/outbound`.
- Embed chạy ở worker (queue `triage.embed`, sau resolve identity), không trong request ingest. Backfill theo lô, có trần mỗi phút.

### 2.5 Nhãn: phân biệt "được chấp nhận" với "đã xác nhận"

Một hypothesis được accept chỉ nói "người thấy hợp lý", không chứng minh nguyên nhân. Thứ tự tin cậy dùng cho knowledge base, tập đánh giá và (sau này) dữ liệu huấn luyện:

| Nhãn | Nguồn | Dùng làm |
|---|---|---|
| `confirmed` | `RESOLVED` có category, hoặc người đánh nhãn trong tập vàng | Đáp án của tập đánh giá; knowledge entry trọng số cao |
| `accepted` | `HYPOTHESIS_ACCEPTED` chưa resolve | Knowledge entry; **không** làm đáp án đánh giá |
| `marked` | `MARKED_FLAKY`, `MARKED_KNOWN_ISSUE` | Knowledge entry theo đúng nghĩa của nó |
| `rejected` | `HYPOTHESIS_REJECTED` | Mẫu âm: category đó *không* phải đáp án |

## 3. Đánh giá — làm trước, không phải tuần 9

Không đo thì không biết RAG có hơn luật. Vì vậy tập đánh giá và harness là lát **đầu tiên**, trước khi có vector nào.

### 3.1 Tập dữ liệu

- **Golden set v0:** ≥ 60 failure đã redact, mỗi case có category `confirmed`, tập "failure cùng nguyên nhân" (đáp án cho retrieval) và các fact đúng. Nguồn: dữ liệu thật của project nội bộ + pilot (khi partner đồng ý), cộng failure **tạo có chủ đích** bằng cách làm hỏng app mẫu theo từng category (đổi selector, chậm API, sai dữ liệu seed, tắt dependency…). Case tổng hợp gắn nhãn `synthetic` và báo cáo tách riêng.
- **Chia theo thời gian:** knowledge base khi chấm case *x* chỉ chứa failure và quyết định có `occurred_at` **trước** `failureObservedAt` của *x*. Không bao giờ chia ngẫu nhiên — đáp án của chính case sẽ lọt vào ngữ cảnh.
- Tập vàng nằm trong repo dưới dạng đã redact (`ai-engine/datasets/`), có `README` ghi nguồn, ngày, cách redact. Dữ liệu pilot chỉ vào repo khi partner đồng ý bằng văn bản.

### 3.2 Năm thí nghiệm, cùng tập, cùng ngày

| ID | Phương pháp |
|---|---|
| E01 | Luật hiện tại (`RulesModel`) |
| E02 | Agent hiện tại + LLM cloud (model cố định, ghi rõ) |
| E03 | Agent hiện tại + LLM local, không RAG |
| E04 | E03 + `similar_failures` vector |
| E05 | E03 + hybrid (vector + full-text, RRF) + rerank |

### 3.3 Chỉ số

| Nhóm | Chỉ số |
|---|---|
| Phân loại | accuracy, macro-F1 trên 7 category §8.7, ma trận nhầm lẫn |
| Truy xuất | Recall@5, MRR trên tập "cùng nguyên nhân" |
| Trung thực | evidence support rate (mỗi fact trỏ về một nguồn tool đã trả), unsupported-claim rate, citation accuracy |
| Hiệu chỉnh | ECE / reliability diagram của confidence |
| Chi phí | latency p50/p95 (đầu-cuối và từng bước), token, VRAM/RAM đỉnh, ước tính tiền với provider cloud |
| Sau release | acceptance rate, decision rate, triage coverage, TTRC (§1.4 — giữ nguyên guardrail ≥ 30 quyết định / 14 ngày) |

Mỗi con số báo kèm khoảng tin cậy bootstrap 95 %. Với tập 60 case, chênh lệch nhỏ hơn khoảng đó **không** được viết là "tốt hơn".

### 3.4 Cổng bật mặc định

E04 hoặc E05 chỉ được bật mặc định khi, trên tập vàng `confirmed` (không tính `synthetic`): macro-F1 ≥ E01 + 0,10, unsupported-claim rate ≤ 5 %, và p95 latency của investigation ≤ 60 s trên máy mục tiêu. Không đạt → giữ opt-in, ghi số vào `backend/GATES.md`.

## 4. Lộ trình 12 tuần (30-11-2026 → 21-02-2027)

| Tuần | Bắt đầu | Lát | Xong khi |
|---|---|---|---|
| 1 | 30-11 | Ollama trên máy chủ (service `ollama`, profile `ai`, `atp.sh ai`); chạy investigation với model local qua `openai-compatible`; khung `ai-engine/` offline (uv, pytest, CI lint) | Investigation `done` với model local; lỗi schema, latency, RAM/VRAM ghi lại |
| 2 | 07-12 | Harness đánh giá + golden set v0 (≥ 30 case) | E01, E02 có số trên cùng tập |
| 3 | 14-12 | Golden set ≥ 60; E03 | Bảng E01–E03 có khoảng tin cậy |
| 4 | 21-12 | `platform/embed` (Ollama `/v1/embeddings`) + pgvector + migration + backfill job | Vector cho mọi failure của project mẫu; purge xóa vector (test) |
| 5 | 28-12 | `similar_failures` vector, tenant walk cho tool mới | E04 có số; Recall@5/MRR |
| 6 | 04-01 | Full-text + RRF | E05 không rerank |
| 7 | 11-01 | Rerank cross-encoder qua service `tei` | E05 đầy đủ; latency từng bước |
| 8 | 18-01 | Luật dùng kết quả ngữ nghĩa có ngưỡng hiệu chỉnh; nhãn §2.5 vào knowledge entry | Đường không-AI cũng hưởng retrieval |
| 9 | 25-01 | Hiệu chỉnh confidence (ECE), `known_issues` | Reliability diagram trong báo cáo |
| 10 | 01-02 | Benchmark inference: 2–3 model local × quantization trên máy thật | Bảng latency/VRAM/chất lượng |
| 11 | 08-02 | Bảo mật (redaction test, mạng `ainet`, test kiến trúc), GPU trong compose, tài liệu vận hành `atp.sh ai` | Gate cho `EMBED=on` và profile `ai` trong `GATES.md` |
| 12 | 15-02 | Báo cáo kỹ thuật + demo | `docs/ai-engine-report.md` với đủ E01–E05 (bản nháp có từ 03-12; ô "chờ máy chủ" điền từ `ai measure`) |

**Để sau, có điều kiện:** index mã nguồn (`code_context`) — cần quyết định kết nối repository và quyền riêng tư; phân tích ảnh khi fail — cần quyết định riêng về gửi ảnh cho model (§1.4.1 đã cấm ở MVP); fine-tune — chỉ khi có ≥ vài nghìn nhãn `confirmed`, không trước.

## 5. Consequences

- **Tốt:** "failure này giống lần nào trước" chạy được với lỗi khác chữ nhưng cùng nguyên nhân; organization có đường hoàn toàn nội bộ (embed local + LLM local); mọi tuyên bố về chất lượng AI có bảng số tái lập được.
- **Chi phí:** máy chủ phải chứa thêm model (vài GB đĩa, RAM/VRAM theo model); Postgres cần extension; Python chỉ vào CI cho phần offline, không vào image deploy; máy chạy LLM local cần GPU hoặc chấp nhận chậm — **chưa biết cấu hình máy chủ**, nên tuần 1 và tuần 10 đo thật trước khi chọn model.
- **Rủi ro:** tập vàng nhỏ dễ cho kết luận sai — chặn bằng khoảng tin cậy và cổng §3.4; dữ liệu pilot thật có thể ít trong 3 tháng — case tổng hợp bù nhưng báo cáo tách riêng; model local nhỏ có thể không theo được schema JSON nghiêm — tuần 1 đo, `llm.Validate` vẫn chặn câu trả lời sai hình.
- **Không đổi:** AI chỉ đề xuất, người duyệt (QĐ-4); `TriageEvent` là nguồn sự thật của TTRC; dữ liệu gửi ra provider chỉ khi người bấm (QĐ-15); host provider cố định trong code (QĐ-18).

## 6. Hệ quả tới văn bản khi build

Mỗi lát cập nhật trong cùng commit: SPEC §0.5 + §1.18c, `backend/GATES.md` (bằng chứng), `openapi.yaml` (nếu DTO investigation đổi), `.env.example` (`EMBED*`, `RERANK_URL`, ví dụ `LLM_*` cho Ollama), `backend/deploy` compose (profile `ai`), `server/atp.sh` + `server/README.md` (lệnh `ai`), `README.md`, `ai-engine/README.md`.
