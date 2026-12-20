package runtime

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
)

// AntigravityConfigStart carries the server's admission claim through the
// actual command start and the private ACP setup. The returned lease covers
// spawn or publication, never the asynchronous provider handshake.
type AntigravityConfigStart struct {
	Claim         func(context.Context, *exec.Cmd) (func(), error)
	ExpectedModel string
	executable    string
}

var safeAntigravityModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

func (c *ChatRuntime) PreflightAntigravityConfig(ctx context.Context, spec LaunchSpec) error {
	ad, err := c.adapterFor(spec.BackendType)
	if err != nil {
		return err
	}
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		return err
	}
	p := spec.AntigravityConfig
	p.executable = sidecarExecutableIdentity(cmd.Path)
	if p.executable == "" {
		return invalidAntigravityStart("The Antigravity executable could not be verified.")
	}
	release, err := p.claim(ctx, cmd)
	if err == nil {
		release()
	}
	return err
}

func (p *AntigravityConfigStart) claim(ctx context.Context, cmd *exec.Cmd) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, invalidAntigravityStart("Antigravity startup was canceled.")
	}
	release, err := p.Claim(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if p.executable == "" || sidecarExecutableIdentity(cmd.Path) != p.executable {
		release()
		return nil, invalidAntigravityStart("The Antigravity executable changed. Check the installed runtime and retry.")
	}
	return release, nil
}

func invalidAntigravityStart(message string) error {
	return &APIError{Code: CodeSourceInvalid, Message: message}
}

func (s *LaunchSpec) confirmAntigravityConfig(ctx context.Context, cmd *exec.Cmd, ad sessionConfigAdvertisement) (func(), error) {
	p := s.AntigravityConfig
	if p == nil {
		return func() {}, nil
	}
	model := ad["model"]
	if !safeAntigravityModel.MatchString(model) || (p.ExpectedModel != "" && model != p.ExpectedModel) {
		return nil, invalidAntigravityStart("Antigravity did not confirm the expected model. Check native settings or choose a catalog model.")
	}
	release, err := p.claim(ctx, cmd)
	if err != nil {
		return nil, err
	}
	contract := *s.ExecutionContract
	setup := *contract.Setup.Antigravity
	setup.ConfirmedModel = model
	contract.Setup.Antigravity = &setup
	s.ExecutionContract = &contract
	return release, nil
}

func (as *agentState) recordConfirmedAntigravityModel(spec LaunchSpec) error {
	if spec.AntigravityConfig == nil {
		return nil
	}
	if as.transport.isClosed() {
		return invalidAntigravityStart("Antigravity exited before completing setup.")
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	as.chatModel = spec.ExecutionContract.Setup.Antigravity.ConfirmedModel
	as.quotaSelection.ModelID = as.chatModel
	return nil
}

func boundAntigravityStartError(spec LaunchSpec, cause error) error {
	if spec.AntigravityConfig == nil {
		return cause
	}
	var ae *APIError
	if errors.As(cause, &ae) {
		return ae
	}
	return invalidAntigravityStart("Antigravity setup could not be confirmed. Check the installed runtime, sign-in and native settings.")
}
