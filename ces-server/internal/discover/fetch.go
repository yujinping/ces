package discover

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpproxy"
)

var (
	ErrInvalidURL       = errors.New("invalid url")
	ErrBlockedURL       = errors.New("blocked url")
	ErrTooManyRedirects = errors.New("too many redirects")
	ErrResponseTooLarge = errors.New("response too large")
)

// Fetcher is the metadata fetch abstraction used by discover providers. The
// production implementation is HTTPFetcher; tests inject a fake.
type Fetcher interface {
	Get(ctx context.Context, rawURL string, maxBytes int64) (*Response, error)
	Stream(ctx context.Context, rawURL string, maxBytes int64) (*StreamResponse, error)
}

type Response struct {
	FinalURL string
	Status   int
	Header   http.Header
	Body     []byte
}

type StreamResponse struct {
	FinalURL string
	Status   int
	Header   http.Header
	Body     io.ReadCloser
}

type ipResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// HTTPFetcher performs outbound metadata requests with SSRF guards: only
// http/https, no credentials in URLs, DNS results must be public, redirects are
// re-validated and bounded, and bodies are capped.
type HTTPFetcher struct {
	Timeout      time.Duration
	MaxRedirects int
	Resolver     ipResolver
	// Proxy selects an outbound proxy for a target URL. Nil means direct.
	// Requests routed through a proxy still validate the target host resolves
	// to public addresses; only the connection to the operator-configured
	// proxy itself bypasses the blocked-address dial check.
	Proxy        func(*url.URL) (*url.URL, error)
	dialer       *net.Dialer
	// dialHook exists for tests; production leaves it nil.
	dialHook func(ctx context.Context, network, addr string) (net.Conn, error)

	mu              sync.Mutex
	client          *http.Client
	direct          *http.Transport
	proxyTransports map[string]*http.Transport
}

func NewHTTPFetcher() *HTTPFetcher {
	return &HTTPFetcher{
		Timeout:      10 * time.Second,
		MaxRedirects: 5,
		Resolver:     net.DefaultResolver,
		dialer:       &net.Dialer{Timeout: 5 * time.Second},
	}
}

// envProxyFunc reads HTTPS_PROXY, HTTP_PROXY and NO_PROXY from the process
// environment using Go's standard proxy semantics.
func envProxyFunc() func(*url.URL) (*url.URL, error) {
	return httpproxy.FromEnvironment().ProxyFunc()
}

func (f *HTTPFetcher) httpClient() *http.Client {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.client == nil {
		f.client = &http.Client{
			Transport:     f,
			CheckRedirect: f.checkRedirect,
		}
	}
	return f.client
}

// RoundTrip routes each request (including each redirect hop) through the
// configured proxy or the SSRF-guarded direct transport.
func (f *HTTPFetcher) RoundTrip(req *http.Request) (*http.Response, error) {
	proxyURL, err := f.proxyForURL(req.URL)
	if err != nil {
		return nil, err
	}
	if proxyURL == nil {
		return f.directTransport().RoundTrip(req)
	}
	return f.proxyTransport(proxyURL).RoundTrip(req)
}

func (f *HTTPFetcher) proxyForURL(target *url.URL) (*url.URL, error) {
	if f.Proxy == nil {
		return nil, nil
	}
	proxyURL, err := f.Proxy(target)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy configuration: %w", err)
	}
	return proxyURL, nil
}

func (f *HTTPFetcher) directTransport() *http.Transport {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.direct == nil {
		f.direct = f.newTransport(nil, f.dialContext)
	}
	return f.direct
}

func (f *HTTPFetcher) proxyTransport(proxyURL *url.URL) *http.Transport {
	key := proxyURL.String()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.proxyTransports == nil {
		f.proxyTransports = make(map[string]*http.Transport)
	}
	if rt, ok := f.proxyTransports[key]; ok {
		return rt
	}
	rt := f.newTransport(http.ProxyURL(proxyURL), f.plainDialContext)
	f.proxyTransports[key] = rt
	return rt
}

func (f *HTTPFetcher) newTransport(
	proxy func(*http.Request) (*url.URL, error),
	dial func(context.Context, string, string) (net.Conn, error),
) *http.Transport {
	return &http.Transport{
		Proxy:                 proxy,
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
}

// plainDialContext connects to the operator-configured proxy without the
// blocked-address check, since proxies may legitimately live on loopback or a
// private network. Target URLs are still validated before any dial.
func (f *HTTPFetcher) plainDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := f.dialer
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 5 * time.Second}
	}
	return dialer.DialContext(ctx, network, addr)
}

func (f *HTTPFetcher) maxRedirects() int {
	if f.MaxRedirects <= 0 {
		return 5
	}
	return f.MaxRedirects
}

func (f *HTTPFetcher) timeout() time.Duration {
	if f.Timeout <= 0 {
		return 10 * time.Second
	}
	return f.Timeout
}

func (f *HTTPFetcher) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	resolver := f.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if ip, ok := netip.AddrFromSlice(a.IP); ok {
			out = append(out, ip)
		}
	}
	return out, nil
}

// validateURL parses the URL and ensures every resolved address is public.
func (f *HTTPFetcher) validateURL(ctx context.Context, rawURL string) ([]netip.Addr, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: scheme %q", ErrInvalidURL, u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: credentials in url", ErrInvalidURL)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return nil, fmt.Errorf("%w: missing host", ErrInvalidURL)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return nil, fmt.Errorf("%w: host %q is local", ErrBlockedURL, host)
	}
	addrs, err := f.resolve(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve %q: %v", ErrBlockedURL, host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: %q resolved to no addresses", ErrBlockedURL, host)
	}
	for _, addr := range addrs {
		if IsBlockedAddr(addr) {
			return nil, fmt.Errorf("%w: %q resolves to %s", ErrBlockedURL, host, addr)
		}
	}
	return addrs, nil
}

var (
	cgnatPrefix   = netip.MustParsePrefix("100.64.0.0/10")
	metadataV6    = netip.MustParseAddr("fd00:ec2::254")
	metadataV4    = netip.MustParseAddr("169.254.169.254")
	benchmarkNet4 = netip.MustParsePrefix("198.18.0.0/15")
	ietfNet4      = netip.MustParsePrefix("192.0.0.0/24")
	docNet4       = netip.MustParsePrefix("192.0.2.0/24")
	testNet3      = netip.MustParsePrefix("2001:db8::/32")
)

// IsBlockedAddr reports whether addr is loopback, private, link-local,
// multicast, unspecified, CGNAT or a cloud metadata endpoint.
func IsBlockedAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
		return true
	}
	if addr == metadataV4 || addr == metadataV6 {
		return true
	}
	if cgnatPrefix.Contains(addr) || benchmarkNet4.Contains(addr) || ietfNet4.Contains(addr) || docNet4.Contains(addr) || testNet3.Contains(addr) {
		return true
	}
	if addr.Is4() {
		b := addr.As4()
		if b[0] == 0 || b[0] >= 240 {
			return true
		}
	}
	return false
}

func (f *HTTPFetcher) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if f.dialHook != nil {
		return f.dialHook(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	addrs, err := f.resolve(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve %q: %v", ErrBlockedURL, host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: %q resolved to no addresses", ErrBlockedURL, host)
	}
	dialer := f.dialer
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 5 * time.Second}
	}
	var lastErr error
	for _, ip := range addrs {
		if IsBlockedAddr(ip) {
			return nil, fmt.Errorf("%w: %q resolves to %s", ErrBlockedURL, host, ip)
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func (f *HTTPFetcher) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= f.maxRedirects() {
		return ErrTooManyRedirects
	}
	if len(via) > 0 {
		prev := via[len(via)-1]
		if prev.URL.Scheme == "https" && req.URL.Scheme == "http" {
			return fmt.Errorf("%w: https to http redirect downgrade", ErrBlockedURL)
		}
	}
	if _, err := f.validateURL(req.Context(), req.URL.String()); err != nil {
		return err
	}
	return nil
}

func (f *HTTPFetcher) Stream(ctx context.Context, rawURL string, maxBytes int64) (*StreamResponse, error) {
	if _, err := f.validateURL(ctx, rawURL); err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, f.timeout())
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	req.Header.Set("User-Agent", "ces-server/1.0")
	req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.8")
	resp, err := f.httpClient().Do(req)
	if err != nil {
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, err
	}
	if maxBytes > 0 && resp.ContentLength > maxBytes {
		_ = resp.Body.Close()
		cancel()
		return nil, ErrResponseTooLarge
	}
	return &StreamResponse{
		FinalURL: resp.Request.URL.String(),
		Status:   resp.StatusCode,
		Header:   resp.Header,
		Body:     &cancelOnClose{ReadCloser: resp.Body, cancel: cancel},
	}, nil
}

func (f *HTTPFetcher) Get(ctx context.Context, rawURL string, maxBytes int64) (*Response, error) {
	stream, err := f.Stream(ctx, rawURL, maxBytes)
	if err != nil {
		return nil, err
	}
	defer stream.Body.Close()
	var limit int64 = maxBytes
	if limit <= 0 {
		limit = 2 << 20
	}
	body, err := io.ReadAll(io.LimitReader(stream.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, ErrResponseTooLarge
	}
	return &Response{FinalURL: stream.FinalURL, Status: stream.Status, Header: stream.Header, Body: body}, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
