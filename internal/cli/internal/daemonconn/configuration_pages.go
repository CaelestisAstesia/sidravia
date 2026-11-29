package daemonconn

import (
	"context"
	"encoding/json"
	"errors"

	"sidravia/internal/cli/internal/terminal"
	"sidravia/internal/ipc/contract"
)

// ReadConfigurations consumes one catalog generation under the caller's deadline.
func ReadConfigurations(ctx context.Context, connection Client) (contract.ConfigurationListResult, error) {
	var result contract.ConfigurationListResult
	seen := make(map[string]bool)
	cursor := ""
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		payload, err := json.Marshal(contract.ConfigurationListPayload{Cursor: cursor})
		if err != nil {
			return result, err
		}
		raw, err := query(ctx, connection, contract.MethodConfigurationList, payload)
		if err != nil {
			return result, err
		}
		page, err := contract.DecodeConfigurationListResult(raw)
		if err != nil {
			return result, terminal.Failure("解码配置列表", err)
		}
		result.StorageProtection = page.StorageProtection
		result.Configurations = append(result.Configurations, page.Configurations...)
		cursor = page.NextCursor
		if cursor == "" {
			return result, nil
		}
		if seen[cursor] {
			return result, errors.New("配置列表分页结果无效")
		}
		seen[cursor] = true
	}
}
