// Package update hosts the shared updater on desktop. Application credentials
// and Windows installer mechanics do not belong in this entry point.
package update

import (
	"context"
	"io"
	"runtime"

	"sidravia/internal/background/logging"
	"sidravia/internal/release"
	"sidravia/internal/update/internal/candidatecache"
	"sidravia/internal/update/internal/github"
	"sidravia/internal/update/internal/msi"
	"sidravia/internal/update/internal/request"
	"sidravia/internal/update/query"
)

func Run(ctx context.Context, args []string, version, buildID string, out io.Writer) int {
	logger := logging.Process(ctx)
	emit := request.Writer(out)
	if handled, err := runMSIWorker(ctx, args); handled {
		if err != nil {
			return emit(false, "msi_worker_failed", "MSI 工作进程未完成，请检查更新状态。", nil)
		}
		return emit(true, "ok", "", nil)
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		return emit(true, "ok", "Sidravia updater: check | download --candidate ID | apply --candidate ID --confirm | status | recover --confirm | version", nil)
	}
	if args[0] == "version" {
		if len(args) != 1 {
			return emit(false, "invalid_arguments", "更新参数无效。", nil)
		}
		return emit(true, "ok", "", map[string]string{"productVersion": version, "buildId": buildID})
	}
	operation := args[0]
	if operation == "check" {
		return query.Run(ctx, args[1:], version, out)
	}
	if operation != "download" && operation != "status" && operation != "apply" && operation != "recover" {
		return emit(false, "invalid_arguments", "未知更新操作。", nil)
	}
	if operation != "status" {
		logger = logger.With("operation", operation)
		logger.Info("开始更新操作", "event", "update_operation_started")
		write := emit
		emit = func(ok bool, code, message string, result any) int {
			if ok {
				logger.Info("更新命令已返回结果", "event", "update_operation_finished", "result_code", code)
			} else {
				logger.Warn("更新操作未完成", "event", "update_operation_failed", "reason_code", code)
			}
			return write(ok, code, message, result)
		}
	}
	options, argumentError := request.Parse(args[1:], version)
	if argumentError != "" {
		return emit(false, "invalid_arguments", argumentError, nil)
	}
	if operation == "recover" && !options.Confirmed {
		return emit(false, "confirmation_required", "请使用 --confirm 确认重试 Windows 安装恢复。", nil)
	}
	if operation == "apply" && !options.Confirmed {
		return emit(false, "confirmation_required", "请检查候选编号，并使用 --confirm 明确确认", nil)
	}
	requiresCandidate := operation == "download" || operation == "apply"
	if (options.CandidateID != "") != requiresCandidate || (options.Confirmed && operation != "apply" && operation != "recover") {
		return emit(false, "invalid_arguments", "更新参数或编号无效", nil)
	}
	logger.Debug("解析更新目标", "event", "update_phase", "phase", "resolve_target")
	layout, kind, _, failure := request.Resolve(options.Kind, false)
	if failure != nil {
		return emit(false, failure.Code, failure.Message, failure.Result)
	}
	if operation == "recover" {
		if kind != release.MSIInstaller {
			return emit(false, "apply_unavailable", "此安装不支持 Windows Installer 恢复。", nil)
		}
		result, err := msi.Recover(ctx, layout.ExecutableDirectory)
		if err != nil {
			return emit(false, "msi_recovery_incomplete", "Windows 安装恢复未完成。请查看更新状态。", result)
		}
		return emit(true, "ok", "Windows Installer 已检查更新状态。", result)
	}
	if operation == "apply" && (!request.ApplyPlatformSupported() || !release.PublisherTrust().Configured()) {
		return emit(false, "apply_unavailable", "当前平台或构建尚未具备可信自动更新条件，请按发行说明手动更新", nil)
	}
	selection := release.Selection{OS: runtime.GOOS, Arch: runtime.GOARCH, Kind: kind, Channel: options.Channel, CurrentVersion: version}
	store, failure := candidatecache.Open(layout.ExecutableDirectory, selection)
	if failure != nil {
		return emit(false, failure.Code, failure.Message, failure.Result)
	}
	previous, exists, failure := store.Read(ctx)
	if failure != nil {
		return emit(false, failure.Code, failure.Message, failure.Result)
	}
	if operation == "status" {
		previous = projectInstalledVersion(previous, version)
		if kind == release.MSIInstaller {
			outcome, message, err := msi.ReadStatus(ctx, layout.ExecutableDirectory, version)
			if err != nil {
				return emit(false, "operation_status_unavailable", "无法确认 Windows Installer 结果，请检查当前版本。", nil)
			}
			if outcome != nil {
				return emit(true, "ok", message, struct {
					candidatecache.State
					Installation any `json:"installation"`
				}{previous, outcome})
			}
		}

		if !exists {
			return emit(true, "not_checked", "尚未检查更新。", nil)
		}
		return emit(true, "ok", "", previous)
	}
	outcome := store.WithMutation(ctx, func(m candidatecache.Mutation) request.Outcome {
		logger.Debug("复核发行候选", "event", "update_phase", "phase", "verify_candidate")
		source := github.NewGitHub(nil)
		state, outcome := query.Check(ctx, source, selection, layout, false, m)
		if !outcome.OK {
			return outcome
		}
		result := state.Check
		if result.Candidate == nil || result.Candidate.ID != options.CandidateID {
			return request.Fail("candidate_changed", "候选版本已变化，请重新检查。", nil)
		}

		if operation == "apply" {
			if !request.ValidApplyTarget(layout, kind) {
				return request.Fail("invalid_target", "仅支持保持现有包型的受支持安装目标", nil)
			}
			if result.State != "available" || result.Candidate == nil {
				return request.Fail("not_newer", "候选版本不高于当前版本", nil)
			}
			path, oldCandidate := m.Downloaded()
			if path == "" || !candidatecache.SamePackage(oldCandidate, result.Candidate) {
				return request.Fail("download_required", "请先下载当前准确候选，再确认更新", nil)
			}
			logger.Debug("准备安装交接", "event", "update_phase", "phase", "prepare_handoff")
			outcome, err := applyDownloaded(ctx, m.Root(), layout, version, buildID, source, *result.Candidate, path)
			if err != nil {
				return m.SourceFailure(ctx, err, applyErrorCode(err), applyErrorMessage(err), outcome)
			}
			return request.Outcome{OK: true, Code: "handed_over", Message: "Windows Installer 正在继续安装更新，装完后会恢复已打开的 Sidravia", Result: outcome}
		}
		newDownload := ""
		if operation == "download" {
			if kind == release.MSIInstaller && !result.PublisherVerified {
				return request.Fail("publisher_signature_required", "更新制品缺少可信发行签名。", nil)
			}
			if state.Downloaded == "" {
				logger.Debug("下载发行制品", "event", "update_phase", "phase", "download")
				path, err := github.Download(ctx, nil, *result.Candidate, m.Root())
				if err != nil {
					return m.SourceFailure(ctx, err, request.SourceCode(err), request.SourceMessage(err), nil)
				}
				state.Downloaded = path
				newDownload = path
			}
		}
		return m.Commit(ctx, state, newDownload)
	})
	return emit(outcome.OK, outcome.Code, outcome.Message, outcome.Result)
}
