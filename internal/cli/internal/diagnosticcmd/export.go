package diagnosticcmd

import (
	"errors"
	"io"
	"os"
	"time"

	"sidravia/internal/cli/internal/daemonconn"
	"sidravia/internal/cli/internal/terminal"
	"sidravia/internal/ipc/contract"
)

// Export writes the selected projection to a newly created private file.
func Export(setup daemonconn.Connection, stdout io.Writer, path string, full bool) error {
	return daemonconn.With(setup, func(connection daemonconn.Client) error {
		var artifact []byte
		var err error
		if full {
			artifact, err = collectDiagnosticSnapshot(connection, setup.Timeout)
		} else {
			artifact, err = collectDiagnosticSummary(connection, setup.Timeout)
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
		if err := terminal.NewPresentation(stdout).Complete(message); err != nil {
			return terminal.Failure("文件已写入，但提示输出失败", err)
		}
		return nil
	})
}

func writeOwnedArtifact(file io.WriteCloser, artifact []byte) error {
	written, writeErr := file.Write(artifact)
	if writeErr == nil && (written < 0 || written != len(artifact)) {
		writeErr = io.ErrShortWrite
	}
	closeErr := file.Close()
	return errors.Join(writeErr, closeErr)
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
