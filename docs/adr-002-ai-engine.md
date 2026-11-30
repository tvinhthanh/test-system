# ADR-002: AI Engine — tìm failure tương tự theo nghĩa, RAG cho investigation, đo được trước khi tin

**Status:** Hướng đi **Accepted** (chủ dự án 30-11-2026: phát triển tiếp repo này, 3 tháng 12-2026 → 02-2027 dồn vào AI). Thiết kế dưới đây **Proposed** — từng lát chuyển sang "đã build" ở SPEC §0.5 khi có bằng chứng trong `backend/GATES.md`.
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

### 2.1 Ranh giới: Go giữ dữ liệu, Python chỉ tính toán

```text
                         ┌──────────── mạng nội bộ, không ra internet ────────────┐
dashboard ─► api (Go) ─► triage ─► query (SQL: pgvector + full-text, RRF)        │
                 │           │                                                     │
                 │           └─► platform/aiengine ──HTTP──► ai-engine (Python)    │
                 │                                            embed / rerank       │
                 │                                            (không DB, không key)│
                 └─► platform/llm ──► provider cloud  hoặc  Ollama/vLLM local ◄────┘
```

- **`ai-engine/` (Python, mới)** là service tính toán **không trạng thái**: `POST /embed`, `POST /rerank`, `GET /healthz`, `GET /models`. Không có chuỗi kết nối DB, không có key provider, không gọi ra internet; model tải sẵn vào image hoặc volume lúc build. Tenant không đi qua nó — nó nhận đoạn text đã redact và trả vector/điểm.
- **Vector nằm trong chính Postgres 17 bằng `pgvector`**, bảng do `triage` sở hữu, có `project_id NOT NULL`, mọi truy vấn lọc `project_id` trước. Purge project/run xóa vector cùng đường purge hiện có — không có index thứ hai để quên xóa.
- **Truy xuất là SQL trong `query`**: ứng viên từ vector (HNSW, cosine) + ứng viên từ full-text (`tsvector` trên error + stack đã chuẩn hóa) → trộn bằng Reciprocal Rank Fusion → (tùy chọn) `ai-engine /rerank` trên top-k. `query` đã là chỗ đọc xuyên domain cho investigation.
- **LLM local không đi qua Python.** Ollama/vLLM nói giao thức OpenAI; Go gọi thẳng qua `LLM_PROVIDER=openai-compatible` đã có. Thêm một hop Python chỉ để chuyển tiếp là thêm một chỗ hỏng.
- **Đánh giá và thí nghiệm là Python offline** (`ai-engine/benchmarks`, `ai-engine/experiments`): đọc một bản export đã redact, gọi api/ai-engine như khách, ghi kết quả. Không chạy trong request của người dùng.

**Vì sao không làm khác:**

| Phương án | Bỏ vì |
|---|---|
| Python sở hữu retrieval + có DB riêng | Hai service ghi cùng một nghiệp vụ, phá §6.9 (một module một chủ); tenant isolation và purge phải viết lại lần hai bằng ngôn ngữ khác |
| Vector DB riêng (Qdrant, Weaviate…) | Thêm một datastore phải backup, TLS, purge, cross-tenant test. Quy mô (≤ vài trăm nghìn failure một organization) vừa HNSW của pgvector |
| Viết lại backend sang Python | Không có lý do kỹ thuật; mất test kiến trúc, tenant walk, gate T0–T4 đã đạt |
| Embedding qua API cloud | Stack trace rời server ngay cả khi organization chọn "không gửi ra ngoài"; model nhỏ chạy CPU đủ cho đoạn text ≤ 2 KB |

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

- `AI_ENGINE=off|on` (mặc định `off`). `off`: mọi thứ chạy như hôm nay, `similar_failures` khớp chính xác. `on` cần `AI_ENGINE_URL` + `AI_ENGINE_TOKEN`; thiếu thì api không khởi động (cùng kiểu `OAUTH_*`).
- Compose: image Postgres đổi sang bản có `pgvector` (`pgvector/pgvector:pg17`), migration `CREATE EXTENSION IF NOT EXISTS vector`. Bản cài đã có dữ liệu: `atp.sh update` đổi image, dữ liệu giữ nguyên.
- Service `ai-engine` ở profile `ai` (như `sandboxd` ở `scripts`), mạng `ainet` `internal: true` chỉ api + worker thấy.
- Chỉ `platform/aiengine` được gọi `ai-engine` (test kiến trúc), HTTP qua `platform/outbound`.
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
| 1 | 30-11 | Khung `ai-engine/` (FastAPI, uv, Dockerfile, CI lint + test); chạy thử investigation với Ollama qua `openai-compatible` | Investigation `done` với model local; lỗi schema ghi lại |
| 2 | 07-12 | Harness đánh giá + golden set v0 (≥ 30 case) | E01, E02 có số trên cùng tập |
| 3 | 14-12 | Golden set ≥ 60; E03 | Bảng E01–E03 có khoảng tin cậy |
| 4 | 21-12 | `/embed` + pgvector + migration + backfill job | Vector cho mọi failure của project mẫu; purge xóa vector (test) |
| 5 | 28-12 | `similar_failures` vector, tenant walk cho tool mới | E04 có số; Recall@5/MRR |
| 6 | 04-01 | Full-text + RRF | E05 không rerank |
| 7 | 11-01 | `/rerank` cross-encoder | E05 đầy đủ; latency từng bước |
| 8 | 18-01 | Luật dùng kết quả ngữ nghĩa có ngưỡng hiệu chỉnh; nhãn §2.5 vào knowledge entry | Đường không-AI cũng hưởng retrieval |
| 9 | 25-01 | Hiệu chỉnh confidence (ECE), `known_issues` | Reliability diagram trong báo cáo |
| 10 | 01-02 | Benchmark inference: 2–3 model local × quantization trên máy thật | Bảng latency/VRAM/chất lượng |
| 11 | 08-02 | Bảo mật (redaction test, mạng `ainet`, test kiến trúc), compose profile `ai`, tài liệu vận hành | Gate cho `AI_ENGINE=on` trong `GATES.md` |
| 12 | 15-02 | Báo cáo kỹ thuật + demo | `docs/ai-engine-report.md` với đủ E01–E05 |

**Để sau, có điều kiện:** index mã nguồn (`code_context`) — cần quyết định kết nối repository và quyền riêng tư; phân tích ảnh khi fail — cần quyết định riêng về gửi ảnh cho model (§1.4.1 đã cấm ở MVP); fine-tune — chỉ khi có ≥ vài nghìn nhãn `confirmed`, không trước.

## 5. Consequences

- **Tốt:** "failure này giống lần nào trước" chạy được với lỗi khác chữ nhưng cùng nguyên nhân; organization có đường hoàn toàn nội bộ (embed local + LLM local); mọi tuyên bố về chất lượng AI có bảng số tái lập được.
- **Chi phí:** thêm một ngôn ngữ (Python) vào CI và image; Postgres cần extension; máy chạy LLM local cần GPU hoặc chấp nhận chậm — **chưa biết cấu hình máy mục tiêu**, nên tuần 1 và tuần 10 đo thật trước khi chọn model.
- **Rủi ro:** tập vàng nhỏ dễ cho kết luận sai — chặn bằng khoảng tin cậy và cổng §3.4; dữ liệu pilot thật có thể ít trong 3 tháng — case tổng hợp bù nhưng báo cáo tách riêng; model local nhỏ có thể không theo được schema JSON nghiêm — tuần 1 đo, `llm.Validate` vẫn chặn câu trả lời sai hình.
- **Không đổi:** AI chỉ đề xuất, người duyệt (QĐ-4); `TriageEvent` là nguồn sự thật của TTRC; dữ liệu gửi ra provider chỉ khi người bấm (QĐ-15); host provider cố định trong code (QĐ-18).

## 6. Hệ quả tới văn bản khi build

Mỗi lát cập nhật trong cùng commit: SPEC §0.5 + §1.18c, `backend/GATES.md` (bằng chứng), `openapi.yaml` (nếu DTO investigation đổi), `.env.example` (`AI_ENGINE*`), `backend/deploy` compose, `README.md`, `ai-engine/README.md`.
