package github

import (
	"net/http"
	"net/url"
	"testing"

	"golang.org/x/net/http/httpproxy"
)

func TestDesktopProxyRespectsEnvironmentExclusions(t *testing.T) {
	environment := httpproxy.Config{
		HTTPSProxy: "http://proxy-bypass.invalid",
		NoProxy:    "api.github.com",
	}
	desktopRoute := &url.URL{Scheme: "http", Host: "localhost:8080"}
	calls := 0
	proxy := proxyUnlessExcluded(environment.ProxyFunc(), func(*http.Request) (*url.URL, error) {
		calls++
		return desktopRoute, nil
	})
	for host, want := range map[string]*url.URL{"api.github.com": nil, "github.com": desktopRoute} {
		request, err := http.NewRequest(http.MethodGet, "https://"+host, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := proxy(request); err != nil || got != want {
			t.Fatalf("%s: got %v, %v, want %v", host, got, err, want)
		}
	}
	if calls != 1 {
		t.Fatalf("desktop resolver called %d times, want 1", calls)
	}
}
