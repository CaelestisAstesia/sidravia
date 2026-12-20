// Package query implements release checks without loading the update executors.
package query

import (
	"context"
	"io"
	"runtime"
	"time"

	"sidravia/internal/background/logging"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/release"
	"sidravia/internal/update/internal/candidatecache"
	"sidravia/internal/update/internal/github"
	"sidravia/internal/update/internal/request"
)

// Run handles the arguments following check for both CTL and updater.
func Run(ctx context.Context, args []string, version string, out io.Writer) int {
	logger := logging.Process(ctx).With("operation", "check")
	logger.Info("开始检查更新", "event", "update_check_started")
	write := func(outcome request.Outcome) int {
		if outcome.OK {
			logger.Info("更新检查已结束", "event", "update_check_finished", "result_code", outcome.Code)
		} else {
			logger.Warn("更新检查未完成", "event", "update_check_failed", "reason_code", outcome.Code)
		}
		return outcome.Write(out)
	}
	options, argumentError := request.Parse(args, version)
	if argumentError != "" {
		return write(request.Fail("invalid_arguments", argumentError, nil))
	}
	if options.CandidateID != "" || options.Confirmed {
		return write(request.Fail("invalid_arguments", "更新参数或编号无效", nil))
	}
	layout, kind, systemManaged, failure := request.Resolve(options.Kind, true)
	if failure != nil {
		return write(request.Fail(failure.Code, failure.Message, failure.Result))
	}
	selection := release.Selection{OS: runtime.GOOS, Arch: runtime.GOARCH, Kind: kind, Channel: options.Channel, CurrentVersion: version}
	if layout.Mode == productlayout.ModePortable {
		state, err := discover(ctx, github.NewGitHub(nil), selection)
		if err != nil {
			return write(request.Fail(request.SourceCode(err), request.SourceMessage(err), nil))
		}
		if err := candidatecache.RetirePortable(ctx, layout.ExecutableDirectory); err != nil {
			logger.Debug("旧便携更新缓存暂未清理", "event", "portable_cache_cleanup_deferred")
		}
		return write(versionHint(state, request.PortableDownloadOnly().Code))
	}
	store, failure := candidatecache.Open(layout.ExecutableDirectory, selection)
	if failure != nil {
		return write(request.Fail(failure.Code, failure.Message, failure.Result))
	}
	if systemManaged {
		return write(store.WithSource(ctx, func(session candidatecache.Source) request.Outcome {
			state, err := discover(ctx, github.NewSystemPackageGitHub(), selection)
			if err != nil {
				return session.SourceFailure(ctx, err, request.SourceCode(err), request.SourceMessage(err), nil)
			}
			return versionHint(state, request.SystemPackageManaged)
		}))
	}
	if _, _, failure := store.Read(ctx); failure != nil {
		return write(request.Fail(failure.Code, failure.Message, failure.Result))
	}
	outcome := store.WithMutation(ctx, func(m candidatecache.Mutation) request.Outcome {
		state, outcome := Check(ctx, github.NewGitHub(nil), selection, layout, m)
		if !outcome.OK {
			return outcome
		}
		return m.Commit(ctx, state, "")
	})
	return write(outcome)
}

func versionHint(state candidatecache.State, reason string) request.Outcome {
	if candidate := state.Check.Candidate; candidate != nil {
		candidate.CanApply = false
		candidate.ApplyReason = reason
	}
	return request.Success(state)
}

// Check shares selection and cache projection with updater's download/apply
// path. It runs while the caller owns the candidate cache mutation.
func Check(ctx context.Context, source *github.GitHub, selection release.Selection, layout productlayout.Layout, m candidatecache.Mutation) (candidatecache.State, request.Outcome) {
	state, err := discover(ctx, source, selection)
	if err != nil {
		return candidatecache.State{}, m.SourceFailure(ctx, err, request.SourceCode(err), request.SourceMessage(err), nil)
	}
	result := state.Check
	ProjectApplyOffer(result, request.ValidApplyTarget(layout, selection.Kind), request.ApplyPlatformSupported())
	if failure := m.PreserveDownload(&state); failure != nil {
		return candidatecache.State{}, request.Fail(failure.Code, failure.Message, failure.Result)
	}
	return state, request.Success(state)
}

func discover(ctx context.Context, source *github.GitHub, selection release.Selection) (candidatecache.State, error) {
	logging.Process(ctx).Debug("查询发行来源", "event", "update_phase", "phase", "discover_release")
	result, err := source.Check(ctx, selection)
	if err != nil {
		return candidatecache.State{}, err
	}
	return candidatecache.State{SchemaVersion: candidatecache.StateVersion, Selection: selection, CheckedAt: time.Now().UTC(), Check: result}, nil
}
