import { flushPromises, mount } from "@vue/test-utils";
import { expect, it } from "vitest";
import { servicesKey } from "../src/app/providers/services";
import GeneratePanel from "../src/features/autotest/GeneratePanel.vue";
import type { AutoDraft } from "../src/features/autotest/autotestRepository";
import type { AutoStep } from "../src/features/autotest/steps";

// AI drafts the server tried once on the site: one that did not pass comes
// unticked with the step and what went wrong, and the cases the model wrote
// that could not be offered are listed with the reason — so fewer drafts
// than asked for is explained. Asking to try is sent with the request.
const check: AutoStep = { do: "expect_title", by: "", role: "", name: "", value: "Chat", say: "", expected: "" };
const done = (over: Partial<AutoDraft>): AutoDraft => ({
  id: "d1",
  environmentId: "e1",
  target: "/",
  account: "",
  inputs: {},
  context: "",
  count: 3,
  testType: "functional",
  status: "done",
  drafts: [],
  rejected: [],
  try: false,
  pageRead: true,
  model: "m",
  keySource: "server",
  error: "",
  requestedBy: "tia@example.com",
  createdAt: "2026-12-05T00:00:00Z",
  finishedAt: "2026-12-05T00:01:00Z",
  ...over,
});

function panel(answer: AutoDraft, sent: unknown[]) {
  const autotest = {
    createDraft: async (_p: string, input: unknown) => {
      sent.push(input);
      return answer;
    },
  };
  return mount(GeneratePanel, {
    props: { project: "p1", environmentId: "e1", base: "https://site.test/", accounts: [], model: "m", keySource: "server" },
    global: { provide: { [servicesKey as symbol]: { autotest } } },
  });
}

it("unticks a tried draft that did not pass and lists what was rejected", async () => {
  const sent: unknown[] = [];
  const w = panel(
    done({
      try: true,
      drafts: [
        { title: "Title shows", priority: "p2", why: "", steps: [check], trial: { status: "passed", step: 0, error: "" } },
        {
          title: "Welcome text",
          priority: "p1",
          why: "",
          steps: [check],
          trial: { status: "failed", step: 1, error: "the text “Welcome back” is not on the page" },
        },
      ],
      rejected: [{ title: "Load the page", reason: 'step 1 (click): there is no button "Load the page" on the page' }],
    }),
    sent,
  );
  await w.find("#gen-try").setValue(true);
  await w.find("form").trigger("submit");
  await flushPromises();

  expect(sent).toEqual([expect.objectContaining({ try: true })]);
  const boxes = w.findAll<HTMLInputElement>(".draft-case input[type=checkbox]");
  expect(boxes.map((b) => b.element.checked)).toEqual([true, false]);
  expect(w.findAll(".draft-trial").map((b) => b.text())).toEqual(["Tried: passed", "Tried: failed"]);
  expect(w.text()).toContain("Step 1: the text “Welcome back” is not on the page");
  expect(w.find(".draft-rejected").text()).toContain('Load the page — step 1 (click): there is no button "Load the page" on the page');
  expect(w.text()).toContain("Keep 1 case");
});

it("does not try unless asked, and shows untried drafts all ticked", async () => {
  const sent: unknown[] = [];
  const w = panel(done({ drafts: [{ title: "Title shows", priority: "p2", why: "", steps: [check] }] }), sent);
  await w.find("form").trigger("submit");
  await flushPromises();
  expect(sent).toEqual([expect.objectContaining({ try: false })]);
  expect(w.findAll(".draft-trial")).toHaveLength(0);
  expect(w.find(".draft-rejected").exists()).toBe(false);
  expect(w.find<HTMLInputElement>(".draft-case input[type=checkbox]").element.checked).toBe(true);
});

it("says what a try changed in a draft", async () => {
  const sent: unknown[] = [];
  const note = 'Step 3 now looks for "Invalid email or password" (it looked for "invalid login"), as the page showed after the steps: the error under the form.';
  const w = panel(
    done({
      try: true,
      drafts: [{ title: "Wrong password", priority: "p1", why: "", steps: [check], trial: { status: "passed", step: 0, error: "", note } }],
    }),
    sent,
  );
  await w.find("#gen-try").setValue(true);
  await w.find("form").trigger("submit");
  await flushPromises();
  expect(w.find(".draft-trial-note").text()).toBe(note);
  expect(w.find<HTMLInputElement>(".draft-case input[type=checkbox]").element.checked).toBe(true);
});

// With a local model the tries take many minutes: the drafts are shown as
// soon as the server has written them, with how many are tried so far, and
// can be edited and kept once every try has ended.
it("shows the drafts while they are still being tried", async () => {
  const sent: unknown[] = [];
  const w = panel(
    done({
      status: "trying",
      try: true,
      finishedAt: null,
      drafts: [
        { title: "Title shows", priority: "p2", why: "", steps: [check], trial: { status: "passed", step: 0, error: "" } },
        { title: "Welcome text", priority: "p1", why: "", steps: [check] },
      ],
    }),
    sent,
  );
  await w.find("#gen-try").setValue(true);
  await w.find("form").trigger("submit");
  await flushPromises();
  expect(w.findAll(".draft-case").map((c) => c.find(".font-medium").text())).toEqual(["Title shows", "Welcome text"]);
  expect(w.find(".draft-trial").text()).toBe("Tried: passed");
  expect(w.find(".draft-trial-pending").text()).toBe("Trying…");
  expect(w.find(".draft-trying").text()).toContain("1 of 2 tried");
  expect(w.text()).not.toContain("Keep");
  expect(w.findAll("button").some((b) => b.text().includes("Edit"))).toBe(false);
  expect(w.find<HTMLButtonElement>("button[type=submit]").element.disabled).toBe(true);
  w.unmount();
});
