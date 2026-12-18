//go:build windows

package msi

import (
	"context"

	"sidravia/internal/installation/winmutex"
)

func ReadStatus(ctx context.Context, directory, version string) (any, string, error) {
	tx, exists, err := loadMSITransaction(ctx)
	if err != nil || !exists {
		return nil, "", err
	}
	if tx.Outcome.State == msiAwaitingResult {
		if operation, opErr := winmutex.AcquireMSIUpdate(); opErr == nil {
			defer operation()
			tx, exists, err = loadMSITransaction(ctx)
			if err != nil || !exists {
				return nil, "", err
			}
			if tx.Outcome.State == msiAwaitingResult {
				if unlock, gateErr := winmutex.AcquireInstallation(); gateErr == nil {
					proof, proofErr := tx.verify()
					if proofErr == nil {
						tx.Outcome.State, _ = tx.state(directory, proof)
					}
					unlock()
				}
			}
		}
	}
	result := tx.Outcome
	if result.InstallationReplaced {
		return result, "已重新安装 Sidravia，上一次更新的应用恢复记录已失效。", nil
	}
	if result.needsReboot() {
		return result, "Windows 安装需要重新启动电脑。", nil
	}
	switch result.State {
	case msiCompleted:
		if version != result.TargetVersion {
			result.State = "version_unconfirmed"
			return result, "安装已完成，请重新打开 Sidravia 确认版本。", nil
		}
		if result.Recovery == recoverySessionsClaimed || result.Recovery == recoverySessionsUnconfirmed {
			return result, "Windows Installer 更新完成，原连接恢复未确认。请查看会话状态。", nil
		}
		for _, member := range result.Sessions {
			if member.Dispatch != "accepted" || member.Authentication != "authenticated" {
				return result, "Windows Installer 更新完成。请查看逐项恢复结果。", nil
			}
		}
		if result.InterruptedOneShot > 0 {
			return result, "Windows Installer 更新完成。临时连接更新后未恢复。", nil
		}
		return result, "Windows Installer 更新完成。", nil
	case msiCleanupPending:
		return result, "新版已安装，旧版还需清理。可运行 sidraviactl update recover --confirm 重试。", nil
	case msiNotCommitted:
		if result.Recovery == "retry_required" {
			return result, "新版未安装，旧应用尚未确认恢复。可运行 sidraviactl update recover --confirm 重试恢复。", nil
		}
		return result, "新版未安装。可重新检查并重试更新。", nil
	case msiAwaitingResult:
		return result, "Windows Installer 正在更新。若更新已中断，可运行 sidraviactl update recover --confirm 检查安装结果。", nil
	default:
		return result, "无法确认 Windows Installer 结果。请检查当前安装与版本。", nil
	}
}
