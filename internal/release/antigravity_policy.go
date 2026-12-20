package release

// Production has no approved redistributable artifact. Qualification must
// supply an exact pin and a protected launch boundary before enabling it.
// The dummy acceptance builds replace this file with a Go build overlay.
func approvedAntigravityArtifact(AntigravityComponent) bool { return false }

func antigravityProtection(AntigravityComponent, string) []string { return nil }
