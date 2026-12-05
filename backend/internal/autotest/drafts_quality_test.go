package autotest

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// What a small model wrote for a real log-in page (llama3.2:3b, pilot): the
// step's description in the element's place. Keeping what was left of such
// a case kept a title that no longer matched its steps, so a case that lost
// a step is rejected, with the reason, instead of shown cut short.
func TestParseDraftsRejectsCasesThatLostAStep(t *testing.T) {
	raw := json.RawMessage(`{"cases":[
	 {"title":"Check full page load for valid input","priority":"p1","why":"","steps":[
	  {"do":"click","by":"","role":"","name":"Load the log in page","value":"","say":"","expected":""},
	  {"do":"check_accessibility","by":"","role":"","name":"","value":"","say":"","expected":""}]},
	 {"title":"Send a message","priority":"p0","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"hi","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]}
	]}`)
	drafts, rejected, err := parseDrafts(raw, 5, nil, false, chatTree, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 1 || drafts[0].Title != "Send a message" {
		t.Fatalf("kept %+v, want only the case whose steps all run", drafts)
	}
	if len(rejected) != 1 || rejected[0].Title != "Check full page load for valid input" || !strings.Contains(rejected[0].Reason, "step 1") {
		t.Fatalf("rejected %+v, want the cut case with the step that was wrong", rejected)
	}
}

// An element the model made up is not on the page it read. Steps until the
// first one that can change the page are checked against that page; later
// steps may use what appears after it (a dialog, the next page).
func TestParseDraftsRejectsElementsNotOnThePage(t *testing.T) {
	raw := json.RawMessage(`{"cases":[
	 {"title":"Invented button","priority":"p1","why":"","steps":[
	  {"do":"click","by":"role","role":"button","name":"Load the page","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"Chat","say":"","expected":""}]},
	 {"title":"Invented field","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"label","role":"","name":"Subject","value":"x","say":"","expected":""},
	  {"do":"expect_value","by":"label","role":"","name":"Subject","value":"x","say":"","expected":""}]},
	 {"title":"Dialog after a click","priority":"p1","why":"","steps":[
	  {"do":"click","by":"role","role":"button","name":"gửi","value":"","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Xem lại","value":"","say":"","expected":""},
	  {"do":"expect_visible","by":"role","role":"dialog","name":"Xem lại","value":"","say":"","expected":""}]},
	 {"title":"Nothing to check against","priority":"p1","why":"","steps":[
	  {"do":"click","by":"css","role":"","name":"#send","value":"","say":"","expected":""},
	  {"do":"expect_title","by":"","role":"","name":"","value":"Chat","say":"","expected":""}]}
	]}`)
	drafts, rejected, err := parseDrafts(raw, 5, nil, false, chatTree, "")
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, d := range drafts {
		kept = append(kept, d.Title)
	}
	if strings.Join(kept, "|") != "Dialog after a click|Nothing to check against" {
		t.Fatalf("kept %q", kept)
	}
	if len(rejected) != 2 || !strings.Contains(rejected[0].Reason, `button "Load the page"`) || !strings.Contains(rejected[1].Reason, `"Subject"`) {
		t.Fatalf("rejected %+v", rejected)
	}
	// Without a page read there is nothing to check against: the case stays.
	if drafts, _, _ := parseDrafts(raw, 5, nil, false, "", ""); len(drafts) != 4 {
		t.Fatalf("no page read: kept %d, want 4", len(drafts))
	}
	// Nor when the checker cut a long tree short: the rest of the page was
	// not read.
	if drafts, _, _ := parseDrafts(raw, 5, nil, false, chatTree+"\n… (cut)", ""); len(drafts) != 4 {
		t.Fatalf("a cut tree: kept %d, want 4", len(drafts))
	}
}

// The model gets one more turn with the reasons its cases were rejected,
// and what it fixes is kept.
func TestDraftAsksTheModelToFixRejectedCases(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.model.drafts = []string{
		`{"cases":[
		 {"title":"Send","priority":"p0","why":"","steps":[
		  {"do":"click","by":"role","role":"button","name":"Send now","value":"","say":"","expected":""},
		  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
		 {"title":"Title","priority":"p2","why":"","steps":[
		  {"do":"expect_title","by":"","role":"","name":"","value":"Chat","say":"","expected":""}]}
		]}`,
		`{"cases":[
		 {"title":"Send","priority":"p0","why":"","steps":[
		  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"hi","say":"","expected":""},
		  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
		  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]}
		]}`,
	}
	d, err := f.svc.RequestDraft(ctx, NewDraft{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Target: "/chat", Count: 3, Actor: "tia"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.DraftWorker(1).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	d, err = f.svc.Draft(ctx, f.project, d.ID)
	if err != nil || d.Status != StatusDone {
		t.Fatalf("draft: %+v %v", d, err)
	}
	var calls []string
	for _, c := range f.model.calls {
		if c.System == draftSystem {
			calls = append(calls, c.User)
		}
	}
	if len(calls) != 2 || !strings.Contains(calls[1], `button "Send now"`) || !strings.Contains(calls[1], "Title") {
		t.Fatalf("want a second call that names the rejected case and why; calls: %d %q", len(calls), calls)
	}
	var titles []string
	for _, x := range d.Drafts {
		titles = append(titles, x.Title)
	}
	if strings.Join(titles, "|") != "Title|Send" || len(d.Drafts[1].Steps) != 3 || len(d.Rejected) != 0 {
		t.Fatalf("drafts %q rejected %+v", titles, d.Rejected)
	}
	if d.InputTokens != 200 {
		t.Errorf("tokens of both calls: %d", d.InputTokens)
	}
}

// What the model could not fix is listed with its reason, so the tester
// sees why fewer cases came back than asked for.
func TestDraftListsWhatStayedRejected(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	bad := `{"cases":[{"title":"Only goes","priority":"p1","why":"","steps":[
	  {"do":"goto","by":"","role":"","name":"","value":"/inbox","say":"","expected":""}]}]}`
	f.model.drafts = []string{bad, bad}
	d, err := f.svc.RequestDraft(ctx, NewDraft{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Target: "/chat", Count: 2, Actor: "tia"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.DraftWorker(1).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	d, err = f.svc.Draft(ctx, f.project, d.ID)
	if err != nil || d.Status != StatusDone || len(d.Drafts) != 0 {
		t.Fatalf("draft: %+v %v", d, err)
	}
	if len(d.Rejected) != 1 || d.Rejected[0].Title != "Only goes" || !strings.Contains(d.Rejected[0].Reason, "checks nothing") {
		t.Fatalf("rejected: %+v", d.Rejected)
	}
}

// Asked to, the worker runs each draft once on the site and says how it
// went, so the tester sees which drafts work before keeping them.
func TestDraftTriesEachDraftWhenAsked(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	answer := `{"cases":[
	 {"title":"Send","priority":"p0","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"hi","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Wrong expectation","priority":"p1","why":"","steps":[
	  {"do":"expect_text","by":"","role":"","name":"","value":"Welcome back","say":"","expected":""}]}
	]}`
	f.model.drafts = []string{answer, answer}
	tried, err := f.svc.RequestDraft(ctx, NewDraft{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Target: "/chat", Count: 2, Try: true, Actor: "tia"})
	if err != nil || !tried.Try {
		t.Fatalf("request: %+v %v", tried, err)
	}
	plain, err := f.svc.RequestDraft(ctx, NewDraft{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Target: "/chat", Count: 2, Actor: "tia"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.DraftWorker(1).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	tried, _ = f.svc.Draft(ctx, f.project, tried.ID)
	if len(tried.Drafts) != 2 || tried.Drafts[0].Trial == nil || tried.Drafts[1].Trial == nil {
		t.Fatalf("tried: %+v", tried.Drafts)
	}
	if got := tried.Drafts[0].Trial; got.Status != CasePassed {
		t.Errorf("a draft that works: %+v", got)
	}
	if got := tried.Drafts[1].Trial; got.Status != CaseFailed || got.Step != 1 || !strings.Contains(got.Error, "Welcome back") {
		t.Errorf("a draft whose check does not hold: %+v", got)
	}
	plain, _ = f.svc.Draft(ctx, f.project, plain.ID)
	if plain.Try || len(plain.Drafts) != 2 || plain.Drafts[0].Trial != nil {
		t.Errorf("not asked to try: %+v", plain)
	}
}

// qwen2.5:7b on a sign-in page with no inputs and no account (pilot) made up
// {{invalid_email}} and {{password}}, and every case was rejected for it. The
// prompt says which variables exist, that any other value is written out,
// and that a case needing the account's password needs a test account.
func TestDraftPromptNamesTheVariablesThatExist(t *testing.T) {
	none := draftPrompt(DraftRequest{Target: "/sign-in", Count: 5}, nil)
	for _, want := range []string{"Variables: {{random}}, {{timestamp}} only", "write every other value out", "no test account"} {
		if !strings.Contains(none, want) {
			t.Errorf("no inputs, no account: prompt lacks %q:\n%s", want, none)
		}
	}
	if strings.Contains(none, "{{password}}") {
		t.Errorf("offers {{password}} without an account:\n%s", none)
	}
	with := draftPrompt(DraftRequest{Target: "/inbox", Count: 3, Account: "tia", Inputs: map[string]string{"recipient": "bob"}}, nil)
	if !strings.Contains(with, "Variables: {{recipient}}, {{random}}, {{timestamp}} only") || strings.Contains(with, "no test account") {
		t.Errorf("an input and an account:\n%s", with)
	}
}

// The same run left expect_text with no value: the rules say which checks
// carry one.
func TestDraftSystemSaysWhichChecksNeedAValue(t *testing.T) {
	if !strings.Contains(draftSystem, "expect_text, expect_value, expect_url and expect_title always have a value") {
		t.Error("draftSystem does not say which checks need a value")
	}
}

// qwen2.5:7b (pilot, ATP /sign-in) gave the role and the name but left "by"
// empty. A role is only ever set with "by": "role", so the step meant that
// locator; it is read so instead of rejected.
func TestParseDraftsReadsARoleWithoutByAsARoleLocator(t *testing.T) {
	raw := json.RawMessage(`{"cases":[{"title":"Send","priority":"p0","why":"","steps":[
	  {"do":"fill","by":"","role":"textbox","name":"Tin nhắn","value":"hi","say":"","expected":""},
	  {"do":"click","by":"","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"check_accessibility","by":"","role":"log","name":"","value":"","say":"","expected":""}]}]}`)
	drafts, rejected, err := parseDrafts(raw, 5, nil, false, chatTree, "")
	if err != nil || len(drafts) != 1 {
		t.Fatalf("drafts %+v rejected %+v err %v", drafts, rejected, err)
	}
	s := drafts[0].Steps
	if s[0].By != "role" || s[0].Role != "textbox" || s[1].By != "role" || s[1].Name != "Gửi" || s[2].By != "" || s[2].Role != "" {
		t.Fatalf("steps %+v", s)
	}
}

// The same run named no element ("role": "button", "name": "", the button in
// "expected"). Where the page has more than one such element the step does
// not say which, and the reason lists the names the page has, so the repair
// turn can pick one.
func TestParseDraftsAsksForTheNameWhenTheRoleIsNotEnough(t *testing.T) {
	tree := chatTree + "\n- 'button \"Theme: system. Switch to light\"'"
	raw := json.RawMessage(`{"cases":[
	 {"title":"Which button","priority":"p1","why":"","steps":[
	  {"do":"click","by":"","role":"button","name":"","value":"","say":"","expected":"button 'Gửi'"},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"The only box","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"","value":"hi","say":"","expected":""},
	  {"do":"expect_value","by":"role","role":"textbox","name":"","value":"hi","say":"","expected":""}]}
	]}`)
	drafts, rejected, err := parseDrafts(raw, 5, nil, false, tree, "")
	if err != nil || len(drafts) != 1 || drafts[0].Title != "The only box" {
		t.Fatalf("drafts %+v err %v", drafts, err)
	}
	if len(rejected) != 1 || !strings.Contains(rejected[0].Reason, `step 1 (click): say which button by its name: "Gửi", "Theme: system. Switch to light"`) {
		t.Fatalf("rejected %+v", rejected)
	}
}

// qwen2.5:7b (pilot, ATP /sign-in) left a check's value empty and put what it
// meant in "expected", which is words for a person and never checked. The
// reason says so, with what it wrote, for the repair turn — the value is not
// taken from "expected": that is often a sentence, not text on the page.
func TestParseDraftsSaysACheckReadsValueNotExpected(t *testing.T) {
	raw := json.RawMessage(`{"cases":[{"title":"Stays on sign-in","priority":"p1","why":"","steps":[
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_url","by":"","role":"","name":"","value":"","say":"","expected":"/sign-in"}]}]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, chatTree, "")
	if len(drafts) != 0 || len(rejected) != 1 {
		t.Fatalf("drafts %+v rejected %+v", drafts, rejected)
	}
	want := `step 2 (expect_url): expect_url needs a value — the check reads only "value"; "expected" ("/sign-in") is words for a person`
	if rejected[0].Reason != want {
		t.Fatalf("reason %q\nwant   %q", rejected[0].Reason, want)
	}
	if !strings.Contains(draftSystem, `"expected" is never checked`) {
		t.Error("draftSystem does not say that expected is never checked")
	}
}

// qwen2.5:7b (pilot, ATP /sign-in) gave page-wide checks an element they do
// not use: expect_title with a role, expect_text with "by": "text" and no
// name (the text in "value"). Neither changes what the step checks, so the
// element is dropped instead of the case rejected.
func TestParseDraftsDropsAnElementTheCheckDoesNotUse(t *testing.T) {
	raw := json.RawMessage(`{"cases":[{"title":"Send","priority":"p0","why":"","steps":[
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_title","by":"role","role":"heading","name":"Chat","value":"Chat","say":"","expected":""},
	  {"do":"expect_text","by":"text","role":"","name":"","value":"sent","say":"","expected":""},
	  {"do":"expect_text","by":"role","role":"log","name":"","value":"sent","say":"","expected":""}]}]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, chatTree, "")
	if len(drafts) != 1 {
		t.Fatalf("rejected %+v", rejected)
	}
	s := drafts[0].Steps
	if s[1].By != "" || s[1].Name != "" || s[2].By != "" || s[2].Value != "sent" {
		t.Fatalf("steps %+v", s)
	}
	if s[3].By != "role" || s[3].Role != "log" {
		t.Fatalf("a role-only element on expect_text is an element: %+v", s[3])
	}
}

// Five live runs of qwen2.5:7b (pilot, ATP /sign-in) each broke the step
// shape a different way; rules alone did not hold it. The prompt shows one
// whole case, and that case passes the same checks as the model's own, on
// the page it is written for — an example that breaks a rule teaches it.
func TestDraftSystemShowsAnExampleThatPassesItsOwnChecks(t *testing.T) {
	if !strings.Contains(draftSystem, draftExampleTree) || !strings.Contains(draftSystem, draftExample) {
		t.Fatal("draftSystem does not show the example page and case")
	}
	drafts, rejected, err := parseDrafts(json.RawMessage(`{"cases":[`+draftExample+`]}`), 1, nil, false, draftExampleTree, "")
	if err != nil || len(drafts) != 1 || len(rejected) != 0 {
		t.Fatalf("the example: drafts %+v rejected %+v err %v", drafts, rejected, err)
	}
	var kinds []string
	for _, s := range drafts[0].Steps {
		kinds = append(kinds, s.Do+"/"+s.By)
	}
	// It shows each shape the model got wrong: a role locator with its name,
	// a check on the whole page with its value, and one on an element.
	for _, want := range []string{"fill/role", "click/role", "expect_text/", "expect_visible/role"} {
		if !slices.Contains(kinds, want) {
			t.Errorf("the example has no %s step: %v", want, kinds)
		}
	}
}

// With the example, qwen2.5:7b (pilot, ATP /sign-in) wrote whole cases right
// but for an opening `expect_visible` with "by": "role" and neither role nor
// name ("Sign in form" in expected). A check that names no element checks
// nothing, so it is dropped and the case kept; a case left with no check is
// still rejected, and an action that names no element still rejects it.
func TestParseDraftsDropsACheckThatNamesNoElement(t *testing.T) {
	raw := json.RawMessage(`{"cases":[
	 {"title":"Send","priority":"p0","why":"","steps":[
	  {"do":"expect_visible","by":"role","role":"","name":"","value":"","say":"","expected":"Chat form"},
	  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"hi","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Only a vague check","priority":"p2","why":"","steps":[
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_hidden","by":"","role":"","name":"","value":"","say":"","expected":"the form"}]},
	 {"title":"Vague action","priority":"p2","why":"","steps":[
	  {"do":"click","by":"role","role":"","name":"","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]}
	]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, chatTree, "")
	if len(drafts) != 1 || drafts[0].Title != "Send" || len(drafts[0].Steps) != 3 || drafts[0].Steps[0].Do != "fill" {
		t.Fatalf("drafts %+v", drafts)
	}
	if len(rejected) != 2 || !strings.Contains(rejected[0].Reason, "checks nothing") || !strings.Contains(rejected[1].Reason, "step 1 (click)") {
		t.Fatalf("rejected %+v", rejected)
	}
}

// qwen2.5:7b (pilot, ATP /sign-in) named elements by their role: textbox
// "Textbox", button "Button". The tree line `- textbox "Tin nhắn"` holds the
// word "textbox", so matching the name anywhere on the line let them through
// and every tried draft timed out. The name is matched against the element's
// name (and, without a role, its text), as Playwright matches it.
func TestParseDraftsDoesNotTakeTheRoleWordForAName(t *testing.T) {
	raw := json.RawMessage(`{"cases":[
	 {"title":"Role as name","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"Textbox","value":"hi","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Label as role word","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"label","role":"","name":"textbox","value":"hi","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Part of the name","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"tin","value":"hi","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]}
	]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, chatTree, "")
	if len(drafts) != 1 || drafts[0].Title != "Part of the name" {
		t.Fatalf("drafts %+v rejected %+v", drafts, rejected)
	}
	if len(rejected) != 2 || !strings.Contains(rejected[0].Reason, `there is no textbox "Textbox" on the page; the textbox names it has: "Tin nhắn"`) {
		t.Fatalf("rejected %+v", rejected)
	}
}

// The next run (qwen2.5:7b, pilot) wrote page-wide expect_text as "by":
// "role" with neither role nor name, the text in "value". With nothing to
// find, the step reads the whole page — as expect_text with no element does.
func TestParseDraftsReadsAnEmptyRoleOnExpectTextAsTheWholePage(t *testing.T) {
	raw := json.RawMessage(`{"cases":[{"title":"Send","priority":"p0","why":"","steps":[
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"role","role":"","name":"","value":"sent","say":"","expected":""}]}]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, chatTree, "")
	if len(drafts) != 1 || drafts[0].Steps[1].By != "" || drafts[0].Steps[1].Value != "sent" {
		t.Fatalf("drafts %+v rejected %+v", drafts, rejected)
	}
}

// With tries on, qwen2.5:7b (pilot, ATP /sign-in) opened with a goto to the
// start page and then named fields in css as words ("Email textbox"): every
// try timed out. A goto to the start page leaves it there, so the steps after
// it are still checked against it; css made of words that are no HTML
// element names is a description, not a selector.
func TestParseDraftsSeesPastAGotoToTheStartAndRejectsWordsAsCSS(t *testing.T) {
	raw := json.RawMessage(`{"cases":[
	 {"title":"Words as css","priority":"p1","why":"","steps":[
	  {"do":"goto","by":"","role":"","name":"","value":"/chat","say":"","expected":""},
	  {"do":"fill","by":"css","role":"","name":"Message textbox","value":"hi","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Invented after goto","priority":"p1","why":"","steps":[
	  {"do":"goto","by":"","role":"","name":"","value":"https://chat.test/chat","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Send now","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Real css","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"css","role":"","name":"form textarea","value":"hi","say":"","expected":""},
	  {"do":"click","by":"css","role":"","name":"#send","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Another page","priority":"p1","why":"","steps":[
	  {"do":"goto","by":"","role":"","name":"","value":"/inbox","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Archive","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"Archived","say":"","expected":""}]}
	]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, chatTree, "/chat")
	var kept []string
	for _, d := range drafts {
		kept = append(kept, d.Title)
	}
	if strings.Join(kept, "|") != "Real css|Another page" {
		t.Fatalf("kept %q rejected %+v", kept, rejected)
	}
	if len(rejected) != 2 || !strings.Contains(rejected[0].Reason, `step 2 (fill): "Message textbox" is not a CSS selector`) || !strings.Contains(rejected[1].Reason, `step 2 (click): there is no button "Send now"`) {
		t.Fatalf("rejected %+v", rejected)
	}
}

// The next try (qwen2.5:7b, pilot) clicked "by": "label" "Sign in" — the
// button's name, which no field is labelled with — and timed out: the words
// were somewhere on the page, so the check let it through. Told so, it wrote
// the same again. A label names a form field; when the name is exactly one
// other element's on the page, that element is meant and the step uses its
// role; otherwise the case is rejected.
func TestParseDraftsWantsALabelToNameAField(t *testing.T) {
	tree := chatTree + "\n- link \"Help\"\n- heading \"Help\" [level=2]"
	raw := json.RawMessage(`{"cases":[
	 {"title":"Button as label","priority":"p1","why":"","steps":[
	  {"do":"click","by":"label","role":"","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Field by label","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"label","role":"","name":"tin nhắn","value":"hi","say":"","expected":""},
	  {"do":"expect_value","by":"label","role":"","name":"Tin nhắn","value":"hi","say":"","expected":""}]},
	 {"title":"Two elements","priority":"p1","why":"","steps":[
	  {"do":"click","by":"label","role":"","name":"Help","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]},
	 {"title":"Nothing","priority":"p1","why":"","steps":[
	  {"do":"click","by":"label","role":"","name":"Subject","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"hi","say":"","expected":""}]}
	]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, tree, "/chat")
	if len(drafts) != 2 || drafts[0].Title != "Button as label" || drafts[1].Title != "Field by label" {
		t.Fatalf("drafts %+v rejected %+v", drafts, rejected)
	}
	if s := drafts[0].Steps[0]; s.By != "role" || s.Role != "button" || s.Name != "Gửi" {
		t.Fatalf("the button: %+v", s)
	}
	if drafts[1].Steps[0].By != "label" {
		t.Fatalf("a field's label stays: %+v", drafts[1].Steps[0])
	}
	if len(rejected) != 2 || !strings.Contains(rejected[0].Reason, `no field is labelled "Help"`) || !strings.Contains(rejected[1].Reason, `no field is labelled "Subject"`) {
		t.Fatalf("rejected %+v", rejected)
	}
}

// Tried on the site, every qwen2.5:7b draft for ATP /sign-in (pilot) ran its
// actions and failed only its last check: the model guessed the error text
// ("invalid login") it had never seen. A tried draft whose actions ran and
// whose text check failed gets one look: the model sees the page as the
// steps left it and copies what proves the same outcome. The new value must
// be on that page, the draft is tried again, and the trial says what
// changed. A model that finds nothing, or answers a text the page does not
// show, leaves the draft failed; a case of checks only is not changed to
// pass.
func TestDraftTakesACheckFromThePageItLeft(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.model.drafts = []string{`{"cases":[
	 {"title":"Send shows the message","priority":"p0","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"hi","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"Message sent","say":"","expected":""}]},
	 {"title":"Model invents","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"yo","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"Delivered","say":"","expected":""}]},
	 {"title":"Nothing shown","priority":"p1","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"ok","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"Saved","say":"","expected":""}]},
	 {"title":"Checks only","priority":"p2","why":"","steps":[
	  {"do":"expect_text","by":"","role":"","name":"","value":"Welcome back","say":"","expected":""}]}
	]}`}
	f.model.checks = []string{
		`{"value":"hi","reason":"The message shows in the log."}`,
		`{"value":"Your message was delivered","reason":"made up"}`,
	}
	d, err := f.svc.RequestDraft(ctx, NewDraft{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Target: "/chat", Count: 4, Try: true, Actor: "tia"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.DraftWorker(1).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	d, _ = f.svc.Draft(ctx, f.project, d.ID)
	if len(d.Drafts) != 4 {
		t.Fatalf("drafts %+v rejected %+v", d.Drafts, d.Rejected)
	}
	fixed := d.Drafts[0]
	if fixed.Trial == nil || fixed.Trial.Status != CasePassed || fixed.Steps[2].Value != "hi" ||
		fixed.Trial.Note != `Step 3 now looks for "hi" (it looked for "Message sent"), as the page showed after the steps: The message shows in the log.` {
		t.Errorf("a check taken from the page: %+v %+v", fixed.Trial, fixed.Steps[2])
	}
	for _, x := range d.Drafts[1:] {
		if x.Trial == nil || x.Trial.Status != CaseFailed || x.Trial.Note != "" {
			t.Errorf("%s: %+v", x.Title, x.Trial)
		}
	}
	if d.Drafts[1].Steps[2].Value != "Delivered" {
		t.Errorf("a value the page does not show is not taken: %+v", d.Drafts[1].Steps[2])
	}
	var asked []string
	for _, c := range f.model.calls {
		if c.System == checkSystem {
			asked = append(asked, c.User)
		}
	}
	if len(asked) != 3 || !strings.Contains(asked[0], "Message sent") || !strings.Contains(asked[0], "- log: hi") {
		t.Fatalf("want a look for each case with actions, with the page after its steps: %d %q", len(asked), asked)
	}
	if d.InputTokens != 400 {
		t.Errorf("tokens of the draft and the three looks: %d", d.InputTokens)
	}
}

// qwen2.5:7b (pilot, ATP /sign-in, tries on) kept writing the text a check
// looks for in "expected" and leaving "value" empty. Untried, that text is
// a guess and the case is rejected; tried, the site tells: the guess is
// tried as the value (and looked at again when the page shows otherwise),
// and the trial says where it came from.
func TestDraftTriesTheTextACheckLeftInExpected(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	answer := `{"cases":[{"title":"Send shows the message","priority":"p0","why":"","steps":[
	  {"do":"fill","by":"role","role":"textbox","name":"Tin nhắn","value":"hi","say":"","expected":""},
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"","say":"","expected":"hi"}]}]}`
	f.model.drafts = []string{answer, answer, answer}
	tried, err := f.svc.RequestDraft(ctx, NewDraft{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Target: "/chat", Count: 1, Try: true, Actor: "tia"})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := f.svc.RequestDraft(ctx, NewDraft{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Target: "/chat", Count: 1, Actor: "tia"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.DraftWorker(1).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	tried, _ = f.svc.Draft(ctx, f.project, tried.ID)
	if len(tried.Drafts) != 1 || tried.Drafts[0].Steps[2].Value != "hi" || tried.Drafts[0].Trial == nil ||
		tried.Drafts[0].Trial.Status != CasePassed || !strings.Contains(tried.Drafts[0].Trial.Note, `Step 3 looks for "hi", the text the model wrote as what should be seen`) {
		t.Fatalf("tried: %+v rejected %+v", tried.Drafts, tried.Rejected)
	}
	plain, _ = f.svc.Draft(ctx, f.project, plain.ID)
	if len(plain.Drafts) != 0 || len(plain.Rejected) != 1 {
		t.Fatalf("not tried, the guess is not taken: %+v %+v", plain.Drafts, plain.Rejected)
	}
}

// The run after (qwen2.5:7b, pilot) wrote expect_text with "by": "role", an
// empty role and a name: a role locator without a role finds nothing, and
// expect_text can read the whole page, so it does.
func TestParseDraftsReadsARoleLocatorWithoutARoleOnExpectTextAsTheWholePage(t *testing.T) {
	raw := json.RawMessage(`{"cases":[{"title":"Send","priority":"p0","why":"","steps":[
	  {"do":"click","by":"role","role":"button","name":"Gửi","value":"","say":"","expected":""},
	  {"do":"expect_text","by":"role","role":"","name":"error message","value":"sent","say":"","expected":""}]}]}`)
	drafts, rejected, _ := parseDrafts(raw, 5, nil, false, chatTree, "/chat")
	if len(drafts) != 1 || drafts[0].Steps[1].By != "" || drafts[0].Steps[1].Name != "" || drafts[0].Steps[1].Value != "sent" {
		t.Fatalf("drafts %+v rejected %+v", drafts, rejected)
	}
}
