package application

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"

	"sidravia/internal/ipc/contract"
)

// Accessed under operationMu. The catalog owns the persisted flags; this
// projection tracks the lifetime of an actionable ordinary-start conflict.
type loginConflict struct {
	ids      []string
	revision uint64
	logger   *slog.Logger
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
	c := &app.loginConflict
	if slices.Equal(ids, c.ids) {
		return
	}
	phase := "changed"
	if len(ids) == 0 {
		phase = "resolved"
	} else if len(c.ids) == 0 {
		phase = "opened"
	}
	c.ids = ids
	c.revision++
	if c.logger != nil {
		c.logger.Info("自动登录配置冲突状态变化", "event", "configuration_issue_changed", "reason_code", contract.ErrorCodeConfigurationAutoLoginConflict, "phase", phase, "configuration_count", len(ids), "revision", c.revision)
	}
}

func (app *Application) readIssues(payload json.RawMessage) (json.RawMessage, *contract.Error) {
	if contract.DecodeEmptyPayload(payload) != nil {
		return nil, invalidArgumentError()
	}
	app.operationMu.Lock()
	defer app.operationMu.Unlock()
	c := app.loginConflict
	result := contract.DaemonIssuesResult{Revision: c.revision, Issues: []contract.DaemonIssue{}}
	if len(c.ids) > 0 {
		result.Issues = append(result.Issues, contract.DaemonIssue{Code: contract.ErrorCodeConfigurationAutoLoginConflict, ConfigurationIDs: c.ids})
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, sessionError(err)
	}
	return data, nil
}
