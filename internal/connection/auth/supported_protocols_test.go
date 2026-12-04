package auth

import (
	"testing"

	"sidravia/internal/connection/auth/drcom520d"
	"sidravia/internal/connection/auth/drcom520dexperimental"
)

func TestCheckDriversRequiresExactlyTheReleasedProtocols(t *testing.T) {
	if err := CheckDrivers(drcom520d.ProtocolID, drcom520dexperimental.ProtocolID); err != nil {
		t.Fatal(err)
	}
	if err := CheckDrivers(); err == nil {
		t.Fatal("accepted a missing runtime driver")
	}
	if err := CheckDrivers(drcom520d.ProtocolID, drcom520d.ProtocolID); err == nil {
		t.Fatal("accepted duplicate runtime drivers")
	}
	if err := CheckDrivers(drcom520d.ProtocolID, "unreleased"); err == nil {
		t.Fatal("accepted a driver with no shipped description")
	}
}
