package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/auth"
	"sidravia/internal/connection/auth/protocol"
	"sidravia/internal/connection/configstore"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/connection/environment"
	profilecatalog "sidravia/internal/connection/profile/catalog"
	"sidravia/internal/daemon/internal/supervisor"
	"sidravia/internal/document/securefile"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
)

type Paths struct {
	Configurations   string
	Profiles         string
	CredentialLayout *productlayout.Layout
}

// Runtime is the application surface for the daemon composition. Configuration
// storage, credential resolution and typed mutations stay inside application.
type Runtime struct {
	application  *Application
	ipc          *ipcDispatcher
	startupLogin *automaticLoginIntent
}

func Open(
	ctx context.Context,
	store securefile.SensitiveStore,
	paths Paths,
	protocols *protocol.AuthenticationProtocolRegistry,
	host environment.SystemHostInformation,
	dependencies supervisor.Dependencies,
	version, buildID string,
	options launchcontract.Options, logger *slog.Logger,
) (*Runtime, error) {
	// Secure configuration-root preparation must precede profile traversal.
	var configurations *configstore.Catalog
	var err error
	if options.OwnedByWindowsService() {
		// The SCM host pins the private directory through shutdown. Never
		// select the user catalog or its plaintext fallback in this mode.
		service := paths.CredentialLayout
		if options.Validate() != nil || service == nil || service.Mode != productlayout.ModeInstalled ||
			!service.Namespace.IsProduction() || service.ConfigurationsPath != paths.Configurations ||
			service.InstitutionProfilesDirectory != paths.Profiles {
			return nil, fmt.Errorf("sidraviad: invalid Windows service data layout: %w", launchcontract.ErrInvalidOptions)
		}
		configurations, err = configstore.OpenActiveCatalog(ctx, store, *service, credentialstore.New(*service), true)
	} else if paths.CredentialLayout != nil {
		if paths.CredentialLayout.ConfigurationsPath != paths.Configurations {
			return nil, fmt.Errorf("sidraviad: inconsistent credential layout")
		}
		configurations, err = configstore.OpenActiveCatalog(ctx, store, *paths.CredentialLayout, credentialstore.New(*paths.CredentialLayout), false)
	} else {
		configurations, err = configstore.OpenCatalog(ctx, store, paths.Configurations)
	}
	if err != nil {
		return nil, fmt.Errorf("sidraviad: open catalog: %w", err)
	}
	profiles, err := profilecatalog.LoadProfileCatalogFromDirectory(ctx, paths.Profiles, auth.ValidateInstitution)
	if err != nil {
		return nil, fmt.Errorf("sidraviad: load profiles: %w", err)
	}

	dependencies.MultiSession = options.SessionMode == contract.SessionMulti
	sessions := supervisor.New(dependencies)
	resolver, err := newAuthenticationResolver(configurations, profiles, protocols, host)
	if err != nil {
		return nil, closeOnOpenFailure(sessions, fmt.Errorf("sidraviad: create resolver: %w", err))
	}
	application, err := newApplication(configurations, profiles, resolver, sessions)
	if err != nil {
		return nil, closeOnOpenFailure(sessions, fmt.Errorf("sidraviad: create application: %w", err))
	}
	application.multiSession = dependencies.MultiSession
	application.issues.logger = logger
	var startupLogin *automaticLoginIntent
	if !application.multiSession {
		if err := application.refreshLoginConflict(ctx); err != nil {
			return nil, closeOnOpenFailure(sessions, err)
		}
		if !options.SkipAutoLogin {
			startupLogin, err = application.captureAutomaticLogin(ctx)
			if err != nil {
				return nil, closeOnOpenFailure(sessions, err)
			}
		}
	}
	return &Runtime{application: application, startupLogin: startupLogin, ipc: newIPCDispatcher(application, version, buildID, options, openMaintenanceCoordinator)}, nil
}

func (runtime *Runtime) HandleIPC(ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	return runtime.ipc.handle(ctx, method, payload)
}

func (runtime *Runtime) SubscribeStateEvents(ctx context.Context) (contract.StateBootstrap, contract.StateEventStream, error) {
	return runtime.application.SubscribeStateEvents(ctx)
}

func (runtime *Runtime) ApplySystemNetworkSnapshot(ctx context.Context, snapshot environment.Snapshot) error {
	return runtime.application.ApplySystemNetworkSnapshot(ctx, snapshot)
}

// RecoverCredentials owns the daemon lifetime of the durable cleanup queue.
func (runtime *Runtime) RecoverCredentials(ctx context.Context) error {
	catalog := runtime.application.catalog
	wake := catalog.CredentialCleanupWake()
	if wake == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		}
		for delay := time.Second; ; delay = min(delay*2, time.Minute) {
			err := catalog.RecoverCredentials(ctx)
			if ctx.Err() != nil {
				return nil
			}
			if !errors.Is(err, configstore.ErrCredentialCleanupPending) {
				if err != nil {
					return err
				}
				break
			}
			// A notification is a hint. Even if the provider reports an
			// immediate event (e.g. an uncertain item is still absent), rate
			// limit network/session calls until there is progress.
			_ = catalog.WaitForCredentialCleanupChange(ctx)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
		}
	}
}

func (runtime *Runtime) Close() error {
	runtime.ipc.cancelMemberOperations()
	return runtime.application.supervisor.Close()
}
func (runtime *Runtime) Wait() {
	runtime.application.supervisor.Wait()
	runtime.ipc.close()
}

func closeOnOpenFailure(sessions *supervisor.Supervisor, cause error) error {
	closeErr := sessions.Close()
	sessions.Wait()
	if closeErr != nil {
		return errors.Join(cause, fmt.Errorf("sidraviad: supervisor close after composition failure: %w", closeErr))
	}
	return cause
}
