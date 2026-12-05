import { computed, onScopeDispose, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { useServices } from "../../app/providers/services";
import { useResource } from "../../core/state/useResource";
import type { Investigation, ResultDetail } from "./reportsRepository";

const triageTypes = new Set([
  "HYPOTHESIS_ACCEPTED",
  "HYPOTHESIS_REJECTED",
  "MARKED_FLAKY",
  "MARKED_KNOWN_ISSUE",
  "ASSIGNED",
  "RESOLVED",
]);
const POLL_MS = 3000;
export function useResultDetail() {
  const route = useRoute();
  const { reports } = useServices();
  const project = computed(() => String(route.params.project));
  const resultId = computed(() => String(route.params.result));
  const resource = useResource<ResultDetail>();
  const actionBusy = ref(false),
    actionError = ref<unknown>(null);
  const investigations = ref<Investigation[]>([]),
    investigationBusy = ref(false),
    investigationError = ref<unknown>(null);
  const seen = ref(false);
  let disposed = false;
  // The worker runs an investigation after the request returns, so while the
  // latest one is still pending the list is re-read until it settles.
  const pending = new Set(["queued", "collecting", "investigating"]);
  let pollTimer: ReturnType<typeof setTimeout> | undefined;
  let pollAbort: AbortController | undefined;
  function stopPolling() {
    clearTimeout(pollTimer);
    pollTimer = undefined;
    pollAbort?.abort();
    pollAbort = undefined;
  }
  function schedulePoll() {
    stopPolling();
    if (disposed || !pending.has(investigations.value[0]?.status ?? "")) return;
    const [p, r] = [project.value, resultId.value];
    pollTimer = setTimeout(async () => {
      pollAbort = new AbortController();
      try {
        const items = await reports.investigations(p, r, pollAbort.signal);
        if (disposed || p !== project.value || r !== resultId.value) return;
        investigations.value = items;
      } catch {
        // A failed poll is retried on the next tick; the page keeps its data.
        if (disposed) return;
      }
      schedulePoll();
    }, POLL_MS);
  }
  function refresh() {
    return resource
      .load(async (signal) => {
        const [detail, items] = await Promise.all([
          reports.result(project.value, resultId.value, signal),
          reports.investigations(project.value, resultId.value, signal),
        ]);
        investigations.value = items;
        return detail;
      })
      .finally(schedulePoll);
  }
  async function investigate() {
    if (investigationBusy.value || disposed) return;
    investigationBusy.value = true;
    investigationError.value = null;
    try {
      await reports.startInvestigation(
        project.value,
        resultId.value,
        new AbortController().signal,
      );
      await refresh();
    } catch (error) {
      investigationError.value = error;
    } finally {
      if (!disposed) investigationBusy.value = false;
    }
  }
  async function decide(decision: "accept" | "reject") {
    const h = investigations.value[0]?.hypothesis;
    if (!h || investigationBusy.value) return;
    investigationBusy.value = true;
    investigationError.value = null;
    try {
      await reports.decideHypothesis(
        project.value,
        resultId.value,
        h.id,
        decision,
        new AbortController().signal,
      );
      await refresh();
    } catch (error) {
      investigationError.value = error;
    } finally {
      if (!disposed) investigationBusy.value = false;
    }
  }
  async function emit(type: string) {
    if (!triageTypes.has(type) && type !== "FAILURE_SEEN") return;
    if (actionBusy.value || disposed) return;
    actionBusy.value = true;
    actionError.value = null;
    try {
      await reports.triage(
        project.value,
        resultId.value,
        type,
        new AbortController().signal,
      );
      if (type === "FAILURE_SEEN") seen.value = true;
      await refresh();
    } catch (error) {
      actionError.value = error;
    } finally {
      if (!disposed) actionBusy.value = false;
    }
  }
  // A person records the cause they found, with no AI or rule hypothesis
  // behind it (HYPOTHESIS_ACCEPTED + category).
  async function recordCause(category: string, note: string) {
    if (!category || actionBusy.value || disposed) return;
    actionBusy.value = true;
    actionError.value = null;
    try {
      await reports.triage(
        project.value,
        resultId.value,
        "HYPOTHESIS_ACCEPTED",
        new AbortController().signal,
        { category, note },
      );
      await refresh();
    } catch (error) {
      actionError.value = error;
    } finally {
      if (!disposed) actionBusy.value = false;
    }
  }
  watch(
    () => [project.value, resultId.value],
    async () => {
      await refresh();
      if (
        !disposed &&
        !seen.value &&
        resource.data.value &&
        ["failed", "timed_out", "interrupted", "flaky_pass"].includes(
          resource.data.value.result.finalStatus,
        )
      )
        await emit("FAILURE_SEEN");
    },
    { immediate: true },
  );
  onScopeDispose(() => {
    disposed = true;
    stopPolling();
  });
  // Same-origin URL for an artifact's bytes — the repository owns the path.
  const artifactUrl = (artifactId: string) =>
    reports.artifactContentUrl(project.value, artifactId);
  const traceUrl = (artifactId: string) =>
    reports.traceViewerUrl(window.location.origin, project.value, artifactId);
  return {
    ...resource,
    project,
    resultId,
    actionBusy,
    actionError,
    refresh,
    emit,
    recordCause,
    artifactUrl,
    traceUrl,
    investigations,
    investigationBusy,
    investigationError,
    investigate,
    decide,
  };
}
