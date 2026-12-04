package autotest

import (
	"context"
	"strings"
	"testing"
)

// A saved case that checks nothing (cases kept before drafts had to carry a
// check) must not come out "passed" whatever the site shows: the run says it
// could not run and why, without opening the page.
func TestRunDoesNotPassACaseThatChecksNothing(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.svc.SaveSpec(ctx, f.project, caseSend, SpecInput{Target: "/inbox", Steps: []Step{st("goto", "", "", "", "/inbox")}, Actor: "tia"}); err != nil {
		t.Fatal(err)
	}
	run, err := f.svc.CreateRun(ctx, NewRun{ProjectID: f.project, OrgID: f.org, EnvironmentID: f.env, Cases: []string{caseSend},
		Titles: map[string]string{caseSend: "Only navigates"}, Trigger: TriggerDashboard, Actor: "tia"})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.svc.CaseWorker(1).Drain(ctx); err != nil || n != 1 {
		t.Fatalf("drain: %d %v", n, err)
	}
	run, err = f.svc.GetRun(ctx, f.project, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != RunDone || run.Passed != 0 || run.Errored != 1 {
		t.Fatalf("run: passed %d, failed %d, could not run %d (%s)", run.Passed, run.Failed, run.Errored, run.Status)
	}
	c := run.Cases[0]
	if c.Status != CaseError || !strings.Contains(c.Error, "checks nothing") {
		t.Fatalf("case: %s %q", c.Status, c.Error)
	}
	if len(f.browser.opened) != 0 {
		t.Errorf("opened the site for a case that cannot pass: %v", f.browser.opened)
	}
}
