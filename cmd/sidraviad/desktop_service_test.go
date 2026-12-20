package main

import (
	"bytes"
	"errors"
	"sidravia/internal/background/daemonctl"
	"testing"
)

func TestDesktopServiceReceipt(t *testing.T) {
	const ok = `{"version":1,"ok":true,"code":"ok","daemonPid":42}`
	if pid, err := desktopServicePID("start", []byte(ok), nil); err != nil || pid != 42 {
		t.Fatal(pid, err)
	}
	for _, data := range []string{`{"version":1,"ok":true,"code":"ok"}`, `{"version":2,"ok":true,"code":"ok","daemonPid":42}`, `{"version":1,"ok":false,"code":"ok","daemonPid":42}`} {
		if _, err := desktopServicePID("start", []byte(data), nil); !errors.Is(err, daemonctl.ErrInvalidDesktopReply) {
			t.Fatal(err)
		}
	}
	failed := errors.New("private")
	const receipt = `{"version":1,"ok":false,"code":"service_log_level_unconfirmed","userService":{"registrationKnown":true,"configuredLogLevel":"debug","runningLogLevel":"private"}}`
	for _, tc := range []struct {
		action, data string
		status       int
	}{{"restart", receipt, 17}, {"start", receipt, 15}, {"restart", ok, 15}, {"restart", "private", 15}} {
		_, err := desktopServicePID(tc.action, []byte(tc.data), failed)
		var out bytes.Buffer
		if code := writeDesktopFailure(&out, "", err); code != tc.status || bytes.Contains(out.Bytes(), []byte("private")) {
			t.Fatal(code, out.String())
		}
		if tc.status == 17 && (!bytes.Contains(out.Bytes(), []byte("service_restart_unconfirmed")) || !bytes.Contains(out.Bytes(), []byte("已保存等级为 debug，实际运行等级为 后台已停止。"))) {
			t.Fatal(out.String())
		}
	}
}
