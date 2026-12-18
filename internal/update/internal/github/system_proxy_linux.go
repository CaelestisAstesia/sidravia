package github

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// NewSystemPackageGitHub respects the desktop proxy for Linux release checks
// while keeping explicit environment proxies authoritative. Package installs
// still go through the user's system package manager.
func NewSystemPackageGitHub() *GitHub {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	environment := httpproxy.FromEnvironment()
	if environment.HTTPSProxy == "" {
		// Match NO_PROXY before asking the desktop resolver. The placeholder
		// only lets Go distinguish a bypass from an unconfigured proxy.
		environment.HTTPSProxy = "http://proxy-bypass.invalid"
		transport.Proxy = proxyUnlessExcluded(environment.ProxyFunc(), desktopProxy)
	}
	return NewGitHub(&http.Client{Transport: transport})
}

func proxyUnlessExcluded(environment func(*url.URL) (*url.URL, error), desktop func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		proxy, err := environment(req.URL)
		if proxy == nil || err != nil {
			return nil, err
		}
		return desktop(req)
	}
}

func desktopProxy(req *http.Request) (*url.URL, error) {
	ctx, cancel := context.WithTimeout(req.Context(), 3*time.Second)
	defer cancel()
	// libproxy owns desktop settings, PAC, and desktop proxy exceptions.
	// Its command never receives update headers or credentials.
	command := exec.CommandContext(ctx, "/usr/bin/proxy", req.URL.String())
	command.WaitDelay = 250 * time.Millisecond
	out, err := command.Output()
	if errors.Is(err, os.ErrNotExist) {
		return http.ProxyFromEnvironment(req)
	}
	if err != nil {
		return nil, errors.New("desktop proxy lookup failed")
	}
	for _, route := range strings.Fields(string(out)) {
		if route == "direct://" {
			return nil, nil
		}
		proxy, err := url.Parse(route)
		if err != nil || proxy.Hostname() == "" {
			continue
		}
		switch proxy.Scheme {
		case "http", "https", "socks5", "socks5h":
			return proxy, nil
		case "socks":
			proxy.Scheme = "socks5"
			return proxy, nil
		}
	}
	return nil, errors.New("desktop proxy returned no supported route")
}
