package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/daemonconn"
	"sidravia/internal/cli/internal/terminal"
	"sidravia/internal/ipc/contract"
)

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

func runDiagnosticsExport(deps readOnlyCommandDependencies, path string, full bool) error {
	return daemonconn.With(deps.connection, func(connection daemonconn.Client) error {
		var artifact []byte
		var err error
		if full {
			artifact, err = collectDiagnosticSnapshot(connection, deps.connection.Timeout)
		} else {
			artifact, err = collectDiagnosticSummary(connection, deps.connection.Timeout)
		}
		if err != nil {
			return err
		}
		artifact = append(artifact, '\n')

		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return terminal.Failure("无法创建诊断文件", err)
		}
		if err := writeOwnedArtifact(file, artifact); err != nil {
			return terminal.Failure("诊断文件写入失败，文件可能不完整", err)
		}

		message := "诊断信息已写入：" + terminal.Sanitize(path) + "\n"
		if err := terminal.NewPresentation(deps.stdout).Complete(message); err != nil {
			return terminal.Failure("文件已写入，但提示输出失败", err)
		}
		return nil
	})
}

func diagnosticsExport(identity daemonctl.Identity, path string, full bool) error {
	deps := defaultReadOnlyCommandDependencies(identity)
	if full {
		deps.connection.Acquire = func(ctx context.Context) (daemonconn.Client, error) {
			return daemonctl.ConnectExistingForDiagnostics(ctx, identity)
		}
	}
	return runDiagnosticsExport(deps, path, full)
}

func writeOwnedArtifact(file io.WriteCloser, artifact []byte) error {
	written, writeErr := file.Write(artifact)
	if writeErr == nil && (written < 0 || written != len(artifact)) {
		writeErr = io.ErrShortWrite
	}
	closeErr := file.Close()
	return errors.Join(writeErr, closeErr)
}

func validDiagnosticsExportOutputPath(path string) bool {
	return path != "" && strings.IndexByte(path, 0) < 0
}

func collectDiagnosticSummary(connection daemonconn.Client, timeout time.Duration) ([]byte, error) {
	response, err := daemonconn.CallQuery(connection, timeout, contract.MethodDiagnosticsExport)
	if err != nil {
		return nil, terminal.Failure("导出诊断信息失败", err)
	}
	result, err := contract.DecodeDiagnosticsExportResult(response)
	if err != nil {
		return nil, terminal.Failure("解码诊断信息失败", err)
	}
	artifact, err := contract.MarshalDiagnosticsExportResult(result)
	if err != nil {
		return nil, terminal.Failure("编码诊断信息失败", err)
	}
	if len(artifact) > contract.MaximumDiagnosticExportBytes {
		return nil, terminal.Failure("诊断文件超过大小限制", errors.New("diagnostic export exceeds size limit"))
	}
	return artifact, nil
}
