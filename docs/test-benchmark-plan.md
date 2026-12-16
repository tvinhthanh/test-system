# Kế hoạch benchmark các loại test

> Ngày 07-12-2026, viết trên `main` tại `743a4d8`. Đây là **kế hoạch và định nghĩa metric**, chưa
> có số đo nào. Các ngưỡng ghi "đề xuất" chỉ để chốt **sau** lần đo đầu, giống cách
> `backend/GATES.md` làm: chưa chạy thì chưa đạt.
> Phạm vi gồm mọi cách test đang có (xem [`test-types-roadmap.md`](test-types-roadmap.md) §1) và cách
> so một loại mới trước khi nhận nó. Chất lượng AI điều tra lỗi đã có E01–E05 trong
> `ai-engine/`, nên không lặp lại ở đây.

## 1. Câu hỏi benchmark phải trả lời

1. **Bắt đúng không?** Trên một site có lỗi biết trước, mỗi loại test bắt được bao nhiêu lỗi, và báo sai bao nhiêu.
2. **Ổn định không?** Site không đổi, chạy lại nhiều lần, kết quả có giữ nguyên không.
3. **Nhanh và tốn bao nhiêu?** Thời gian, CPU, RAM và dung lượng cho mỗi run, case, variant.
4. **Chịu tải được bao nhiêu?** Cùng lúc chạy được bao nhiêu run trước khi hàng chờ dài ra.
5. **An toàn không?** Guard, sandbox và chứng minh sở hữu có chặn đủ không. Đây là cổng đạt/không đạt, không phải điểm số.
6. **So với công cụ chuẩn thì sao?** Kết quả của ATP lệch bao nhiêu so với chính công cụ gốc (axe CLI, Lighthouse, k6, ZAP). Số này cũng dùng để quyết định có nên thêm loại mới không.

## 2. Bộ dữ liệu: site bench có lỗi biết trước

Tạo `bench/site/`, một site tĩnh và vài endpoint, chạy trong compose của bench. Mỗi lỗi được cài có một dòng trong `defects.jsonl`:

```json
{"id": "a11y-img-alt-01", "kind": "accessibility", "page": "/shop", "expect": "image-alt", "severity": "serious"}
```

| Nhóm | Số lỗi cài (đề xuất) | Ví dụ |
|---|---:|---|
| Link và trang | 10 | link 404, redirect vòng, trang mồ côi chỉ tới được qua sitemap |
| Lỗi JS | 6 | exception khi tải, lỗi sau khi bấm, promise reject không bắt |
| Accessibility | 20 | thiếu alt, input không label, tương phản thấp, heading nhảy cấp, focus bẫy |
| Performance | 6 | ảnh nặng làm LCP chậm, layout shift, TTFB chậm có kiểm soát (delay cấu hình được) |
| Bảo mật thụ động | 10 | thiếu HSTS/CSP/nosniff, cookie phiên thiếu cờ, mixed content, header lộ phiên bản |
| Chức năng (cho auto test) | 10 | form không validate, nút không phản hồi, thông báo sai, luồng đăng nhập hỏng có điều kiện |
| Theo trình duyệt | 5 | lỗi chỉ hiện trên WebKit hoặc Firefox, lỗi chỉ ở màn phone |

Kèm theo là **một bản sạch** của cùng site (`?clean=1` hoặc một build riêng) để đo báo sai. Mỗi lỗi cài là một cờ bật/tắt, nên bật từng lỗi một cũng làm được.

Quy tắc giống `synthetic-v0`: **site bench không phải site thật**. Điểm trên nó chỉ để so các phiên bản ATP với nhau và với công cụ gốc. Không báo ra ngoài như "chất lượng sản phẩm".

## 3. Metric

### 3.1 Bắt lỗi

| Metric | Công thức | Ghi chú |
|---|---|---|
| Recall | lỗi cài bị bắt / lỗi cài trong phạm vi của loại test | Mỗi loại test chỉ chấm trên nhóm lỗi nó nhận làm |
| Precision | finding đúng lỗi cài / tổng finding | Finding không khớp lỗi nào thì xem tay một lần, rồi ghi vào `known-extra.jsonl` nếu đúng là lỗi thật của site bench |
| False positive trên bản sạch | số finding trên bản sạch | Mục tiêu là 0. Mỗi finding phải có lý do trong báo cáo |
| Độ lệch so với công cụ gốc | \|ATP − tool\| / tool, theo từng rule hoặc metric | a11y so với `@axe-core/cli` cùng phiên bản; performance so với Lighthouse; security so với ZAP baseline; load so với k6 |

### 3.2 Ổn định

| Metric | Công thức |
|---|---|
| Flip rate | số case có kết quả đổi giữa các lần / số case, trên N = 20 lần chạy liền nhau, site không đổi |
| Độ biến thiên số đo | hệ số biến thiên (CV = độ lệch chuẩn / trung bình) của LCP, FCP, TTFB, p95 của load test |
| Tỷ lệ lỗi hạ tầng | lần chạy kết thúc bằng lỗi của ATP (timeout guard, checker restart) / tổng lần chạy |

### 3.3 Tốc độ và chi phí

Đo ở hai mức: mỗi run và mỗi đơn vị (case × variant, trang, request).

| Metric | Nguồn |
|---|---|
| Thời gian chờ hàng đợi p50/p95 | `queued_at` → `started_at` trong DB |
| Thời gian chạy p50/p95 | `started_at` → `finished_at` |
| Thời gian mỗi case × variant | kết quả từng case |
| CPU-giây, RAM đỉnh | `docker stats` lấy mẫu mỗi giây cho `checker`, `sandboxd` và container job |
| Dung lượng artifact | tổng byte ảnh, trace, log mỗi run |
| Overhead của ATP | thời gian ATP − thời gian chạy công cụ gốc trên cùng việc (script run so với `npx playwright test` trực tiếp, load so với k6) |

### 3.4 Chịu tải

| Metric | Cách đo |
|---|---|
| Run đồng thời tối đa | tăng dần số run cùng lúc tới khi p95 chờ hàng đợi > 60 s hoặc có lỗi hạ tầng |
| Case/phút ổn định | chạy 30 phút ở mức 80% của số trên |
| Trần thật của load test | rps tối đa mà bộ tạo tải đạt được ở `LOAD_MAX_VUS`, so với k6 trên cùng máy (kiểm xem bộ tạo tải hay site là nút cổ chai) |
| Import | thời gian và RAM khi nhập file JUnit 1k / 10k / 50k testcase |

### 3.5 An toàn (cổng đạt/không đạt)

Mỗi dòng phải **đạt 100%**, không có điểm trung bình:

- Guard chặn mọi địa chỉ cấm: loopback, link-local/metadata, private khi chưa cho phép, DNS rebinding. Đo bằng danh sách URL tấn công cố định.
- Load test, k6 và các loại gửi request bất thường sau này (ZAP, Schemathesis) không gửi một request nào khi thiếu chứng minh sở hữu hoặc chứng minh hết hạn giữa chừng.
- Job sandbox không ra được mạng ngoài site của environment, chạy uid 10001, rootfs chỉ đọc, quá giờ thì bị dừng, không để lại container hoặc mạng nào. Đây là các kiểm tra hiện có trong `sandbox/test/e2e.sh`, chạy lại trong bench.
- Trần (`LOAD_MAX_*`, `SCRIPT_MAX_SECONDS`, số run mỗi ngày) giữ đúng khi script hoặc request đòi vượt trần.

### 3.6 Người dùng (cho cách test không code)

| Metric | Cách đo |
|---|---|
| Thời gian tới kết quả đầu tiên | từ lúc đăng nhập tới lúc thấy kết quả URL check hoặc auto test đầu tiên, theo kịch bản cố định trong `frontend/scripts/` |
| Số thao tác | số click và lần nhập cho cùng kịch bản |
| Case AI soạn chạy được | case nháp AI soạn chạy đạt ngay / tổng case nháp, trên site bench. Phần này dùng chung với đo AI drafts, không đo hai lần |

## 4. Thí nghiệm

Mỗi thí nghiệm có id cố định, chạy bằng một lệnh, ghi kết quả ra `bench/results/<id>-<thời điểm>.json` và một trang tổng hợp `.md`, giống `ai-engine/results/`.

| Id | Loại test | Metric chính | Công cụ so sánh |
|---|---|---|---|
| B01 | URL check | recall/precision theo nhóm (link, JS, a11y, perf, security), thời gian mỗi trang | axe CLI, Lighthouse |
| B02 | Auto test, ma trận 3 trình duyệt × 3 thiết bị | recall lỗi chức năng và lỗi theo trình duyệt, flip rate, thời gian mỗi case × variant | `npx playwright test` cùng kịch bản viết tay |
| B03 | Ba bước kiểm tra (`check_*`) | độ lệch với công cụ gốc, CV của số đo performance | axe CLI, Lighthouse, ZAP baseline (chỉ phần thụ động) |
| B04 | Site scan | số trang tìm được / số trang thật (kể cả trang mồ côi), thời gian | danh sách trang của site bench |
| B05 | Load test | rps và p50/p95/p99 so với k6 cùng target, trần thật, overhead | k6 |
| B06 | Script run (Playwright, k6) | overhead so với chạy trực tiếp, thời gian khởi động container, RAM đỉnh | chạy trực tiếp trên host |
| B07 | Import JUnit / reporter | thời gian và RAM theo cỡ file, độ đúng số test (pass/fail/skip khớp 100%) | file JUnit sinh sẵn |
| B08 | Chịu tải tổng | run đồng thời tối đa, case/phút ổn định, p95 hàng đợi | — |
| B09 | An toàn | mọi cổng §3.5 | — |
| B10 | Loại mới (khi đề xuất) | cùng bộ B01–B09 phù hợp, chạy **trước** khi viết QĐ | công cụ gốc của loại đó |

B10 là cách dùng benchmark cho roadmap. Ví dụ muốn thêm Lighthouse (roadmap #6) thì chạy B03 trước: nếu `check_performance` đã lệch Lighthouse dưới mức chấp nhận ở các metric Core Web Vitals, lợi ích thêm chủ yếu là SEO/best practices và phải chứng minh riêng phần đó.

## 5. Ngưỡng đề xuất (chốt sau lần đo đầu)

| Metric | Đề xuất ban đầu |
|---|---|
| Recall a11y so với axe CLI cùng phiên bản | ≥ 0,95 (cùng engine, lệch chỉ do phạm vi trang hoặc thời điểm quét) |
| False positive trên bản sạch | 0 cho mọi loại |
| Flip rate auto test trên site không đổi | ≤ 1% |
| CV của LCP trên cùng máy | ≤ 15% |
| Lệch p95 load test so với k6 | ≤ 20% ở cùng VU và thời gian |
| Overhead script run | ≤ 15 s khởi động + ≤ 10% thời gian chạy |
| Cổng an toàn | 100%, không ngoại lệ |

Sau lần đo đầu, mỗi ngưỡng hoặc giữ nguyên, hoặc đổi kèm lý do ghi vào `backend/GATES.md`. Một ngưỡng không chốt được vì số dao động quá lớn thì đó là kết quả cần báo, không được tự nới.

## 6. Cách chạy và nơi lưu

- **Môi trường ghi kèm mỗi kết quả:** CPU, RAM, OS, phiên bản Docker, commit ATP, phiên bản Playwright/axe/k6, số lượng `CHECKER_*`. Không so hai kết quả khác máy như cùng một dãy số.
- **Hai mức chạy:**
  - **Bench nhỏ trong CI:** B01, B03, B07 và B09 trên một phần site bench, vài phút mỗi lần. Chặn PR khi cổng an toàn rớt hoặc recall tụt so với lần trước. Không chặn theo thời gian, vì máy CI dao động.
  - **Bench đầy đủ trên máy chủ:** mọi B01–B09, theo một lệnh `./server/atp.sh bench` (giống `ai measure`), xuất một trang tổng hợp để gửi lại.
- **Lưu:** JSON thô vào `bench/results/` (không commit số liệu của máy dev). Trang tổng hợp đã chốt chép vào `backend/GATES.md` kèm ngày, lệnh và commit.

## 7. Các bước làm

| Bước | Việc | Ra gì | Trạng thái |
|---:|---|---|---|
| 1 | Site bench + `defects.jsonl` + bản sạch | `bench/site/`, unit test kiểm mỗi lỗi bật/tắt đúng | ✅ 07-12 — 7 trang, 22 lỗi của B01 |
| 2 | Harness chấm B01: trực tiếp trên code checker, và qua API ATP | `bench/direct.mjs`, `bench/run.mjs`, `bench/score.mjs` | ✅ phần trực tiếp; ⏳ phần qua API chưa chạy (cần server bench có `URLCHECK_ALLOW_PRIVATE=on`, không bật trên server người dùng) |
| 3 | Lấy mẫu tài nguyên (`docker stats`) và thời gian từ DB | metric §3.3 cho mọi B | |
| 4 | Chạy công cụ gốc trong container cùng phiên bản | B03, B05, B06 có cột so sánh | |
| 5 | B02, B04, B07, B08, B09 | đủ B01–B09 | |
| 6 | Lần đo đầu trên máy chủ, chốt ngưỡng §5 | dòng mới trong `backend/GATES.md` | |
| 7 | Bench nhỏ vào CI | job `bench` trong `.github/workflows/ci.yml` | |

Theo QĐ-20, ba tháng tới ưu tiên AI Engine. Bước 1–2 (site bench và B01) đủ nhỏ để làm xen kẽ, và site bench cũng dùng được làm nguồn failure thật hơn cho tập đánh giá AI. Các bước sau chờ một QĐ.

## 8. Lần chạy B01 đầu tiên (07-12-2026, trực tiếp, laptop dev)

Chạy `bench/direct.mjs` trong `atp/sandbox-playwright:local` (Playwright 1.63.0, Chromium), 7 trang × 2 chế độ × 3 vòng. Số thời gian là của laptop dev, không dùng để so.

| Lần | Recall | Precision | Báo sai trên bản sạch | Flip | Ghi chú |
|---|---:|---:|---:|---:|---|
| 1 | 0,818 | 1 | 0 | — | 4 lỗi bỏ sót |
| 2 | 0,955 | 1 | 0 | 0 | sau khi sửa 3 lỗi của chính site bench |
| 3 | **1** | **1** | **0** | **0** | sau khi sửa 1 lỗi thật của checker |

Bốn lần bỏ sót của lần 1, mỗi cái một bài học:

- **Lỗi của site bench (3):**
  - Ô nhập chỉ có `placeholder`: axe tính placeholder là tên, nên không vi phạm `label`.
  - Ảnh SVG một màu bị Chromium loại khỏi LCP (ảnh low-entropy), nên trang "chậm" đo ra 28 ms. Nay dùng stylesheet chặn render trả về sau 3,2 s.
  - Trùng id ARIA: axe đã bỏ quy tắc này khỏi bộ WCAG khi WCAG 2.2 bỏ tiêu chí 4.1.1. Nay dùng giá trị ARIA sai (`aria-valid-attr-value`).
  - Ngoài ra, trang rộng mà thiếu viewport thì Chrome trên điện thoại thu nhỏ trang cho vừa, nên lỗi tràn ngang bị che. Hai lỗi này đã tách ra hai trang.
- **Lỗi của checker (1):** "Fits a phone screen" lấy `scrollWidth − innerWidth`. Khi giả lập điện thoại (`isMobile`), `innerWidth` nở theo nội dung (1216 px), nên trang rộng 1200 px **có** viewport vẫn được báo là vừa màn hình. Đã sửa sang `clientWidth`, thêm test trong `checker/test/check.test.mjs`. Đây là lỗi người dùng gặp được.
