package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const antigravitySidecarScratch = "chuck-agy-sidecar-"
const antigravitySidecarExcerptProfile = "read-only-excerpts-v1"

// RemoveAntigravitySidecarScratch sweeps legacy scratch with no ledger owner.
// Owed paths are released only by reconciliation after process ownership has
// been checked and any provider allocation settled.
func RemoveAntigravitySidecarScratch(owner string, owed []state.SidecarCleanup) (int, error) {
	keep := make(map[string]bool)
	for _, c := range owed {
		if a := c.Allocation; a != nil {
			keep[a.Scratch] = true
			if a.Recovery != nil {
				keep[a.Recovery.Scratch] = true
			}
		}
	}
	return removeSidecarScratch(antigravitySidecarScratch, owner, keep)
}

// AntigravitySidecarSelection is the exact invocation a route receipt binds.
// Environment is a fingerprint; the qualifier and ledger receive no secrets.
type AntigravitySidecarSelection struct {
	Executable, ExecutorIdentity, ProviderSource, ModelID, Environment string
	Interface                                                          string
	ProtocolVersion                                                    int
}

// AntigravitySidecarQualification describes one independently qualified
// provider scope and restricted profile. Only fixtures install a qualifier
// until FS-09.A63 supplies the two packaged signed-in receipts.
type AntigravitySidecarQualification struct {
	Receipt, Scope, ProviderRoute, ConfigIdentity, Profile string
}

func (c *ChatRuntime) SetAntigravitySidecarQualifier(fn func(AntigravitySidecarSelection, string) AntigravitySidecarQualification) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.antigravitySidecarQualifier = fn
}

func (c *ChatRuntime) hasAntigravitySidecarQualifier() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.antigravitySidecarQualifier != nil
}

// AntigravitySidecarPlan connects the existing consumer fence and cleanup
// ledger to exact allocation and prompt admission in the isolated transport.
type AntigravitySidecarPlan struct {
	FreshBinding, NativeBinding string
	SourceCut                   CompleteHistoryBoundary
	Cleanup                     state.SidecarCleanup
	Admit                       func(native bool, effect func() error) error
	Reserve                     func(state.SidecarCleanup) error
	Update                      func(state.SidecarCleanup, state.SidecarAllocation) error
	RecordChild                 func(state.SidecarCleanup, string) error
	VerifyChild                 func(state.SidecarCleanup) error
	Settle                      func(state.SidecarCleanup) error
}

// WithIdleAntigravitySidecarOrigin serializes the native publication fence
// with an ordinary turn claim. The consumer holds the lifecycle lock and
// supplies a local head check and commit; no provider call runs under this lock.
func (c *ChatRuntime) WithIdleAntigravitySidecarOrigin(id, generation, session string, publish func() bool) bool {
	as, err := c.lookup(id)
	if err != nil {
		return generation == "" && publish()
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.generation == generation && as.sessionID == session && !as.stopping && !as.stopped &&
		!as.ownsWorkLocked() && publish()
}

// sidecarExecutableIdentity detects both in-place changes and replacement
// with a different file at the same path. The opening file owns the fingerprint.
func sidecarExecutableIdentity(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d:%d:", stat.Dev, stat.Ino)
	const maxExecutableBytes = 512 << 20
	if n, err := io.Copy(h, io.LimitReader(f, maxExecutableBytes+1)); err != nil || n > maxExecutableBytes {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *ChatRuntime) antigravitySidecarBinding(sel QuotaCheckSpec, route string, cmd *exec.Cmd) (string, AntigravitySidecarQualification) {
	c.mu.Lock()
	qualify := c.antigravitySidecarQualifier
	c.mu.Unlock()
	if qualify == nil || sel.BackendType != antigravityBackendType || sel.ModelID == "" ||
		sel.ProviderExecutable == "" || cmd.Path != sel.ProviderExecutable || sel.ProviderSource == "" || len(sel.Env) == 0 ||
		(route != SidecarRouteFresh && route != SidecarRouteNative) {
		return "", AntigravitySidecarQualification{}
	}
	identity := sidecarExecutableIdentity(cmd.Path)
	if identity == "" || sel.ExecutorIdentity != "" && identity != sel.ExecutorIdentity {
		return "", AntigravitySidecarQualification{}
	}
	env := slices.Clone(cmd.Env)
	slices.Sort(env)
	req := AntigravitySidecarSelection{Executable: cmd.Path, ExecutorIdentity: identity, ProviderSource: sel.ProviderSource,
		ModelID: sel.ModelID, Environment: sidecarFingerprint(cmd.Args, env, sel.SourceCwd, sel.Routing, sel.Effort, sel.Fast),
		Interface: "acp", ProtocolVersion: 1}
	q := qualify(req, route)
	if q.Receipt == "" || len(q.Receipt) > 256 || q.Scope == "" || len(q.Scope) > 256 ||
		q.ProviderRoute == "" || len(q.ProviderRoute) > 256 || q.ConfigIdentity == "" || len(q.ConfigIdentity) > 256 ||
		q.Profile != antigravitySidecarExcerptProfile {
		return "", AntigravitySidecarQualification{}
	}
	return sidecarFingerprint(req, route, q), q
}

func sidecarFingerprint(values ...any) string {
	raw, _ := json.Marshal(values)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// AntigravitySidecarBindings checks both route selectors without starting an
// adapter. Route effects must repeat the check on their actual command.
func (c *ChatRuntime) AntigravitySidecarBindings(sel QuotaCheckSpec) (native, fresh string) {
	if !c.hasAntigravitySidecarQualifier() {
		return "", ""
	}
	ad, err := c.adapterFor(sel.BackendType)
	if err != nil {
		return "", ""
	}
	cmd, err := c.isolatedCommand(ad, sel, "")
	if err != nil {
		return "", ""
	}
	native, _ = c.antigravitySidecarBinding(sel, SidecarRouteNative, cmd)
	fresh, _ = c.antigravitySidecarBinding(sel, SidecarRouteFresh, cmd)
	return native, fresh
}

// The fixture extension proves the restricted profile, atomic native cut and
// correlated allocation disposal. An ordinary ACP response or an R132
// persistent history receipt cannot satisfy it.
type antigravitySidecarEvidence struct {
	Version        int                     `json:"version"`
	Route          string                  `json:"route"`
	Scope          string                  `json:"scope"`
	ProviderRoute  string                  `json:"providerRoute"`
	ConfigIdentity string                  `json:"configIdentity"`
	Profile        string                  `json:"profile"`
	Restricted     bool                    `json:"restricted"`
	Correlated     bool                    `json:"correlatedDisposal"`
	Allocation     string                  `json:"allocationId"`
	Source         string                  `json:"sourceSessionId"`
	Owned          bool                    `json:"newlyOwned"`
	Settled        bool                    `json:"settled"`
	Effective      string                  `json:"effectiveModelId"`
	Independent    bool                    `json:"independentLifetime"`
	AtomicCut      bool                    `json:"atomicCut"`
	SourceCut      CompleteHistoryBoundary `json:"sourceCut"`
	ChildCut       CompleteHistoryBoundary `json:"childCut"`
}

func readAntigravitySidecarEvidence(raw json.RawMessage) antigravitySidecarEvidence {
	var body struct {
		Meta struct {
			Sidecar antigravitySidecarEvidence `json:"chuckSidecar"`
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return antigravitySidecarEvidence{}
	}
	return body.Meta.Sidecar
}

func (e antigravitySidecarEvidence) qualified(q AntigravitySidecarQualification, route string) bool {
	return e.Version == 1 && e.Route == route && e.Scope == q.Scope && e.ProviderRoute == q.ProviderRoute &&
		e.ConfigIdentity == q.ConfigIdentity && e.Profile == q.Profile && e.Restricted && e.Correlated
}

func (e antigravitySidecarEvidence) matches(q AntigravitySidecarQualification, a state.SidecarCleanup) bool {
	return e.qualified(q, a.Allocation.Route) && e.Allocation == a.Session && e.Source == a.Allocation.Source
}

func (e antigravitySidecarEvidence) owns(q AntigravitySidecarQualification, a state.SidecarCleanup, child string) bool {
	return e.matches(q, a) && e.Owned && !e.Settled && child != "" && len(child) <= state.MaxCursorBytes &&
		child != a.Allocation.Source && (a.Allocation.Child == "" || child == a.Allocation.Child)
}

func (e antigravitySidecarEvidence) provesCut(source CompleteHistoryBoundary, child string) bool {
	childCut := source
	childCut.Session = child
	return e.Independent && e.AtomicCut && e.SourceCut == source && e.ChildCut == childCut
}

func initializeAntigravitySidecar(ctx context.Context, as *agentState, q AntigravitySidecarQualification, route, source string) bool {
	raw, err := as.transport.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": clientCapabilitiesFor(clientOffer{SessionFailure: true}),
		"_meta": map[string]any{"chuckSidecar": map[string]any{"version": 1, "route": route, "profile": q.Profile, "sourceSessionId": source}},
	})
	var init struct {
		Version int `json:"protocolVersion"`
	}
	proof := readAntigravitySidecarEvidence(raw)
	return err == nil && json.Unmarshal(raw, &init) == nil && init.Version == 1 && proof.qualified(q, route) && proof.Source == source
}

var errAntigravitySidecarStale = errors.New(sidecarStaleReason)
var errAntigravitySidecarReceipt = errors.New("The Antigravity sidecar qualification no longer matches.")

func (c *ChatRuntime) runAntigravitySidecarRoute(ctx context.Context, spec SidecarSpec, native bool) SidecarOutcome {
	route := SidecarRouteFresh
	if native {
		route = SidecarRouteNative
	}
	out := SidecarOutcome{Consumer: spec.Consumer, AttemptID: spec.AttemptID, Backend: spec.Selection.BackendType,
		ModelID: spec.Selection.ModelID, Route: route, Provenance: spec.Provenance, Cleaned: true}
	fail := func(status SidecarStatus, reason string) SidecarOutcome {
		out.Status, out.Reason = status, reason
		out.Text, out.Clipped = "", false
		return out
	}
	plan := spec.Antigravity
	if plan == nil || plan.Admit == nil || plan.Reserve == nil || plan.Update == nil || plan.RecordChild == nil || plan.VerifyChild == nil || plan.Settle == nil ||
		spec.Revalidate == nil || spec.Retrieval != nil {
		return fail(SidecarUnavailable, "Antigravity follow-up generation requires a qualified isolated route.")
	}
	want := plan.FreshBinding
	if native {
		want = plan.NativeBinding
	}
	if want == "" {
		return fail(SidecarUnavailable, "This Antigravity sidecar route is not qualified.")
	}
	if strings.TrimSpace(spec.Instructions) == "" || len(spec.Instructions)+len(spec.Input) > SidecarMaxInputBytes ||
		plan.Cleanup.OwnerID == "" || plan.Cleanup.Attempt != spec.AttemptID || spec.AttemptID == "" ||
		spec.Provenance.SessionID == "" || len(spec.Provenance.SessionID) > state.MaxCursorBytes {
		return fail(SidecarFailed, "The formulation input or attempt is invalid.")
	}
	if ctx.Err() != nil {
		return failAntigravitySidecarContext(out, ctx.Err())
	}
	if !spec.Revalidate(native) {
		return fail(SidecarStale, sidecarStaleReason)
	}
	ad, err := c.adapterFor(spec.Selection.BackendType)
	if err != nil {
		return fail(SidecarUnavailable, "The Antigravity adapter is unavailable.")
	}
	if !validScratchOwner(spec.ScratchOwner) {
		return fail(SidecarFailed, "The temporary workspace owner is unavailable.")
	}
	a := plan.Cleanup
	a.Session = rand.Text()
	cwd := filepath.Join(os.TempDir(), antigravitySidecarScratch+spec.ScratchOwner+"-"+a.Session)
	cmd, err := c.isolatedCommand(ad, spec.Selection, cwd)
	if err != nil {
		return fail(SidecarUnavailable, "The Antigravity adapter is unavailable.")
	}
	binding, q := c.antigravitySidecarBinding(spec.Selection, route, cmd)
	if binding != want {
		return fail(SidecarUnavailable, errAntigravitySidecarReceipt.Error())
	}
	a.Allocation = &state.SidecarAllocation{Route: route, Binding: binding, Source: spec.Provenance.SessionID,
		ModelID: spec.Selection.ModelID, Effort: spec.Selection.Effort, Fast: spec.Selection.Fast, Scratch: cwd, BeforeAllocation: true}
	if err := plan.Admit(native, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return plan.Reserve(a)
	}); err != nil {
		if ctx.Err() != nil {
			return failAntigravitySidecarContext(out, ctx.Err())
		}
		return fail(SidecarStale, sidecarStaleReason)
	}
	update := func(next state.SidecarAllocation) error {
		if err := plan.Update(a, next); err != nil {
			return err
		}
		a.Allocation = &next
		return nil
	}
	sink := &sidecarSink{provider: spec.Selection.BackendType}
	recheck := func() bool {
		now, _ := c.antigravitySidecarBinding(spec.Selection, route, cmd)
		return now == binding
	}
	as, birth, err := startOwnedAntigravitySidecar(cmd, spec.Selection.AntigravityBundleDigest, ad, sink, func(pid int, birth state.ProcessProof) error {
		next := *a.Allocation
		next.PID, next.Birth = pid, birth
		return update(next)
	}, func() bool { return ctx.Err() == nil && recheck() })
	if err != nil {
		out = fail(SidecarFailed, "The isolated Antigravity adapter could not start.")
	} else {
		out = driveAntigravitySidecar(ctx, as, spec, out, q, &a, sink, recheck, func() error {
			next := *a.Allocation
			next.BeforeAllocation = false
			return update(next)
		})
	}
	disposed := true
	if !a.Allocation.BeforeAllocation {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), QuotaCheckCleanupGrace)
		disposed = disposeAntigravitySidecar(cleanupCtx, as, q, a, plan.RecordChild)
		cancel()
	}
	out.Cleaned = stopOwnedAntigravitySidecar(as, birth) && disposed
	if out.Cleaned {
		out.Cleaned = os.RemoveAll(cwd) == nil && plan.Settle(a) == nil
	}
	switch {
	case !out.Cleaned:
		return fail(SidecarCleanupFailed, "Chuck could not confirm cleanup of the Antigravity allocation. Retry is blocked while cleanup is owed.")
	case ctx.Err() != nil:
		return failAntigravitySidecarContext(out, ctx.Err())
	case sink.toolAttempted():
		return fail(SidecarIsolation, "Antigravity attempted a tool or permission the sidecar does not offer.")
	case out.Status == SidecarSucceeded && !spec.Revalidate(native):
		out.Status, out.Reason = SidecarStale, sidecarStaleReason
		out.nativeResultFenced = native
	}
	if out.Status != SidecarSucceeded {
		out.Text, out.Clipped = "", false
	}
	return out
}

func failAntigravitySidecarContext(out SidecarOutcome, err error) SidecarOutcome {
	out.Status, out.Reason = SidecarCancelled, "The formulation was cancelled."
	if errors.Is(err, context.DeadlineExceeded) {
		out.Status, out.Reason = SidecarTimeout, "The formulation did not finish within its time bound."
	}
	out.Text, out.Clipped = "", false
	return out
}

// The bootstrap shares the adapter's eventual PID and process group. It
// exits on EOF if Chuck dies before recording birth and releasing exec.
func startOwnedAntigravitySidecar(cmd *exec.Cmd, bundleDigest string, ad backend.BackendAdapter, sink *sidecarSink,
	record func(int, state.ProcessProof) error, recheck func() bool) (*agentState, state.ProcessProof, error) {
	if err := os.Mkdir(cmd.Dir, 0o700); err != nil {
		return nil, state.ProcessProof{}, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, state.ProcessProof{}, err
	}
	defer reader.Close()
	defer writer.Close()
	argv, env, err := providerexec.AntigravityChild(append([]string{cmd.Path}, cmd.Args[1:]...), cmd.Env, bundleDigest)
	if err != nil {
		return nil, state.ProcessProof{}, err
	}
	args := append([]string{"-p", "-c", `IFS= read -r ready <&3 && [ "$ready" = start ] || exit 1
exec 3<&-
exec "$@"`, "chuck-sidecar"}, argv...)
	bootstrap := exec.Command("/bin/sh", args...)
	bootstrap.Dir, bootstrap.Env, bootstrap.SysProcAttr = cmd.Dir, env, cmd.SysProcAttr
	bootstrap.ExtraFiles = []*os.File{reader}
	as, err := startIsolatedCommand(bootstrap, ad, bootstrap.Start, sink.onNotification, sink.onRequest)
	if err != nil {
		return nil, state.ProcessProof{}, err
	}
	birth := ProcessBirth(as.pgid)
	if birth.IsZero() {
		return as, birth, errors.New("Antigravity sidecar process birth is unavailable")
	}
	if err := record(as.pgid, birth); err != nil {
		return as, birth, err
	}
	if !recheck() {
		return as, birth, errAntigravitySidecarReceipt
	}
	if _, _, err := providerexec.AntigravityChild(append([]string{cmd.Path}, cmd.Args[1:]...), cmd.Env, bundleDigest); err != nil {
		return as, birth, err
	}
	_, err = io.WriteString(writer, "start\n")
	return as, birth, err
}

func stopOwnedAntigravitySidecar(as *agentState, birth state.ProcessProof) bool {
	if as == nil {
		return true
	}
	as.shutdown()
	return ClassifyProcess(as.pgid, birth) == ProcessExited && !LeaderlessGroup(as.pgid)
}

func driveAntigravitySidecar(ctx context.Context, as *agentState, spec SidecarSpec, out SidecarOutcome, q AntigravitySidecarQualification,
	a *state.SidecarCleanup, sink *sidecarSink, recheck func() bool, beforeAllocation func() error) SidecarOutcome {
	plan := spec.Antigravity
	native := out.Route == SidecarRouteNative
	fail := func(status SidecarStatus, reason string) SidecarOutcome {
		out.Status, out.Reason = status, reason
		return out
	}
	callFailure := func(err error) SidecarOutcome {
		switch {
		case ctx.Err() != nil:
			return failAntigravitySidecarContext(out, ctx.Err())
		case errors.Is(err, errAntigravitySidecarReceipt):
			return fail(SidecarUnavailable, err.Error())
		case errors.Is(err, errAntigravitySidecarStale), errors.Is(err, state.ErrFollowUpConflict):
			return fail(SidecarStale, sidecarStaleReason)
		default:
			return fail(SidecarFailed, "The Antigravity adapter did not confirm the operation.")
		}
	}
	if !initializeAntigravitySidecar(ctx, as, q, out.Route, a.Allocation.Source) {
		return fail(SidecarUnavailable, "Antigravity did not confirm the isolated profile and account.")
	}
	admit := func(effect func() error) error {
		if sink.toolAttempted() {
			return errQuotaCheckUnsupported
		}
		return plan.Admit(native, func() error {
			if !recheck() {
				return errAntigravitySidecarReceipt
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return effect()
		})
	}
	meta := antigravitySidecarAllocationParams(*a)
	method := "session/new"
	params := map[string]any{"cwd": as.cmd.Dir, "mcpServers": []any{}, "_meta": map[string]any{"chuckSidecar": meta}}
	if native {
		method = "session/fork"
		params["sessionId"] = a.Allocation.Source
		meta["expectedHead"] = plan.SourceCut
	}
	raw, err := as.transport.CallBeforeWrite(ctx, method, params, func() error {
		return admit(beforeAllocation)
	})
	if err != nil {
		return callFailure(err)
	}
	child, proof := historySessionID(raw), readAntigravitySidecarEvidence(raw)
	if !proof.owns(q, *a, child) {
		return fail(SidecarUnavailable, "Antigravity did not prove ownership of a private session.")
	}
	if err := plan.RecordChild(*a, child); err != nil {
		return callFailure(err)
	}
	a.Allocation.Child = child
	if native && !proof.provesCut(plan.SourceCut, child) {
		return fail(SidecarUnavailable, "Antigravity did not prove the complete native context and independent lifetime.")
	}
	modelID, _, _ := as.adapter.SessionConfigIDs()
	launch := LaunchSpec{BackendType: spec.Selection.BackendType, ModelID: spec.Selection.ModelID,
		ProviderSource: spec.Selection.ProviderSource, ProviderExecutable: spec.Selection.ProviderExecutable}
	if err := applyAntigravityModel(ctx, as, launch, child, modelID, decodeSessionConfigOptions(raw)); err != nil {
		return fail(SidecarUnavailable, "Antigravity did not apply the originating model.")
	}
	check := antigravitySidecarAllocationParams(*a)
	check["sessionId"] = child
	inspect := func() (antigravitySidecarEvidence, bool) {
		raw, err := as.transport.Call(ctx, "_chuck/sidecarInspect", check)
		p := readAntigravitySidecarEvidence(raw)
		return p, err == nil && historySessionID(raw) == child && p.owns(q, *a, child) && p.Effective == spec.Selection.ModelID
	}
	proof, confirmed := inspect()
	if !confirmed {
		return fail(SidecarUnavailable, "Antigravity did not confirm the session profile, account and exact effective model.")
	}
	if native && !proof.provesCut(plan.SourceCut, child) {
		return fail(SidecarStale, "Antigravity's source head changed before the native prompt.")
	}
	prompt := spec.Instructions
	if spec.Input != "" {
		prompt += "\n\n" + spec.Input
	}
	raw, err = as.transport.CallBeforeWrite(ctx, "session/prompt", map[string]any{"sessionId": child,
		"prompt": []map[string]any{{"type": "text", "text": prompt}}}, func() error {
		err := admit(func() error {
			if err := plan.VerifyChild(*a); err != nil {
				return err
			}
			sink.mu.Lock()
			defer sink.mu.Unlock()
			if sink.tool {
				return errQuotaCheckUnsupported
			}
			sink.sessionID = child
			return nil
		})
		// After admission the pipe may have received a partial or complete
		// frame even if the request returns an error or no terminal result.
		out.promptMayHaveRun = err == nil
		return err
	})
	if sink.toolAttempted() {
		return fail(SidecarIsolation, "Antigravity attempted a tool or permission the sidecar does not offer.")
	}
	if err != nil {
		return callFailure(err)
	}
	result := sidecarPromptResult(spec.Selection.BackendType, out, raw, nil, sink)
	if native && result.Status == SidecarSucceeded {
		proof, confirmed := inspect()
		if !confirmed || !proof.provesCut(plan.SourceCut, child) {
			out.nativeResultFenced = !spec.Revalidate(true) && spec.Revalidate(false)
			return fail(SidecarStale, "Antigravity could not revalidate the native context at completion.")
		}
	}
	return result
}

func antigravitySidecarAllocationParams(a state.SidecarCleanup) map[string]any {
	return map[string]any{"version": 1, "allocationId": a.Session, "sourceSessionId": a.Allocation.Source, "route": a.Allocation.Route}
}

// disposeAntigravitySidecar uses an allocation-correlated terminal lookup.
// Settled is a tombstone, including a definitive no-allocation decision:
// the qualified adapter guarantees the allocation cannot appear afterward.
func disposeAntigravitySidecar(ctx context.Context, as *agentState, q AntigravitySidecarQualification,
	a state.SidecarCleanup, recordChild func(state.SidecarCleanup, string) error) bool {
	params := antigravitySidecarAllocationParams(a)
	raw, err := as.transport.Call(ctx, "_chuck/sidecarLookup", params)
	proof := readAntigravitySidecarEvidence(raw)
	if err != nil || !proof.matches(q, a) {
		return false
	}
	if proof.Settled {
		return !proof.Owned && historySessionID(raw) == ""
	}
	child := historySessionID(raw)
	if !proof.owns(q, a, child) || recordChild(a, child) != nil {
		return false
	}
	params["sessionId"] = child
	raw, err = as.transport.Call(ctx, "_chuck/sidecarDispose", params)
	proof = readAntigravitySidecarEvidence(raw)
	return err == nil && proof.matches(q, a) && proof.Settled && !proof.Owned && historySessionID(raw) == ""
}

// CleanupAntigravitySidecar reconciles one allocation under its creating
// binding. It can inspect or dispose, and never rebuilds an allocation.
func (c *ChatRuntime) CleanupAntigravitySidecar(ctx context.Context, owner string, a state.SidecarCleanup,
	selection func() (QuotaCheckSpec, error), update func(state.SidecarCleanup, state.SidecarAllocation) error,
	recordChild func(state.SidecarCleanup, string) error) error {
	p := a.Allocation
	if p == nil || !validScratchOwner(owner) || filepath.Dir(p.Scratch) != filepath.Clean(os.TempDir()) ||
		!strings.HasPrefix(filepath.Base(p.Scratch), antigravitySidecarScratch+owner+"-") {
		return errors.New("Antigravity allocation ownership is unavailable")
	}
	if err := stopRecordedSidecar(p.PID, p.Birth); err != nil {
		return err
	}
	if p.BeforeAllocation {
		return os.RemoveAll(p.Scratch)
	}
	cwd := p.Scratch + "-reconcile"
	if previous := p.Recovery; previous != nil {
		if previous.Scratch != cwd {
			return errors.New("Antigravity reconciliation scratch ownership is unavailable")
		}
		if err := stopRecordedSidecar(previous.PID, previous.Birth); err != nil {
			return err
		}
		if err := os.RemoveAll(previous.Scratch); err != nil {
			return err
		}
	}
	sel, err := selection()
	if err != nil {
		return err
	}
	if p.ModelID != sel.ModelID {
		return errAntigravitySidecarReceipt
	}
	ad, err := c.adapterFor(sel.BackendType)
	if err != nil {
		return err
	}
	cmd, err := c.isolatedCommand(ad, sel, cwd)
	if err != nil {
		return err
	}
	binding, q := c.antigravitySidecarBinding(sel, p.Route, cmd)
	if binding == "" || binding != p.Binding {
		return errAntigravitySidecarReceipt
	}
	next := *p
	next.Recovery = &state.SidecarLocalProcess{Scratch: cwd}
	if err := update(a, next); err != nil {
		return err
	}
	a.Allocation = &next
	sink := &sidecarSink{provider: sel.BackendType}
	recheck := func() bool {
		current, _ := c.antigravitySidecarBinding(sel, p.Route, cmd)
		return current == binding
	}
	as, birth, err := startOwnedAntigravitySidecar(cmd, sel.AntigravityBundleDigest, ad, sink, func(pid int, birth state.ProcessProof) error {
		started := next
		started.Recovery = &state.SidecarLocalProcess{Scratch: cwd, PID: pid, Birth: birth}
		if err := update(a, started); err != nil {
			return err
		}
		a.Allocation = &started
		return nil
	}, func() bool { return ctx.Err() == nil && recheck() })
	cleanupCtx, cancel := context.WithTimeout(ctx, QuotaCheckCleanupGrace)
	defer cancel()
	disposed := err == nil && recheck() && initializeAntigravitySidecar(cleanupCtx, as, q, p.Route, "") && recheck() &&
		disposeAntigravitySidecar(cleanupCtx, as, q, a, recordChild)
	if !stopOwnedAntigravitySidecar(as, birth) {
		return errors.New("Antigravity reconciliation process is still owed")
	}
	if err := os.RemoveAll(cwd); err != nil {
		return err
	}
	if !disposed {
		return errors.New("Antigravity allocation disposal is unconfirmed")
	}
	return os.RemoveAll(p.Scratch)
}

func stopRecordedSidecar(pid int, birth state.ProcessProof) error {
	// A reserved scratch with no recorded PID could only have started the
	// bootstrap. Its gate cannot have opened, and dies with the owner pipe.
	if pid == 0 && birth.IsZero() {
		return nil
	}
	if pid <= 0 || birth.IsZero() {
		return errors.New("Antigravity sidecar process identity is unavailable")
	}
	return StopRecordedProcess(pid, birth, StopGrace)
}
