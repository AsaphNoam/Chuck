package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// providerInstallGuidance is the official installation entry point for each
// provider; Chuck never installs or updates a provider itself (FS-09.R77).
var providerInstallGuidance = map[string]string{
	"claude":      "https://code.claude.com/docs/en/setup",
	"codex":       "https://developers.openai.com/codex/cli",
	"antigravity": "https://antigravity.google",
}

// providerLaunchLayer resolves the provider before any launch side effect and
// returns the final child-env layer that pins the adapter to the selected
// executable, overwriting every inherited/backend/model override value so
// nothing can redirect the child (TS-04.R75). Other backend types get nil.
func providerLaunchLayer(be config.Backend, model config.Model) (map[string]string, providerexec.Selection, *runtime.APIError) {
	sel, ok := providerexec.ForBackend(be, model)
	if !ok {
		return nil, providerexec.Selection{}, nil
	}
	if ae := providerSelectionError(sel); ae != nil {
		return nil, sel, ae
	}
	return sel.Overlay(), sel, nil
}

// providerSelectionError maps an unusable selection to its typed, source-aware
// error (FS-09.R77, TS-04.R76). Guidance names a repair; it never switches the
// source, installs anything, or retries.
func providerSelectionError(sel providerexec.Selection) *runtime.APIError {
	if sel.Available() {
		return nil
	}
	p := sel.Provider
	var code, msg string
	switch sel.State {
	case providerexec.StateMissing:
		code = runtime.CodeProviderExecutableMissing
		if p.ID == "antigravity" {
			msg = fmt.Sprintf("%s (`%s`) is not installed or not on Chuck's PATH. Install it (%s), run `chuck auth %s` in a terminal, then retry.", p.Name, p.Command, providerInstallGuidance[p.ID], p.ID)
		} else if sel.Source == providerexec.SourceDetected {
			msg = fmt.Sprintf("%s is not installed or not on Chuck's PATH. Install it (%s) or set its executable path in Settings.", p.Name, providerInstallGuidance[p.ID])
		} else {
			msg = fmt.Sprintf("The %s executable set by %s (%s) was not found. Fix or clear that path in Settings.", p.Name, overrideLabel(sel), sel.Override)
		}
	default:
		code = runtime.CodeProviderExecutableInvalid
		msg = fmt.Sprintf("The %s executable set by %s (%s) is not usable. Use an absolute path or a command name.", p.Name, overrideLabel(sel), sel.Override)
		if sel.Problem != "" {
			msg = sel.Problem
			if sel.Source != providerexec.SourceDetected {
				msg = overrideLabel(sel) + ": " + msg
			}
		}
	}
	ae := apiError(code, msg)
	ae.Details = map[string]any{"provider": p.ID, "source": sel.Source}
	if sel.Path != "" {
		ae.Details["path"] = sel.Path
	}
	return ae
}

func overrideLabel(sel providerexec.Selection) string {
	switch sel.Source {
	case providerexec.SourceModel:
		return "this model's " + sel.Provider.EnvKey
	case providerexec.SourceBackend:
		return "this backend's " + sel.Provider.EnvKey
	default:
		return "the dashboard environment's " + sel.Provider.EnvKey
	}
}

// providerIncompatibleError maps a recognized provider-version incompatibility
// to its typed envelope with the selected source and parsed versions as
// details (TS-04.R76).
func providerIncompatibleError(err error) *runtime.APIError {
	ae := apiError(runtime.CodeProviderIncompatible, err.Error())
	var missingAppServer *runtime.CodexAppServerUnavailableError
	if errors.As(err, &missingAppServer) {
		ae.Details = map[string]any{"provider": "codex", "operation": "app-server", "source": missingAppServer.Source}
		return ae
	}
	ae.Details = map[string]any{"provider": "claude"}
	var tooOld *runtime.ProviderTooOldError
	if errors.As(err, &tooOld) {
		ae.Details["version"], ae.Details["required_version"] = tooOld.Have, tooOld.Need
		if tooOld.Source != "" {
			ae.Details["source"] = tooOld.Source
		}
	}
	return ae
}

// startSettingRefusal distinguishes a known startup rejection from a lost reply.
func startSettingRefusal(err error) *runtime.APIError {
	if errors.Is(err, runtime.ErrSettingUnavailable) || errors.Is(err, runtime.ErrSettingUnsupported) ||
		errors.Is(err, runtime.ErrSettingRejected) || errors.Is(err, runtime.ErrSettingIgnored) {
		return apiError(runtime.CodeProviderSettingRefused, err.Error()+". Review this backend's model and settings, then retry.")
	}
	return apiError(runtime.CodeRuntimeStartFailed, err.Error())
}

// providerErrorCodes are the envelopes that can name a desktop executable path.
var providerErrorCodes = map[string]bool{
	runtime.CodeProviderExecutableMissing: true,
	runtime.CodeProviderExecutableInvalid: true,
	runtime.CodeProviderIncompatible:      true,
	runtime.CodeProviderSettingRefused:    true,
}

// remoteProviderError rewrites a provider error envelope for the phone: no
// path, no desktop-only repair, just what happened and that the repair is in
// desktop Settings (TS-04.R76, FS-09.R74). Other bodies pass through.
func remoteProviderError(body []byte) []byte {
	var env struct {
		Error *runtime.APIError `json:"error"`
	}
	if json.Unmarshal(body, &env) != nil || env.Error == nil || !providerErrorCodes[env.Error.Code] {
		return body
	}
	details := map[string]any{}
	for _, key := range []string{"provider", "source", "version", "required_version", "operation"} {
		if v, ok := env.Error.Details[key]; ok {
			details[key] = v
		}
	}
	name := "The provider"
	switch details["provider"] {
	case "claude":
		name = "Claude Code"
	case "codex":
		name = "Codex"
	case "antigravity":
		name = "Antigravity CLI"
	}
	var msg string
	switch env.Error.Code {
	case runtime.CodeProviderSettingRefused:
		msg = fmt.Sprintf("The provider could not apply a required setting. Review this backend's model and settings in Chuck on the %s, then retry.", hostNoun)
	case runtime.CodeProviderExecutableMissing:
		if details["source"] == providerexec.SourceDetected {
			msg = fmt.Sprintf("%s was not found on the %s. Install it there, recheck it in Chuck Settings, then retry.", name, hostNoun)
			break
		}
		fallthrough
	case runtime.CodeProviderExecutableInvalid:
		switch details["source"] {
		case providerexec.SourceAmbient, providerexec.SourceBackend, providerexec.SourceModel:
			msg = fmt.Sprintf("The path configured for %s is unusable on the %s. Fix or clear the override in Chuck Settings on the %[2]s, then retry.", name, hostNoun)
		default:
			msg = fmt.Sprintf("%s is unavailable on the %s. Check it in Chuck Settings on the %[2]s, then retry.", name, hostNoun)
		}
	case runtime.CodeProviderIncompatible:
		subject := name + " on the " + hostNoun
		repair := "Update " + name + " on the " + hostNoun + ", then retry."
		msg = fmt.Sprintf("%s is too old for this request. %s", subject, repair)
		if details["provider"] == "codex" && details["operation"] == "app-server" {
			msg = fmt.Sprintf("%s does not support app-server. %s", subject, repair)
		}
		if have, need := details["version"], details["required_version"]; have != nil && need != nil {
			msg = fmt.Sprintf("%s is %v; this request needs %v or newer. %s", subject, have, need, repair)
		}
	}
	env.Error.Message, env.Error.Details = msg, details
	out, err := json.Marshal(env)
	if err != nil {
		return body
	}
	return append(out, '\n')
}

// remoteErrorWriter buffers only error responses so remoteProviderError can
// rewrite them; successful responses and streams pass straight through.
type remoteErrorWriter struct {
	http.ResponseWriter
	status int
	buf    *bytes.Buffer
}

func (w *remoteErrorWriter) WriteHeader(code int) {
	if code >= 400 && w.buf == nil {
		w.status, w.buf = code, &bytes.Buffer{}
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *remoteErrorWriter) Write(b []byte) (int, error) {
	if w.buf != nil {
		return w.buf.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *remoteErrorWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok && w.buf == nil {
		f.Flush()
	}
}

func (w *remoteErrorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// remoteProviderErrorFilter applies remoteProviderError to every phone route.
func remoteProviderErrorFilter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &remoteErrorWriter{ResponseWriter: w}
		next.ServeHTTP(rw, r)
		if rw.buf == nil {
			return
		}
		body := remoteProviderError(rw.buf.Bytes())
		w.Header().Del("Content-Length")
		w.WriteHeader(rw.status)
		_, _ = w.Write(body)
	})
}
