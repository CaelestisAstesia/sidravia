package application

import (
	"context"
	"errors"
	"time"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/ipc/contract"
)

// automaticLoginFailure keeps internal error identity without echoing its text.
type automaticLoginFailure struct{ cause error }

func (*automaticLoginFailure) Error() string         { return "automatic_login_failed" }
func (failure *automaticLoginFailure) Unwrap() error { return failure.cause }

type automaticLoginIntent struct {
	id             connectionconfig.ID
	version        string
	policyRevision uint64
}

// Capture the startup target before publishing the IPC endpoint.
func (application *Application) captureAutomaticLogin(ctx context.Context) (*automaticLoginIntent, error) {
	id, revision := application.catalog.AutomaticLoginTarget()
	if id == "" {
		return nil, nil
	}
	version, err := application.catalog.Version(ctx, id)
	if err != nil {
		return nil, &automaticLoginFailure{cause: err}
	}
	return &automaticLoginIntent{id: id, version: version, policyRevision: revision}, nil
}

// Recheck the same still-enabled configuration under the normal start gate
// after waking. An edit or a different auto-login selection ends this intent.
func (application *Application) attemptAutomaticLogin(ctx context.Context, expected *automaticLoginIntent) (*automaticLoginIntent, string, error) {
	application.operationMu.Lock()
	defer application.operationMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, "", &automaticLoginFailure{cause: err}
	}
	if application.maintenanceActive.Load() {
		return nil, "", nil
	}
	id, revision := application.catalog.AutomaticLoginTarget()
	if id == "" || expected != nil && (expected.id != id || expected.policyRevision != revision) {
		return nil, "", nil
	}
	if expected != nil {
		if application.issues.credential == (startupCredentialIssue{intent: *expected}) {
			// A successful manual start consumed the waiting startup intent.
			return nil, "", nil
		}
		version, err := application.catalog.Version(ctx, id)
		if err != nil {
			return nil, "", &automaticLoginFailure{cause: err}
		}
		if version != expected.version {
			return nil, "", nil
		}
	}
	result, err := application.startConfigurationAuthentication(ctx, id)
	if expected != nil {
		issue := startupCredentialIssue{}
		if failure := credentialRequestError(err); failure != nil &&
			contract.IsStartupCredentialIssueCode(failure.Code) && ctx.Err() == nil {
			issue = startupCredentialIssue{intent: *expected, code: credentialstore.Code(failure.Code)}
		}
		application.setStartupCredentialIssue(issue)
	}
	if err != nil {
		if !retryableCredentialRead(err) {
			return nil, "", &automaticLoginFailure{cause: err}
		}
		if expected != nil {
			return expected, "", &automaticLoginFailure{cause: err}
		}
		version, versionErr := application.catalog.Version(ctx, id)
		if versionErr != nil {
			return nil, "", &automaticLoginFailure{cause: errors.Join(err, versionErr)}
		}
		return &automaticLoginIntent{id: id, version: version, policyRevision: revision}, "", &automaticLoginFailure{cause: err}
	}
	return nil, result.Outcome, nil
}

// AutomaticLoginCredentialEvent carries only a phase and a stable reason code.
// A resubmission means the application accepted the start request.
type AutomaticLoginCredentialEvent struct {
	Phase      string
	ReasonCode string
}

func (runtime *Runtime) PerformAutomaticLogin(ctx context.Context, observe func(AutomaticLoginCredentialEvent)) error {
	if runtime.startupLogin == nil {
		return nil
	}
	intent, _, err := runtime.application.attemptAutomaticLogin(ctx, runtime.startupLogin)
	if intent == nil {
		return err
	}
	report := func(phase, reason string) {
		if observe != nil {
			observe(AutomaticLoginCredentialEvent{Phase: phase, ReasonCode: reason})
		}
	}
	report("waiting", string(credentialWaitReason(err)))
	delay := time.Second
	for intent != nil && retryableCredentialRead(err) {
		change := runtime.application.catalog.WaitCredentialChange(ctx, intent.id, intent.version)
		if ctx.Err() != nil {
			report("abandoned", "canceled")
			return nil
		}
		if errors.Is(change, configstore.ErrVersionConflict) {
			report("abandoned", "configuration_changed")
			return nil
		}
		if change == nil {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			report("abandoned", "canceled")
			return nil
		case <-timer.C:
		}
		var outcome string
		intent, outcome, err = runtime.application.attemptAutomaticLogin(ctx, intent)
		switch outcome {
		case SessionStartCreated, SessionStartResumed:
			report("resubmitted", "")
		case SessionStartAlreadyRunning:
			report("already_running", "")
		case "":
			if intent == nil && err == nil {
				report("abandoned", "intent_not_active")
			}
		}
		delay = min(2*delay, time.Minute)
	}
	return err
}

func retryableCredentialRead(err error) bool {
	return credentialWaitReason(err) != ""
}

func credentialWaitReason(err error) credentialstore.Code {
	for _, code := range []credentialstore.Code{
		credentialstore.CodeLocked, credentialstore.CodeUnavailable,
		credentialstore.CodeNoProvider, credentialstore.CodeTimeout,
	} {
		if errors.Is(err, code) {
			return code
		}
	}
	return ""
}

// AutomaticLoginFailureCode returns only the stable credential code for daemon
// diagnostics; raw provider errors never reach the log.
func AutomaticLoginFailureCode(err error) string {
	if failure := credentialRequestError(err); failure != nil {
		return failure.Code
	}
	return ""
}
