package task

import "testing"

func TestVerdict(t *testing.T) {
	for in, want := range map[string]string{"ok\nVERDICT: PASS": "PASS", "**Verdict: changes**\n\n": "CHANGES", "`VERDICT: PASS`": "PASS",
		"VERDICT: PASS\nno\nVERDICT: CHANGES": "CHANGES", "The VERDICT: PASS is near": "", "": "", "VERDICT: PASS or VERDICT: CHANGES": ""} {
		if got := Verdict(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	f := ExecutionFacts{Status: "COMPLETED", AcceptProviderResult: true, NeedsVerdict: true, Result: "fine"}
	if d := FromExecution(f); d.Status != WaitingForUser {
		t.Errorf("no verdict must not complete a stage: %v", d)
	}
}
