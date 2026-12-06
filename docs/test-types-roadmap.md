# Các loại test còn có thể triển khai

> Ngày 07-12-2026, viết trên `main` tại `743a4d8`. Đây là danh sách để chọn, chưa phải quyết định.
> Thứ tự ưu tiên hiện hành vẫn là QĐ-20 (12-2026 → 02-2027 dồn vào AI Engine). Theo §4.1, các loại
> như visual regression nằm ở P5, "chỉ khi có cầu trả tiền". Mục nào trong tài liệu này được chọn
> thì phải thành một QĐ trong `SPEC.md` trước khi làm.

## 1. Hiện có gì

Có 7 cách test, chạy bằng 3 công cụ bên ngoài: **Playwright**, **axe-core** và **k6**.

| Cách test | Chạy ở | Công cụ ngoài |
|---|---|---|
| Test thủ công: 10 loại theo QĐ-15 (smoke, regression, e2e, functional, performance, security, usability, accessibility, compatibility, recovery) | người test | — |
| URL check | `checker` | Playwright (Chromium), axe-core |
| Auto test: case theo bước, ma trận Chromium/Firefox/WebKit × desktop/phone/tablet | `checker` | Playwright |
| Bước kiểm tra trong case: `check_accessibility`, `check_performance`, `check_security` | `checker` | axe-core cho accessibility; hai bước kia là code tự viết |
| Site scan | `checker` | Playwright |
| Load test (cần chứng minh sở hữu host) | `checker` | phần gửi HTTP của Playwright; bộ tạo tải là code tự viết |
| Script run trong sandbox | `sandboxd` | `@playwright/test` 1.63.0, `grafana/k6:1.0.0` |
| Nhận kết quả từ CI | API | reporter Playwright tự viết, JUnit XML |

Muốn thêm một loại test mới thì có ba chỗ cắm, xếp theo rủi ro tăng dần (giống bốn tầng của QĐ-19):

- **A. Thêm bước hoặc check mới trong `checker`.** Không chạy code của người dùng, đi qua proxy guard có sẵn.
- **B. Thêm một image mới cho `sandboxd`.** Chạy code hoặc công cụ của team trong sandbox. Kết quả nhập qua JUnit, nên không phải đổi schema.
- **C. Thêm định dạng import.** Team tự chạy tool trong CI, ATP chỉ nhận kết quả.

## 2. Các loại có thể làm

Độ lớn ước lượng: **S** = vài ngày, **M** = 1–2 tuần, **L** = trên 3 tuần. Đây là ước lượng thô, chưa đo.

| # | Loại test | Công cụ đề xuất | Chỗ cắm | Độ lớn | Rủi ro / điều kiện |
|---|---|---|---|---|---|
| 1 | **Script run cho framework khác**: Cypress, WebdriverIO/Selenium, pytest, Robot Framework | image chính thức của từng tool + reporter JUnit | B | S–M mỗi framework | Đường sandbox đã có; mỗi image là một bề mặt cần cập nhật bản vá |
| 2 | **Import thêm định dạng**: Allure results, Cucumber JSON, TRX (.NET), TestNG | parser Go trong `ingest` | C | S mỗi định dạng | Thấp; nhận dữ liệu, không chạy gì |
| 3 | **API test không cần code**: bước `request` (method, header, body) + `expect_status` / `expect_json` | request API của Playwright (đã dùng cho load test) | A | M | SSRF: phải đi qua proxy guard như load test; secret trong header phải để ở tài khoản test, không nằm trong case |
| 4 | **API test từ bộ có sẵn**: Postman collection chạy bằng Newman, file Hurl | `postman/newman`, `ghcr.io/orange-opensource/hurl` | B | S–M | Như #1 |
| 5 | **Visual regression**: so ảnh với ảnh chuẩn, vùng bỏ qua, người duyệt ảnh chuẩn mới | pixelmatch (hoặc `toHaveScreenshot` cho script run) | A | L | Cần lưu và duyệt ảnh chuẩn theo variant, có giao diện so ảnh; ảnh hay lệch do font/anti-alias → dễ ra kết quả flaky |
| 6 | **Lighthouse audit**: performance, SEO, best practices, PWA | `lighthouse` (npm) trên Chromium của checker | A | M | Chỉ có trên Chromium; mỗi lần chạy nặng (10–30 s), cần trần riêng |
| 7 | **Quét bảo mật chủ động (DAST)** | OWASP ZAP baseline/full scan, hoặc Nuclei | B | M | Gửi request tấn công → bắt buộc chứng minh sở hữu như load test, kiểm lại trước mỗi lần chạy; ghi rõ không thay pentest |
| 8 | **Contract / fuzz theo OpenAPI** | Schemathesis | B | M | Như #7 (sinh nhiều request bất thường); cần file OpenAPI của team |
| 9 | **Kiểm tra email trong luồng** (đăng ký, quên mật khẩu) | hộp thư test kiểu Mailpit gắn vào bước | A | M | Cần hộp thư riêng mỗi project; không đọc mail thật |
| 10 | **App mobile native** | Appium + thiết bị thật hoặc emulator | ngoài 3 chỗ trên | L+ | Cần device farm hoặc local agent (P3 trong §4.1); không hợp cho máy chủ hiện tại |
| 11 | **Recovery / chaos thật** | Toxiproxy, Chaos Mesh | ngoài 3 chỗ trên | L+ | Phải có quyền vào hạ tầng của team; tiếp tục ghi tay như hiện nay |
| 12 | **Usability** | — | — | — | Không tự động được có nghĩa; giữ dạng test thủ công |

## 3. Đề xuất thứ tự

Nếu có slot ngoài AI Engine (QĐ-20), nên làm từ rẻ và ít rủi ro trước:

1. **#2 Import định dạng** và **#1 framework khác trong sandbox.** Rẻ, dùng lại đường JUnit có sẵn, mở cho team không dùng Playwright.
2. **#3 API test không cần code.** Hợp với Auto test hiện tại; dùng lại proxy guard của load test.
3. **#6 Lighthouse.** Bổ sung cho `check_performance`, nhưng chỉ khi có người dùng hỏi tới; số liệu Core Web Vitals đã có.
4. **#7 DAST** và **#8 Schemathesis** chỉ làm sau khi chứng minh sở hữu được dùng thật ổn định, vì đây là gửi request tấn công.
5. **#5 Visual regression** giữ ở P5: tốn nhất (ảnh chuẩn, duyệt, flaky) và §4.1 đã ràng buộc.
6. **#10, #11** để khi có local agent hoặc hợp đồng cụ thể.

## 4. Kiểm chứng tối thiểu cho mỗi loại mới

Theo cách đã làm với QĐ-19:

- Unit test với fixture tốt và xấu, giống `checker/test/inspect.test.mjs`.
- Với chỗ cắm B: thêm vào `sandbox/test/e2e.sh`. Phải chứng minh job không ra được mạng ngoài site của environment, chạy uid 10001 và rootfs chỉ đọc, quá giờ bị dừng, không để lại container nào.
- Với loại gửi request bất thường (#7, #8): test rằng thiếu chứng minh sở hữu thì không gửi gì.
- Kết quả phải hiện thành test run bình thường để triage, flaky và lịch sử dùng được như mọi test khác.
