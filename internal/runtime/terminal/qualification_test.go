package terminal

import "testing"

func TestAntigravityReceiptBindsOperationAndSelection(t *testing.T) {
	sel := Selection{
		BackendID: "first", Executable: "/fixture/agy", Fingerprint: "fixture-v1",
		Version: "1.5.20", Source: "installed", Platform: "darwin/arm64",
		Model: "gemini", LaunchContract: "inputs", AuthContract: "provider-owned",
		HistoryContract: "native", Driver: "tmux", DriverIdentity: "fixture tmux",
		DriverContract: "detach, reattach and exact cleanup",
	}
	receipt := Receipt{Selection: sel, Operation: ChatToTerminal, SafeCleanup: true, ExternalDriverAccepted: true, ExactSourceRestore: true}
	if got := AntigravityVerdict(sel, ChatToTerminal, []Receipt{receipt}); !got.Available {
		t.Fatalf("matching synthetic receipt refused: %s", got.Reason)
	}
	for op, name := range map[Operation]string{Launch: "fresh launch", Resume: "resume", TerminalToChat: "reverse switch"} {
		if got := AntigravityVerdict(sel, op, []Receipt{receipt}); got.Available || got.Reason == "" {
			t.Fatalf("receipt was reused for %s", name)
		}
	}
	for name, change := range map[string]func(*Selection){
		"substituted item":         func(s *Selection) { s.BackendID = "second" },
		"substituted binary":       func(s *Selection) { s.Fingerprint = "fixture-v2" },
		"substituted driver":       func(s *Selection) { s.DriverIdentity = "other tmux" },
		"unknown effective inputs": func(s *Selection) { s.LaunchContract = "" },
	} {
		selected := sel
		change(&selected)
		if got := AntigravityVerdict(selected, ChatToTerminal, []Receipt{receipt}); got.Available || got.Reason == "" {
			t.Fatalf("receipt accepted %s", name)
		}
	}
	for _, refuse := range []Receipt{
		{Selection: sel, Operation: ChatToTerminal, SafeCleanup: true, ExternalDriverAccepted: true},
		{Selection: sel, Operation: ChatToTerminal, SafeCleanup: true, ExactSourceRestore: true},
		{Selection: sel, Operation: ChatToTerminal, ExternalDriverAccepted: true, ExactSourceRestore: true},
	} {
		if got := AntigravityVerdict(sel, ChatToTerminal, []Receipt{refuse}); got.Available {
			t.Fatal("an incomplete receipt offered the switch")
		}
	}
}
