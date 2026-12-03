import { afterEach, expect, it, vi } from "vitest";
import { effectScope, nextTick } from "vue";

const reports = {
  result: vi.fn(),
  investigations: vi.fn(),
  startInvestigation: vi.fn(),
  decideHypothesis: vi.fn(),
  triage: vi.fn(),
  artifactContentUrl: vi.fn(),
  traceViewerUrl: vi.fn(),
};
vi.mock("vue-router", () => ({
  useRoute: () => ({ params: { project: "p1", result: "r1" } }),
}));
vi.mock("../src/app/providers/services", () => ({
  useServices: () => ({ reports }),
}));
const { useResultDetail } = await import(
  "../src/features/reports/useResultDetail"
);

const detail = { result: { finalStatus: "passed" }, events: [] };
const inv = (status: string) => [{ id: "i1", status }];
const flush = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve();
  await nextTick();
};

afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
});

it("re-reads a pending investigation until the worker settles it", async () => {
  vi.useFakeTimers();
  reports.result.mockResolvedValue(detail);
  reports.startInvestigation.mockResolvedValue(undefined);
  reports.investigations
    .mockResolvedValueOnce([]) // page load
    .mockResolvedValueOnce(inv("queued")) // after Investigate
    .mockResolvedValueOnce(inv("investigating"))
    .mockResolvedValueOnce(inv("done"));
  const scope = effectScope();
  const state = scope.run(() => useResultDetail())!;
  await flush();
  expect(state.investigations.value).toEqual([]);

  await state.investigate();
  expect(state.investigations.value[0]?.status).toBe("queued");

  await vi.advanceTimersByTimeAsync(3000);
  expect(state.investigations.value[0]?.status).toBe("investigating");
  await vi.advanceTimersByTimeAsync(3000);
  expect(state.investigations.value[0]?.status).toBe("done");

  // Settled: no more reads.
  await vi.advanceTimersByTimeAsync(10000);
  expect(reports.investigations).toHaveBeenCalledTimes(4);
  scope.stop();
});

it("stops polling when the page goes away", async () => {
  vi.useFakeTimers();
  reports.result.mockResolvedValue(detail);
  reports.investigations.mockResolvedValue(inv("queued"));
  const scope = effectScope();
  scope.run(() => useResultDetail());
  await flush();
  const calls = reports.investigations.mock.calls.length;
  scope.stop();
  await vi.advanceTimersByTimeAsync(10000);
  expect(reports.investigations).toHaveBeenCalledTimes(calls);
});
