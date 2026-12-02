package contract

import (
	"errors"
	connectionconfig "sidravia/internal/connection/config"
)

const MethodDaemonIssues = "daemon.issues"
const ErrorCodeExplicitBindingRequired = "explicit_binding_required"
const ErrorCodeStopBeforeBindingChange = "stop_before_binding_change"

type DaemonIssue struct {
	Code             string   `json:"code"`
	ConfigurationIDs []string `json:"configurationIds"`
}

type DaemonIssuesResult struct {
	Revision uint64        `json:"revision"`
	Issues   []DaemonIssue `json:"issues"`
}

func DecodeDaemonIssues(data []byte) (DaemonIssuesResult, error) {
	var result DaemonIssuesResult
	if err := strictObjectFields(data, []string{"revision", "issues"}); err != nil {
		return result, err
	}
	if err := decodeStrict(data, &result); err != nil {
		return DaemonIssuesResult{}, err
	}
	foundConflict := false
	for _, issue := range result.Issues {
		if issue.Code == "" {
			return DaemonIssuesResult{}, errors.New("missing issue code")
		}
		if issue.Code != ErrorCodeConfigurationAutoLoginConflict {
			continue
		}
		if foundConflict || len(issue.ConfigurationIDs) < 2 {
			return DaemonIssuesResult{}, errors.New("invalid auto-login conflict")
		}
		foundConflict = true
		seen := make(map[string]bool, len(issue.ConfigurationIDs))
		for _, id := range issue.ConfigurationIDs {
			if !connectionconfig.ID(id).Valid() || seen[id] {
				return DaemonIssuesResult{}, errors.New("invalid issue member")
			}
			seen[id] = true
		}
	}
	return result, nil
}
