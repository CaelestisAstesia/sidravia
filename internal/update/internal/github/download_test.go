package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"sidravia/internal/release"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDownloadVerifiesBytesAndNeverLeavesBadPackage(t *testing.T) {
	data := "synthetic update bytes"
	hash := sha256.Sum256([]byte(data))
	name := "sidravia-v1.0.0-windows-amd64-gui-portable.zip"
	candidate := release.Candidate{Version: "1.0.0", Name: name, Size: int64(len(data)), SHA256: hex.EncodeToString(hash[:]), DownloadURL: "https://github.com/" + release.Repository + "/releases/download/v1.0.0/" + name}
	for _, body := range []string{data, "truncated", data + "extra", strings.Repeat("x", len(data))} {
		t.Run(body, func(t *testing.T) {
			cache := t.TempDir()
			client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			path, err := Download(context.Background(), client, candidate, cache)
			if body == data {
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(path)
				if err != nil || string(got) != data {
					t.Fatal(err)
				}
			} else {
				if !errors.Is(err, ErrIntegrity) {
					t.Fatal(err)
				}
				entries, _ := os.ReadDir(cache)
				if len(entries) != 0 {
					t.Fatal("partial candidate retained")
				}
			}
		})
	}
}
func TestDownloadRejectsArbitraryPathAndHostBeforeNetwork(t *testing.T) {
	for _, candidate := range []release.Candidate{{Version: "1.0.0", Name: "../secret"}, {Version: "1.0.0", Name: "sidravia-v1.0.0-windows-amd64-gui-portable.zip", Size: 1, SHA256: strings.Repeat("a", 64), DownloadURL: "https://foreign.invalid/gui-portable.zip"}} {
		client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("network called"); return nil, nil })}
		if _, err := Download(context.Background(), client, candidate, t.TempDir()); !errors.Is(err, release.ErrMetadata) {
			t.Fatal(err)
		}
	}
}

// Simulate cancellation delivered with the last response bytes. A transport may
// already have buffered all bytes even though the caller has canceled the work.
type cancelAtEOF struct {
	io.Reader
	cancel context.CancelFunc
}

func (r cancelAtEOF) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		r.cancel()
	}
	return n, err
}

func TestDownloadCanceledBeforePublicationLeavesNoPackage(t *testing.T) {
	payload := "synthetic update bytes"
	hash := sha256.Sum256([]byte(payload))
	name := "sidravia-v1.0.0-windows-amd64-gui-portable.zip"
	candidate := release.Candidate{Version: "1.0.0", Name: name, Size: int64(len(payload)), SHA256: hex.EncodeToString(hash[:]), DownloadURL: "https://github.com/" + release.Repository + "/releases/download/v1.0.0/" + name}
	for _, before := range []bool{false, true} {
		when := "buffered-body"
		if before {
			when = "before-request"
		}
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cache := t.TempDir()
			requests := 0
			client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				requests++
				body := cancelAtEOF{Reader: strings.NewReader(payload), cancel: cancel}
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(body), Header: make(http.Header)}, nil
			})}
			if before {
				cancel()
			}
			path, err := Download(ctx, client, candidate, cache)
			if !errors.Is(err, context.Canceled) || path != "" {
				t.Errorf("canceled download published a package: path=%q err=%v", path, err)
			}
			entries, err := os.ReadDir(cache)
			if err != nil || len(entries) != 0 {
				t.Errorf("canceled package retained: %v, %v", entries, err)
			}
			if before && requests != 0 {
				t.Errorf("canceled download performed %d requests", requests)
			}
		})
	}
}

func TestDownloadRateLimitSignals(t *testing.T) {
	name := "sidravia-v1.0.0-windows-amd64-gui-portable.zip"
	candidate := release.Candidate{Version: "1.0.0", Name: name, Size: 1, SHA256: strings.Repeat("a", 64), DownloadURL: "https://github.com/" + release.Repository + "/releases/download/v1.0.0/" + name}
	for _, tc := range []struct {
		name       string
		status     int
		key, value string
		limited    bool
	}{
		{"throttled", 429, "", "", true},
		{"quota", 403, "X-RateLimit-Remaining", "0", true},
		{"retry", 403, "Retry-After", "90", true},
		{"denied", 403, "", "", false},
		{"bad-retry", 403, "Retry-After", "bad", false},
		{"reset-only", 403, "X-RateLimit-Reset", "2000000000", false},
		{"outage", 503, "Retry-After", "90", false},
	} {
		for _, route := range []string{"direct", "redirect"} {
			t.Run(tc.name+"/"+route, func(t *testing.T) {
				calls := 0
				client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					calls++
					h := make(http.Header)
					status := tc.status
					if route == "redirect" && calls == 1 {
						status = 302
						h.Set("Location", "https://release-assets.githubusercontent.com/fixture")
					} else if tc.key != "" {
						h.Set(tc.key, tc.value)
					}
					return &http.Response{StatusCode: status, Header: h, Body: http.NoBody}, nil
				})}
				root := t.TempDir()
				_, err := Download(t.Context(), client, candidate, root)
				var limited *RateLimitError
				wantCalls := 1
				if route == "redirect" {
					wantCalls++
				}
				if err == nil || errors.As(err, &limited) != tc.limited || calls != wantCalls {
					t.Fatal(err, calls)
				}
				if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
					t.Fatal("unexpected output", files, err)
				}
			})
		}
	}
}
