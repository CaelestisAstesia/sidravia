package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/auth"
	"sidravia/internal/connection/auth/protocol"
	"sidravia/internal/connection/environment"
	profilecatalog "sidravia/internal/connection/profile/catalog"
	"sidravia/internal/daemon/internal/application/internal/configstore"
	"sidravia/internal/daemon/internal/application/internal/configstore/credentialstore"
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
	application *Application
	ipc         *ipcDispatcher
}

func Open(
	ctx context.Context,
	store securefile.SensitiveStore,
	paths Paths,
	protocols *protocol.AuthenticationProtocolRegistry,
	host environment.SystemHostInformation,
	dependencies supervisor.Dependencies,
	version, buildID string,
	options launchcontract.Options,
) (*Runtime, error) {
	// Secure configuration-root preparation must precede profile traversal.
	var configurations *configstore.Catalog
	var err error
	if paths.CredentialLayout != nil {
		// Formal releases initialize their own protected catalog. Alpha files
		// are left in place for the user without reading or importing them.
		path := filepath.Join(filepath.Dir(paths.Configurations), "configurations-v5.json")
		configurations, err = configstore.OpenCatalogWithCredentials(ctx, store, path, credentialstore.New(*paths.CredentialLayout))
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

	sessions := supervisor.New(dependencies)
	resolver, err := newAuthenticationResolver(configurations, profiles, protocols, host)
	if err != nil {
		return nil, closeOnOpenFailure(sessions, fmt.Errorf("sidraviad: create resolver: %w", err))
	}
	application, err := newApplication(configurations, profiles, resolver, sessions)
	if err != nil {
		return nil, closeOnOpenFailure(sessions, fmt.Errorf("sidraviad: create application: %w", err))
	}
	return &Runtime{application: application, ipc: newIPCDispatcher(application, version, buildID, options, openMaintenanceCoordinator)}, nil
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

func (runtime *Runtime) Close() error { return runtime.application.supervisor.Close() }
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
