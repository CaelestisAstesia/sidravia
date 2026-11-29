package cli

import (
	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/daemonconn"
	"sidravia/internal/cli/internal/terminal"
	"sidravia/internal/ipc/contract"
)

func newProfileCommand(profileList func() error) *cobra.Command {
	profile := &cobra.Command{
		Use:   "profile",
		Short: "查看机构 Profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return wrapCommandOperation(renderHelpCompletion(cmd))
		},
	}
	profile.AddCommand(newNoArgsCommand("list", "列出机构 Profile", profileList))
	return profile
}

func profileList(identity daemonctl.Identity) error {
	return runProfileList(defaultReadOnlyCommandDependencies(identity))
}

func runProfileList(deps readOnlyCommandDependencies) error {
	return daemonconn.With(deps.connection, func(connection daemonconn.Client) error {
		response, err := daemonconn.CallQuery(connection, deps.connection.Timeout, contract.MethodProfileList)
		if err != nil {
			return terminal.Failure("列出 Profile", err)
		}
		result, err := contract.DecodeProfileListResult(response)
		if err != nil {
			return terminal.Failure("解码 Profile 列表", err)
		}
		return terminal.WriteProfileList(deps.stdout, result)
	})
}
