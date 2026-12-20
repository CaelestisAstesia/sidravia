package userpipe

import (
	"context"
	"crypto/rand"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/ipc/transport"
)

func TestApplicationPipeGenerationAndReconnect(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	token := rand.Text()
	l, err := Listen(user.User.Sid.String(), token)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, tc := range []struct {
		build string
		pid   int
		valid bool
	}{
		{"fixture", os.Getpid() + 1, false}, {"wrong", os.Getpid(), false},
		{"fixture", os.Getpid(), true}, {"fixture", os.Getpid(), true},
	} {
		done := make(chan error, 1)
		go func() {
			raw, err := l.Accept()
			if err == nil {
				var c transport.Connection
				c, err = transport.AcceptGeneration(ctx, raw, token, "fixture")
				if err == nil {
					defer c.Close()
					var frame []byte
					frame, err = c.Read(ctx, 4)
					if err == nil {
						err = c.Write(ctx, frame)
					}
				}
			}
			done <- err
		}()
		raw, err := Dial(ctx, token, tc.build, tc.pid)
		if (err == nil) != tc.valid {
			t.Fatalf("admission %+v: %v", tc, err)
		}
		if err == nil {
			c := transport.Stream(raw)
			if err := c.Write(ctx, []byte("ping")); err != nil {
				t.Fatal(err)
			}
			frame, err := c.Read(ctx, 4)
			_ = c.Close()
			if err != nil || string(frame) != "ping" {
				t.Fatal(string(frame), err)
			}
		}
		select {
		case err := <-done:
			if tc.valid && err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
