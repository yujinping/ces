package discover

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"HTTP_PROXY", "http_proxy",
		"HTTPS_PROXY", "https_proxy",
		"NO_PROXY", "no_proxy",
	} {
		t.Setenv(key, "")
	}
}

func TestEnvProxyFunc(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7897")

	proxyFor := envProxyFunc()
	got, err := proxyFor(mustParseURL(t, "https://github.com/openai/codex"))
	if err != nil || got == nil || got.String() != "http://127.0.0.1:7897" {
		t.Fatalf("https proxy = %v, %v; want http://127.0.0.1:7897", got, err)
	}
	got, err = proxyFor(mustParseURL(t, "http://example.com/"))
	if err != nil || got != nil {
		t.Fatalf("http proxy = %v, %v; want nil (HTTP_PROXY 未设置)", got, err)
	}

	t.Setenv("NO_PROXY", "github.com")
	proxyFor = envProxyFunc()
	got, err = proxyFor(mustParseURL(t, "https://github.com/openai/codex"))
	if err != nil || got != nil {
		t.Fatalf("NO_PROXY 命中仍返回代理: %v, %v", got, err)
	}
	got, err = proxyFor(mustParseURL(t, "https://example.com/"))
	if err != nil || got == nil {
		t.Fatalf("NO_PROXY 未命中未返回代理: %v, %v", got, err)
	}
}

func TestNewUsesEnvProxy(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7897")

	d := New(Options{})
	hf, ok := d.fetch.(*HTTPFetcher)
	if !ok {
		t.Fatalf("default fetcher is %T, want *HTTPFetcher", d.fetch)
	}
	if hf.Proxy == nil {
		t.Fatal("default fetcher Proxy is nil; want env proxy")
	}
	got, err := hf.Proxy(mustParseURL(t, "https://github.com/openai/codex"))
	if err != nil || got == nil || got.String() != "http://127.0.0.1:7897" {
		t.Fatalf("proxy = %v, %v; want http://127.0.0.1:7897", got, err)
	}
}

func TestHTTPFetcherUsesProxy(t *testing.T) {
	var gotMethod, gotURL string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotURL = r.URL.String()
		_, _ = w.Write([]byte("via proxy"))
	}))
	defer proxy.Close()

	f := NewHTTPFetcher()
	f.Resolver = stubResolver{"public.test": {net.ParseIP("93.184.216.34")}}
	f.Proxy = proxyFuncFor(t, proxy.URL)

	resp, err := f.Get(context.Background(), "http://public.test/data", 1024)
	if err != nil {
		t.Fatalf("Get through proxy: %v", err)
	}
	if string(resp.Body) != "via proxy" {
		t.Fatalf("body = %q, want via proxy", resp.Body)
	}
	if gotMethod != http.MethodGet || gotURL != "http://public.test/data" {
		t.Fatalf("proxy saw %s %s, want GET http://public.test/data", gotMethod, gotURL)
	}
}

func TestHTTPFetcherProxyBlocksPrivateTargets(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("should not be reached"))
	}))
	defer proxy.Close()

	f := NewHTTPFetcher()
	f.Resolver = stubResolver{
		"internal.test": {net.ParseIP("10.0.0.5")},
		"public.test":   {net.ParseIP("93.184.216.34")},
	}
	f.Proxy = proxyFuncFor(t, proxy.URL)

	for _, rawURL := range []string{
		"http://internal.test/",
		"http://127.0.0.1:8080/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/",
	} {
		if _, err := f.Get(context.Background(), rawURL, 1024); !errors.Is(err, ErrBlockedURL) {
			t.Fatalf("Get(%s) err = %v, want ErrBlockedURL", rawURL, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("blocked target reached proxy %d times", hits.Load())
	}
}

func TestHTTPFetcherProxyRedirectToPrivateBlocked(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "http://internal.test/secret", http.StatusFound)
	}))
	defer proxy.Close()

	f := NewHTTPFetcher()
	f.Resolver = stubResolver{
		"internal.test": {net.ParseIP("10.0.0.5")},
		"public.test":   {net.ParseIP("93.184.216.34")},
	}
	f.Proxy = proxyFuncFor(t, proxy.URL)

	if _, err := f.Get(context.Background(), "http://public.test/start", 1024); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("redirect err = %v, want ErrBlockedURL", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("proxy hits = %d, want 1", hits.Load())
	}
}

func TestHTTPFetcherProxyConfigError(t *testing.T) {
	f := NewHTTPFetcher()
	f.Resolver = stubResolver{"public.test": {net.ParseIP("93.184.216.34")}}
	f.Proxy = func(*url.URL) (*url.URL, error) {
		return nil, errors.New("bad proxy url")
	}

	_, err := f.Get(context.Background(), "http://public.test/", 1024)
	if err == nil || !strings.Contains(err.Error(), "proxy") {
		t.Fatalf("err = %v, want proxy configuration error", err)
	}
}

func TestHTTPFetcherDirectWhenProxyNil(t *testing.T) {
	f, _ := testHTTPFetcher(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("direct"))
	}), nil)
	f.Proxy = func(*url.URL) (*url.URL, error) { return nil, nil }

	resp, err := f.Get(context.Background(), "http://public.test/", 1024)
	if err != nil {
		t.Fatalf("direct Get: %v", err)
	}
	if string(resp.Body) != "direct" {
		t.Fatalf("body = %q, want direct", resp.Body)
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u
}

func proxyFuncFor(t *testing.T, raw string) func(*url.URL) (*url.URL, error) {
	t.Helper()
	proxyURL := mustParseURL(t, raw)
	return func(*url.URL) (*url.URL, error) { return proxyURL, nil }
}
