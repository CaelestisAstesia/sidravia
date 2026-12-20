package main

import (
	"sidravia/internal/background/management"
	"testing"
)

func TestServiceReceiptPID(t *testing.T) {
	var r management.ServiceResult
	r.State.MainPID = 42
	if serviceReceiptPID("start", r) != 0 {
		t.Fatal("stopped")
	}
	r.State.Running = true
	if serviceReceiptPID("start", r) != 42 || serviceReceiptPID("status", r) != 0 || serviceReceiptPID("restart", r) != 0 {
		t.Fatal("only start has a verified main PID")
	}
	r.Confirmed.Info.PID = 43
	if serviceReceiptPID("restart", r) != 43 {
		t.Fatal("restart used old PID")
	}
}
