package cli

import (
	"context"
	"strings"

	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/daemonconn"
	"sidravia/internal/cli/internal/diagnosticcmd"
)

func newDiagnosticsCommand(diagnosticsExport func(string, bool) error) *cobra.Command {
	diagnostics := &cobra.Command{Use: "diagnostics", Short: "导出安全诊断摘要", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return wrapCommandOperation(renderHelpCompletion(cmd)) }}
	diagnostics.AddCommand(newDiagnosticsExportCommand(diagnosticsExport))
	return diagnostics
}

func newDiagnosticsExportCommand(operation func(string, bool) error) *cobra.Command {
	var outputPath string
	var full bool
	command := &cobra.Command{
		Use:   "export",
		Short: "写入新的诊断文件",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !cmd.Flags().Changed("output") || !validDiagnosticsExportOutputPath(outputPath) {
				return errCommandUsage
			}
			return wrapCommandOperation(operation(outputPath, full))
		},
	}
	command.Flags().StringVar(&outputPath, "output", "", "新诊断文件路径")
	command.Flags().BoolVar(&full, "full", false, "完整运行状态，包含账号、网卡和网络地址")
	return command
}

func diagnosticsExport(identity daemonctl.Identity, path string, full bool) error {
	deps := defaultReadOnlyCommandDependencies(identity)
	if full {
		deps.connection.Acquire = func(ctx context.Context) (daemonconn.Client, error) {
			return daemonctl.ConnectExistingForDiagnostics(ctx, identity)
		}
	}
	return diagnosticcmd.Export(deps.connection, deps.stdout, path, full)
}

func validDiagnosticsExportOutputPath(path string) bool {
	return path != "" && strings.IndexByte(path, 0) < 0
}
