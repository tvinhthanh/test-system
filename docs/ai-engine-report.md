# AI Engine — báo cáo kỹ thuật (QĐ-20)

**Trạng thái:** bản nháp 03-12-2026. Phần đã build và số đo trên **dữ liệu tổng hợp** là thật; các ô ghi *chờ máy chủ* được điền từ `./server/atp.sh ai measure` (một file Markdown) và từ E02 khi có key. Thiết kế và lý do: [`adr-002-ai-engine.md`](adr-002-ai-engine.md). Bằng chứng từng phần: `backend/GATES.md` (các mục "QĐ-20").

## 1. Bài toán

Một test E2E fail. Người triage cần trả lời: lỗi của app, của test, của môi trường, của dữ liệu, của bên thứ ba, hay chỉ là timing? Trước QĐ-20, ATP đã có investigation agent có trần (4 lượt model, 6 tool chỉ đọc) và đường luật không cần key; "failure này giống lần nào trước" chỉ khớp khi câu lỗi **giống y hệt** sau khi chuẩn hóa.

Mục tiêu 3 tháng: tìm lại failure cùng nguyên nhân **theo nghĩa**, chạy được **hoàn toàn trên máy chủ của mình**, và **đo được** trước khi tin.

## 2. Kiến trúc đã build

```text
api / worker (Go) ── triage ── query: SQL pgvector + full-text, RRF   (Postgres 17 alpine + pgvector)
        │                 └── platform/embed  ─► ollama  /v1/embeddings   (bge-m3)
        │                 └── platform/rerank ─► tei     /rerank          (bge-reranker-v2-m3, CPU, tùy chọn)
        └── platform/llm  ─────────────────────► ollama  /v1/chat/completions (model 3–4B, GPU)
ai-engine/ (Python, offline): replay agent, chấm điểm, truy xuất, hiệu chỉnh, tổng hợp — không deploy
```

| Phần | Ở đâu | PR |
|---|---|---|
| Model server tự host, mạng `ainet` không ra internet, `atp.sh ai …` | `backend/deploy/compose.yml`, `server/atp.sh` | #25 |
| Hợp đồng agent dùng chung Go ↔ Python | `internal/triage`, `ai-engine/contracts/` | #25, #28 |
| E01 chạy luật thật trên file | `cmd/evalrules` | #27 |
| Failure document có redaction, vector trong Postgres, worker embed, failure gần nghĩa vào investigation | `internal/triage/{embeddoc,embeddings,semantic}.go`, migration 0053 | #28 |
| Hybrid full-text + vector, trộn RRF | migration 0054, `HybridFailures` | #29 |
| Rerank cross-encoder | `platform/rerank`, migration 0055 | #31 |
| ECE / Brier / reliability; alert `EmbeddingsStalled`; ranh giới kiến trúc | `ai-engine/atp_ai/metrics.py`, `deploy/prometheus/alerts.yml`, `test/arch` | #31 |

Nguyên tắc giữ suốt: AI chỉ đề xuất, người duyệt (QĐ-4); mọi truy vấn lọc `project_id`; dữ liệu gửi model đã redact; vector bị xóa cùng purge; luật vẫn là đường không-AI và không đổi khi không có embedding.

## 3. Phương pháp đo

- **Tập dữ liệu.** `synthetic-v0` (32 failure, 7 category) cho phân loại; `retrieval-v0` (34 failure, 12 nguyên nhân) cho truy xuất. Cả hai **tổng hợp**, do cùng người viết luật soạn; nhiều câu lỗi cố ý không lộ category. Golden set thật (`confirmed`): **0 case** tới nay.
- **Thí nghiệm** (ADR-002 §3.2): E01 luật · E02 agent + model cloud · E03 agent + model local · E04 + vector · E05 + hybrid + rerank. Truy xuất: exact · text · vector · hybrid · hybrid+rerank.
- **Chỉ số.** Accuracy, macro-F1 với khoảng tin cậy bootstrap 95 %; Recall@5, MRR, P@1; ECE, Brier; giây/investigation, token/giây, VRAM.
- **Fidelity.** Agent được replay với đúng prompt/schema/trần mà worker gửi (`TestInvestigationContract`); document để truy xuất do chính hàm của worker sinh (`TestRetrievalDocs`).

## 4. Kết quả

### 4.1 Phân loại (`synthetic-v0`, 32 case)

| Thí nghiệm | Model | Accuracy | Macro-F1 [95 % CI] | ECE | Brier | Giây p50 / p95 |
|---|---|---:|---|---:|---:|---|
| E01 | `rules-v1` | 0.56 | 0.50 [0.33, 0.66] | 0.13 | 0.22 | — |
| E02 | *(model cloud)* | *chờ key* | | | | |
| E03 | *(model local trên Vivobook)* | *chờ máy chủ* | | | | |

Luật trả `app_bug` cho 17/32 case (đúng 5) và tự tin quá mức ở khoảng 0,4–0,6 (nói 0,55, đúng 0,31).

### 4.2 Truy xuất (`retrieval-v0`, 34 truy vấn)

| Cách | Recall@5 | MRR | P@1 |
|---|---:|---:|---:|
| exact (production trước QĐ-20) | 0.00 | 0.00 | 0.00 |
| text (BM25, xấp xỉ full-text Postgres) | 0.63 | 0.60 | 0.41 |
| vector (`bge-m3`) | *chờ máy chủ* | | |
| hybrid (RRF) | *chờ máy chủ* | | |
| hybrid + rerank | *chờ máy chủ* | | |

exact = 0 là **do cách soạn tập** (câu chữ trong một nguyên nhân cố ý khác nhau), không phải bằng chứng exact vô dụng trên dữ liệu thật.

### 4.3 Máy chủ (ASUS Vivobook Pro 15, RTX 3050 Laptop 4 GB, 16 GB RAM)

| Đo | Giá trị |
|---|---|
| Model sinh, nằm trọn GPU? | *chờ máy chủ* (`ai measure`, mục 1) |
| Token/giây (`eval rate`) | *chờ máy chủ* (mục 2) |
| Giây/investigation p50 / p95 | *chờ máy chủ* (mục 3) |
| Embed ms/document; rerank s/truy vấn | *chờ máy chủ* (mục 4) |

## 5. Giới hạn và nguy cơ sai

- **Dữ liệu tổng hợp, cùng tác giả với luật.** Mọi con số ở §4 là so sánh trên cùng đầu vào, không phải chất lượng. Khoảng tin cậy rộng (32–34 case).
- **Ngưỡng chưa hiệu chỉnh.** Cosine 0,80 / 0,85, chữ top 5 + cosine 0,60, rerank 0,5 là phỏng đoán thận trọng — ADR-002 §2.3 đòi hiệu chỉnh trên tập `confirmed`.
- **Text trong harness là BM25,** không phải `ts_rank_cd` của Postgres; số "text" là xấp xỉ.
- **Agent và luật chưa dùng điểm rerank;** chỉ agent thấy nó.
- **Phần cứng:** 4 GB VRAM giới hạn model sinh ở cỡ 3–4B; 7–8B phải chia CPU.

## 6. Việc tiếp

1. Điền §4.1 (E03) và §4.2–4.3 từ một lần `ai measure` trên Vivobook; chọn model sinh.
2. E02 với một model cloud trên cùng 32 case để có trần so sánh.
3. Gom failure thật có `RESOLVED` + category → golden set v1; hiệu chỉnh các ngưỡng ở §5 trên tập đó; chỉ khi đạt cổng ADR-002 §3.4 mới bật mặc định.
4. Fine-tune: chưa — cần vài nghìn nhãn `confirmed` (ADR-002 §4).
