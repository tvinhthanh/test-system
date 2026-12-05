# Ảnh màn hình cho hướng dẫn sử dụng (HDSD)

Bộ ảnh chụp từ app thật (dashboard Vue + API Go, không mock) trên demo self-host,
ngày 24-11-2026, bản `main` + nhánh `fix/investigation-reuse-and-paint-wait`.
Dùng làm nguyên liệu cho tài liệu hướng dẫn sử dụng; chưa phải tài liệu hoàn chỉnh.

- Kích thước: desktop 1440 px rộng, chụp hết chiều cao trang; điện thoại 390 px.
- Dữ liệu là dữ liệu demo/test (tên test như `fails_…`, `com/acme/…`, email `@example.com`).
  Khi làm HDSD chính thức nên chụp lại trên một project có dữ liệu đặt tên đẹp.
- `images/index.json`: danh sách máy đọc được (file, màn hình, vai trò, đường dẫn).

## Chụp lại

Chạy từ `frontend/` (cần `npm ci` và Chrome trên máy). Mật khẩu chỉ đọc từ biến môi
trường, không ghi ra file:

```bash
ATP_UI=https://localhost:8443 \
ATP_EMAIL=<maintainer> ATP_PASSWORD=<…> \
ATP_TEAM_EMAIL=<workspace admin> ATP_TEAM_PASSWORD=<…> \
ATP_OWNER_EMAIL=<org owner> ATP_OWNER_PASSWORD=<…> ATP_OWNER_TOTP=<base32 secret> \
ATP_MAILPIT=http://127.0.0.1:8025 \
ATP_GUIDE_OUT=../docs/hdsd/images \
node scripts/guide-screenshots.mjs
```

Script báo lỗi (exit 1) nếu một màn hiện thông báo lỗi, có lỗi console hoặc API trả lỗi
ngoài dự kiến. Trang chi tiết được mở bằng link đầu tiên của trang danh sách; trang nào
chưa có dữ liệu thì bỏ qua và in ra. Với `ATP_MAILPIT`, script xin link đặt lại mật khẩu
và gửi một lời mời tới email test rồi chụp màn mở link — không đổi mật khẩu ai, lời mời
bị thu hồi ngay sau đó. Ảnh form đăng ký cần server bật `SIGNUP=on` lúc chụp.

## Danh sách ảnh

### 1. Đăng nhập và tài khoản

| Ảnh | Vai trò | Nội dung |
|---|---|---|
| [05-sign-in](images/05-sign-in.png) | chưa đăng nhập | Màn đăng nhập (email + mật khẩu, đăng nhập Google/GitHub nếu bật) |
| [47-sign-in-code](images/47-sign-in-code.png) | owner tổ chức | Bước nhập mã 6 số từ app xác thực (MFA) |
| [01-forgot-password](images/01-forgot-password.png) | chưa đăng nhập | Quên mật khẩu: nhập email để nhận link đặt lại |
| [02-forgot-password-sent](images/02-forgot-password-sent.png) | chưa đăng nhập | Đã gửi link (luôn báo như nhau, không lộ email có tồn tại hay không) |
| [03-reset-password](images/03-reset-password.png) | chưa đăng nhập | Mở link trong mail: chọn mật khẩu mới |
| [04-sign-up](images/04-sign-up.png) | chưa đăng nhập | Đăng ký (khi server bật `SIGNUP`): xin vào một project/workspace/tổ chức, admin duyệt. Khi tắt, trang báo "Sign-up is not open here" |
| [46-accept-invitation](images/46-accept-invitation.png) | chưa đăng nhập | Mở link mời trong mail: đặt mật khẩu, tạo tài khoản và vào project |
| [40-account-security](images/40-account-security.png) | maintainer | Bảo mật tài khoản: đổi mật khẩu, bật MFA |

### 2. Trang chủ và tổng quan project

| Ảnh | Vai trò | Nội dung |
|---|---|---|
| [06-home](images/06-home.png) | maintainer | Trang đầu sau khi đăng nhập: danh sách project |
| [07-overview](images/07-overview.png) | maintainer | Tổng quan: thời gian tìm nguyên nhân, độ phủ triage, loại lỗi theo tuần |
| [08-guide](images/08-guide.png) | maintainer | "How to test": hướng dẫn bắt đầu trong app |
| [37-roi](images/37-roi.png) | maintainer | ROI của tự động hoá |

### 3. Kết quả test tự động (CI)

| Ảnh | Vai trò | Nội dung |
|---|---|---|
| [09-runs](images/09-runs.png) | maintainer | Danh sách run, lọc theo trạng thái/môi trường, nút Import JUnit |
| [10-run-detail](images/10-run-detail.png) | maintainer | Một run: các test và kết quả |
| [11-result-detail](images/11-result-detail.png) | maintainer | Một lỗi: các lần chạy, thông báo lỗi, triage (flaky / known issue / resolve), ghi nguyên nhân, điều tra (AI hoặc luật), lịch sử triage |
| [12-tests](images/12-tests.png) | maintainer | Test intelligence: danh sách test |
| [13-test-history](images/13-test-history.png) | maintainer | Lịch sử một test qua các run |
| [14-flaky](images/14-flaky.png) | maintainer | Test flaky |
| [15-review](images/15-review.png) | maintainer | Hàng chờ review: test có thể đã đổi tên, người quyết gộp lịch sử hay giữ riêng (demo đang trống) |
| [38-tokens](images/38-tokens.png) | maintainer | Token CI để reporter gửi kết quả |

### 4. Quản lý test (thủ công)

| Ảnh | Vai trò | Nội dung |
|---|---|---|
| [16-requirements](images/16-requirements.png) | maintainer | Requirement và độ phủ |
| [17-cases](images/17-cases.png) | maintainer | Danh sách test case, lọc, thao tác hàng loạt, CSV |
| [18-case-detail](images/18-case-detail.png) | maintainer | Một test case: bước, kết quả mong đợi, lịch sử |
| [19-plans](images/19-plans.png) | maintainer | Test plan |
| [20-plan-detail](images/20-plan-detail.png) | maintainer | Một plan: case, phân công |
| [21-plan-run](images/21-plan-run.png) | maintainer | Chạy plan: ghi kết quả từng case, bug, bằng chứng |
| [22-start](images/22-start.png) | maintainer | "Start testing": chọn loại test (10 loại) |
| [23-specialized-results](images/23-specialized-results.png) | maintainer | Kết quả chuyên biệt: hiệu năng, bảo mật, accessibility… |
| [24-releases](images/24-releases.png) | maintainer | Danh sách release |
| [25-release-detail](images/25-release-detail.png) | maintainer | Một release: cổng phát hành (gate) và quyết định |

### 5. Kiểm tra tự động không cần viết code

| Ảnh | Vai trò | Nội dung |
|---|---|---|
| [26-url-checks](images/26-url-checks.png) | maintainer | URL check: nhập địa chỉ để kiểm tra |
| [27-url-check-detail](images/27-url-check-detail.png) | maintainer | Kết quả một URL check: tải trang, HTTPS, lỗi JS, link, accessibility, tốc độ, ảnh desktop + điện thoại |
| [28-auto-test](images/28-auto-test.png) | maintainer | Auto test – tab Cases: môi trường, tài khoản test, case theo bước |
| [29-auto-test-runs](images/29-auto-test-runs.png) | maintainer | Auto test – tab Runs |
| [30-auto-run-detail](images/30-auto-run-detail.png) | maintainer | Một lượt auto test: từng biến thể trình duyệt/thiết bị, từng bước, ảnh chụp |
| [31-auto-test-scan](images/31-auto-test-scan.png) | maintainer | Auto test – tab Site scan |
| [32-auto-scan-detail](images/32-auto-scan-detail.png) | maintainer | Một lượt quét site: các trang tìm được và kết quả |
| [33-load-runs](images/33-load-runs.png) | maintainer | Load test: danh sách lượt chạy tải |
| [34-load-run-detail](images/34-load-run-detail.png) | maintainer | Một load test: số request, lỗi, p50–p99, biểu đồ theo giây, mã HTTP; chỉ chạy được khi đã chứng minh sở hữu host |
| [35-script-runs](images/35-script-runs.png) | maintainer | Chạy script: danh sách (Playwright hoặc k6 của team, chạy trong sandbox) |
| [36-script-run-detail](images/36-script-run-detail.png) | maintainer | Một script run: số test, số lỗi, mã thoát, log cuối, link sang test run |

### 6. Thành viên, workspace và tổ chức

| Ảnh | Vai trò | Nội dung |
|---|---|---|
| [39-members](images/39-members.png) | maintainer | Thành viên project và vai trò |
| [45-members-invited](images/45-members-invited.png) | workspace admin | Thành viên project khi có lời mời đang mở |
| [43-team](images/43-team.png) | workspace admin | Team: tổ chức và workspace của mình |
| [44-workspace](images/44-workspace.png) | workspace admin | Một workspace: project và thành viên |
| [48-owner-team](images/48-owner-team.png) | owner tổ chức | Team nhìn từ owner |
| [49-organization](images/49-organization.png) | owner tổ chức | Một tổ chức: thành viên, yêu cầu tham gia |
| [50-organization-ai](images/50-organization-ai.png) | owner tổ chức | Cài đặt AI: nhà cung cấp, model, khoá API |
| [51-organization-usage](images/51-organization-usage.png) | owner tổ chức | Mức sử dụng của tổ chức |

### 7. Trên điện thoại

| Ảnh | Vai trò | Nội dung |
|---|---|---|
| [41-phone-overview](images/41-phone-overview.png) | maintainer | Tổng quan trên màn 390 px |
| [42-phone-runs](images/42-phone-runs.png) | maintainer | Danh sách run trên màn 390 px (bảng cuộn ngang) |

## Ghi chú

- Bộ ảnh E2E khác (theo luồng, nhiều kích thước màn hình) do `scripts/live-*.mjs` tạo ra
  nằm ở `frontend/test-results/` (không commit).
- Load test và script run cần server bật `SANDBOX=on` (thêm `DOCKER_GID`). Load test chỉ
  chạy được vào host đã chứng minh sở hữu; ảnh mẫu là 2 người dùng ảo trong 10 giây vào
  `/healthz` của chính server demo. Script run mẫu là 3 test Playwright trên TodoMVC demo
  (1 test cố ý sai).
