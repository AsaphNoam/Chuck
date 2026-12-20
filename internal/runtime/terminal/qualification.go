package terminal

// Operation identifies a separate FS-09.A65 receipt. A receipt from one
// direction or a fresh launch cannot prove an adjacent history route.
type Operation string

const (
	Launch         Operation = "launch"
	Resume         Operation = "resume"
	ChatToTerminal Operation = "chat_to_terminal"
	TerminalToChat Operation = "terminal_to_chat"
)

// Selection records resolved evidence, never requested config or credentials.
// Launch and auth contracts identify effective input delivery and account
// semantics without storing any provider secrets.
type Selection struct {
	BackendID, Executable, Fingerprint, Version, Source, Platform string
	Model, LaunchContract, AuthContract, HistoryContract          string
	Driver, DriverIdentity, DriverContract                        string
}

type Receipt struct {
	Selection              Selection
	Operation              Operation
	SafeCleanup            bool
	ExternalDriverAccepted bool
	ExactSourceRestore     bool
}

type Verdict struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// AntigravityVerdict is shared by display and preflight. No production
// Antigravity terminal receipt has been accepted. The inputs to this function
// come from the host and packaged evidence, never the request body or catalog.
func AntigravityVerdict(selected Selection, op Operation, receipts []Receipt) Verdict {
	switch op {
	case Launch, Resume, ChatToTerminal, TerminalToChat:
	default:
		return Verdict{Reason: "This Antigravity terminal operation is unavailable."}
	}
	if len(receipts) == 0 {
		return Verdict{Reason: "Antigravity terminal requires a signed-in receipt for this operation and driver."}
	}
	if selected.BackendID == "" || selected.Executable == "" || selected.Fingerprint == "" ||
		selected.Version == "" || selected.Source == "" || selected.Platform == "" || selected.Model == "" ||
		selected.LaunchContract == "" || selected.AuthContract == "" || selected.HistoryContract == "" ||
		selected.DriverIdentity == "" || selected.DriverContract == "" {
		return Verdict{Reason: "The Antigravity terminal selection could not be verified."}
	}
	external := selected.Driver == "tmux" || selected.Driver == "iterm2"
	if selected.Driver != "xterm" && !external {
		return Verdict{Reason: "The selected Antigravity terminal driver could not be verified."}
	}
	for _, r := range receipts {
		if r.Selection == selected && r.Operation == op && r.SafeCleanup &&
			(!external || r.ExternalDriverAccepted) &&
			((op == Launch || op == Resume) || r.ExactSourceRestore) {
			return Verdict{Available: true}
		}
	}
	return Verdict{Reason: "The Antigravity terminal receipt does not cover this selection and operation."}
}
