# bench — đo các loại test trên site có lỗi biết trước

Kế hoạch và định nghĩa metric: [`docs/test-benchmark-plan.md`](../docs/test-benchmark-plan.md).
Hiện có **B01 (URL check)**.

| File | Việc |
|---|---|
| `site/server.mjs` | Site bench, không dependency. Mỗi trang có 2 bản: `/d/<trang>` bật lỗi, `/c/<trang>` sạch |
| `site/defects.jsonl` | Mỗi lỗi cài một dòng: trang, nhóm, `rules` (finding nào chứng tỏ đã bắt được), `explains` (finding phụ do cùng lỗi gây ra) |
| `site/server.test.mjs` | Mỗi lỗi bật ở `/d/` và tắt ở `/c/`, trang sạch không có link hỏng |
| `score.mjs` | Chấm: recall, precision, báo sai trên bản sạch, flip rate, thời gian p50/p95 |
| `direct.mjs` | B01 trên chính code checker (`runCheck`), site chạy ở 127.0.0.1, policy giống test của checker. Không cần ATP, không đổi cấu hình server nào |
| `run.mjs` | B01 qua API của một ATP đang chạy: có tính cả hàng đợi và worker |

## Chạy

Test site bench (chỉ cần Node):

```bash
node --test bench/site/server.test.mjs
```

B01 trực tiếp trong image có sẵn Playwright và 3 trình duyệt:

```bash
docker run --rm --user root -e BENCH_REPEAT=3 -e BENCH_OUT=/out \
  -v "$PWD/checker:/src/checker:ro" -v "$PWD/bench:/src/bench:ro" -v "$PWD/bench/results:/out" \
  --entrypoint sh atp/sandbox-playwright:local -c \
  'mkdir /w && cp -r /src/checker /src/bench /w/ && cd /w/checker && npm ci --silent && cd /w && node bench/direct.mjs'
```

B01 qua API: site bench phải nằm trên mạng mà checker tới được (`atp_checknet`), và server phải bật
`URLCHECK_ALLOW_PRIVATE=on`. Chỉ làm việc này trên một server dành cho bench, **không** làm trên server
người dùng đang dùng, vì cờ đó cho phép URL check mở mọi địa chỉ private:

```bash
ATP_UI=https://localhost:8443 ATP_EMAIL=… ATP_PASSWORD=… ATP_PROJECT=<uuid> \
BENCH_SITE=http://atp-bench-site:8080 node bench/run.mjs
```

Kết quả ghi vào `bench/results/B01-<direct|api>-<thời điểm>.json` và `.md`. Thư mục này không commit.

## Quy tắc

- Site bench không phải site thật. Điểm trên nó chỉ dùng để so các phiên bản ATP với nhau và với công cụ gốc.
- Lỗi bị bỏ sót thì trước hết kiểm tra **site bench có cài đúng không**, sau đó mới kết luận checker sai. Lần chạy đầu (`docs/test-benchmark-plan.md` §8) có 3 lỗi cài sai và 1 lỗi thật của checker.
- Check `https` không được chấm, vì site bench chạy HTTP thường.
