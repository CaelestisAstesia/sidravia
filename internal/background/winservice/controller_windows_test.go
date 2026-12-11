package winservice

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSCMControllerInput(t *testing.T) {
	for _, name := range []string{"", " ", "Sidravia/other", "Sidravia\\other", "Sidravia\x00other", strings.Repeat("a", 257)} {
		if _, err := NewController(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("expected invalid name with %d bytes, got %v", len(name), err)
		}
	}
	if _, err := NewController(strings.Repeat("a", 256)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	controller, err := NewController("Sidravia-test-only")
	if err != nil {
		t.Fatal(err)
	}
	if _, started, err := controller.Start(ctx); started || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled start: started=%t err=%v", started, err)
	}
	if _, stopped, err := controller.Stop(ctx); stopped || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop: submitted=%t err=%v", stopped, err)
	}
	if _, err := controller.Status(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled status: %v", err)
	}
}
