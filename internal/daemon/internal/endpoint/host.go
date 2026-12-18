package endpoint

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/transport"
)

// ErrAlreadyRunning reports singleton contention, never typed readiness.
var ErrAlreadyRunning = errors.New("sidraviad is already running in this user session")

// startupFailure preserves the endpoint cause and the stage that owned it.
type startupFailure struct {
	stage string
	cause error
}

func (e *startupFailure) Error() string { return e.cause.Error() }
func (e *startupFailure) Unwrap() error { return e.cause }

// FailureStage returns the fixed stage of a listener or publication failure.
func FailureStage(err error) string {
	var failure *startupFailure
	if errors.As(err, &failure) {
		return failure.stage
	}
	return ""
}

// Config holds the parameters needed to start the daemon host.
type Config struct {
	WindowsService                     bool
	ServiceOperator                    string
	ProductVersion                     string
	BuildID                            string
	Token                              string
	Namespace                          productlayout.Namespace
	RuntimeInfoPath                    string
	Handler                            http.Handler
	ServeLocal                         func(context.Context, transport.Connection)
	AllowUnsupportedProtectionFallback bool
	OnUnprotected                      func()
	// OnPostCommitDiagnostic follows the synchronous SecureStore observer contract.
	OnPostCommitDiagnostic func(error)
	// OnReady signals that the selected endpoint is ready to accept clients.
	OnReady func()
}

// GenerateToken creates a random 64-character lowercase hex token.
func GenerateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func shutdownHTTPServer(shutdown func(context.Context) error) error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("host: shutdown: %w", err)
	}
	return nil
}
