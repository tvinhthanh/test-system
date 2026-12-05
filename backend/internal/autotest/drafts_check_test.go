package autotest

import (
	"encoding/json"
	"testing"
)

// A drafted case that checks nothing passes whatever the site shows (seen in
// the pilot: "start → /inbox" passed on a "Page not found" page), so it is
// dropped; a check_* page check or any expect_* keeps it.
func TestParseDraftsDropsCasesWithoutACheck(t *testing.T) {
	raw := json.RawMessage(`{"cases":[
	 {"title":"Only navigates","priority":"p1","why":"","steps":[
	  {"do":"goto","by":"","role":"","name":"","value":"/inbox","say":"","expected":""}]},
	 {"title":"Ticks a box, checks nothing","priority":"p1","why":"","steps":[
	  {"do":"check","by":"label","role":"","name":"Remember me","value":"","say":"","expected":""}]},
	 {"title":"Wrong password","priority":"p0","why":"","steps":[
	  {"do":"goto","by":"","role":"","name":"","value":"/sign-in","say":"","expected":""},
	  {"do":"expect_text","by":"","role":"","name":"","value":"Wrong password","say":"","expected":""}]},
	 {"title":"Page is accessible","priority":"p2","why":"","steps":[
	  {"do":"goto","by":"","role":"","name":"","value":"/sign-in","say":"","expected":""},
	  {"do":"check_accessibility","by":"","role":"","name":"","value":"","say":"","expected":""}]}
	]}`)
	drafts, _, err := parseDrafts(raw, 10, nil, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, d := range drafts {
		titles = append(titles, d.Title)
	}
	if len(titles) != 2 || titles[0] != "Wrong password" || titles[1] != "Page is accessible" {
		t.Fatalf("kept %q, want only the two cases that check something", titles)
	}
}
