package application

import (
	"context"
	"errors"
	"time"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/daemon/internal/application/internal/configstore"
	"sidravia/internal/daemon/internal/application/internal/configstore/credentialstore"
)

// automaticLoginFailure keeps internal error identity without echoing its text.
type automaticLoginFailure struct{ cause error }

func (*automaticLoginFailure) Error() string         { return "automatic_login_failed" }
func (failure *automaticLoginFailure) Unwrap() error { return failure.cause }

type automaticLoginIntent struct {
	id      connectionconfig.ID
	version string
}

// Recheck the same still-enabled configuration under the normal start gate
// after waking. An edit or a different auto-login selection ends this intent.
func (application *Application) attemptAutomaticLogin(ctx context.Context, expected *automaticLoginIntent) (*automaticLoginIntent, error) {
	application.operationMu.Lock()
	defer application.operationMu.Unlock()
	if application.maintenanceActive.Load() {
		return nil, nil
	}
	configurations, err := application.catalog.List(ctx)
	if err != nil {
		return nil, &automaticLoginFailure{cause: err}
	}
	var id connectionconfig.ID
	for _, configuration := range configurations {
		if configuration.AutoLogin {
			id = configuration.ConfigurationID
			break
		}
	}
	if id == "" || expected != nil && expected.id != id {
		return nil, nil
	}
	if expected != nil {
		version, err := application.catalog.Version(ctx, id)
		if err != nil {
			return nil, &automaticLoginFailure{cause: err}
		}
		if version != expected.version {
			return nil, nil
		}
	}
	if _, err := application.startConfigurationAuthentication(ctx, id); err != nil {
		if !retryableCredentialRead(err) {
			return nil, &automaticLoginFailure{cause: err}
		}
		if expected != nil {
			return expected, &automaticLoginFailure{cause: err}
		}
		version, versionErr := application.catalog.Version(ctx, id)
		if versionErr != nil {
			return nil, &automaticLoginFailure{cause: errors.Join(err, versionErr)}
		}
		return &automaticLoginIntent{id: id, version: version}, &automaticLoginFailure{cause: err}
	}
	return nil, nil
}

func (runtime *Runtime) PerformAutomaticLogin(ctx context.Context) error {
	intent, err := runtime.application.attemptAutomaticLogin(ctx, nil)
	delay := time.Second
	for intent != nil && retryableCredentialRead(err) {
		change := runtime.application.catalog.WaitCredentialChange(ctx, intent.id, intent.version)
		if ctx.Err() != nil || errors.Is(change, configstore.ErrVersionConflict) {
			return nil
		}
		if change == nil {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		intent, err = runtime.application.attemptAutomaticLogin(ctx, intent)
		delay = min(2*delay, time.Minute)
	}
	return err
}

func retryableCredentialRead(err error) bool {
	return errors.Is(err, credentialstore.CodeLocked) ||
		errors.Is(err, credentialstore.CodeUnavailable) ||
		errors.Is(err, credentialstore.CodeNoProvider) ||
		errors.Is(err, credentialstore.CodeTimeout)
}

// AutomaticLoginFailureCode returns only the stable credential code for daemon
// diagnostics; raw provider errors never reach the log.
func AutomaticLoginFailureCode(err error) string {
	if failure := credentialRequestError(err); failure != nil {
		return failure.Code
	}
	return ""
}
