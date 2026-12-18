package application

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"

	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/ipc/contract"
)

// Accessed under operationMu. The catalog owns the persisted flags and
// credentials; these issue facts describe the outcomes of startup.
type daemonIssues struct {
	conflictIDs []string
	credential  startupCredentialIssue
	revision    uint64
	logger      *slog.Logger
}

type startupCredentialIssue struct {
	intent automaticLoginIntent
	// An empty code with a current intent means a manual start consumed it.
	code credentialstore.Code
}

func (app *Application) automaticLoginIDs(ctx context.Context) ([]string, error) {
	configs, err := app.catalog.List(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, cfg := range configs {
		if cfg.AutoLogin {
			ids = append(ids, string(cfg.ConfigurationID))
		}
	}
	return ids, nil
}
func (app *Application) refreshLoginConflict(ctx context.Context) error {
	if app.catalog.HasOrdinaryAutomation() {
		app.setLoginConflict(nil)
		return nil
	}
	ids, err := app.automaticLoginIDs(ctx)
	if err != nil {
		return err
	}
	if len(ids) < 2 {
		ids = nil
	}
	app.setLoginConflict(ids)
	return nil
}

func (app *Application) setLoginConflict(ids []string) {
	c := &app.issues
	if slices.Equal(ids, c.conflictIDs) {
		return
	}
	phase := "changed"
	if len(ids) == 0 {
		phase = "resolved"
	} else if len(c.conflictIDs) == 0 {
		phase = "opened"
	}
	c.conflictIDs = ids
	c.revision++
	if c.logger != nil {
		c.logger.Info("自动登录配置冲突状态变化", "event", "configuration_issue_changed", "reason_code", contract.ErrorCodeConfigurationAutoLoginConflict, "phase", phase, "configuration_count", len(ids), "revision", c.revision)
	}
}

func (app *Application) setStartupCredentialIssue(issue startupCredentialIssue) {
	if app.issues.credential != issue {
		app.issues.credential = issue
		app.issues.revision++
	}
}

func (app *Application) readIssues(ctx context.Context, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	if contract.DecodeEmptyPayload(payload) != nil {
		return nil, invalidArgumentError()
	}
	app.operationMu.Lock()
	defer app.operationMu.Unlock()
	if issue := app.issues.credential; issue.code != "" {
		target, revision := app.catalog.AutomaticLoginTarget()
		version, err := app.catalog.Version(ctx, issue.intent.id)
		if ctx.Err() != nil {
			return nil, sessionError(ctx.Err())
		}
		if err != nil || target != issue.intent.id || revision != issue.intent.policyRevision || version != issue.intent.version {
			app.setStartupCredentialIssue(startupCredentialIssue{})
		}
	}
	c := app.issues
	result := contract.DaemonIssuesResult{Revision: c.revision, Issues: []contract.DaemonIssue{}}
	if len(c.conflictIDs) > 0 {
		result.Issues = append(result.Issues, contract.DaemonIssue{Code: contract.ErrorCodeConfigurationAutoLoginConflict, ConfigurationIDs: c.conflictIDs})
	}
	if c.credential.code != "" {
		result.Issues = append(result.Issues, contract.DaemonIssue{
			Code: string(c.credential.code), ConfigurationIDs: []string{string(c.credential.intent.id)},
		})
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, sessionError(err)
	}
	return data, nil
}
