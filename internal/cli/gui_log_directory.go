package cli

import (
	"github.com/spf13/cobra"
	"sidravia/internal/background/logdirectory"
)

func newGUILogDirectoryCommand() *cobra.Command {
	return &cobra.Command{Use: "open-log-directory", Hidden: true, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error { return wrapCommandOperation(logdirectory.Open()) }}
}
