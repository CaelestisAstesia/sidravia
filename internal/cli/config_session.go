package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/cli/internal/terminal"
	"sidravia/internal/ipc/contract"
)

func configurationSessionAction(ctx context.Context, identity daemonctl.Identity, action, id string, out io.Writer) error {
	conn, err := daemonctl.ConnectExistingForMutation(ctx, identity)
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if action == "stop" {
		result := operateMember(ctx, conn, "down", id)
		if err := json.NewEncoder(out).Encode(result); err != nil {
			return err
		}
		if result.Outcome == "stopped" || result.Outcome == "already_stopped" {
			return nil
		}
		return errors.New("停止结果尚未确认，请核对会话状态")
	}
	raw, _ := json.Marshal(contract.ConfigurationIDPayload{ConfigurationID: id})
	response, err := conn.Call(ctx, contract.MethodSessionForConfiguration, raw)
	if err != nil {
		return errors.New("未能读取配置对应的会话")
	}
	if !response.OK {
		return commandResponseError(response)
	}
	snapshot, err := contract.DecodeSessionResult(response.Result)
	if err != nil || snapshot.ConfigurationID != id {
		return errors.New("无法核对会话归属")
	}
	if action == "status" {
		return terminal.WriteSessionResult(out, snapshot)
	}
	sid := snapshot.AuthenticationSessionID
	payload, _ := json.Marshal(contract.SessionGetPayload{SessionID: sid})
	method := contract.MethodSessionRestart
	if action == "remove" {
		method = contract.MethodSessionRemove
	}
	response, err = conn.Call(ctx, method, payload)
	if err != nil {
		return errors.New("操作结果未知，请检查会话状态")
	}
	if !response.OK {
		return commandResponseError(response)
	}
	if action == "remove" {
		result, err := contract.DecodeSessionRemoveResult(response.Result, sid)
		if err != nil {
			return err
		}
		return terminal.WriteSessionRemoveResult(out, result)
	}
	result, err := contract.DecodeSessionResult(response.Result)
	if err != nil || result.ConfigurationID != id {
		return errors.New("无法核对操作结果")
	}
	return terminal.WriteSessionResult(out, result)
}
func commandResponseError(response contract.Response) error {
	if response.Error == nil {
		return errors.New("后台请求失败")
	}
	return errors.New(terminal.IPCErrorText(response.Error.Code))
}
