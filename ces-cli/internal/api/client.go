// Package api is the strict HTTP client for the ces control-plane sync API.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yujinping/ces/internal/protocol"
)

var (
	ErrRejected         = errors.New("server rejected request")
	ErrUnexpectedStatus = errors.New("unexpected server status")
	ErrInvalidResponse  = errors.New("invalid server response")
	ErrNotJSON          = errors.New("response is not JSON")
	ErrResponseTooLarge = errors.New("response body too large")
	ErrRedirectBlocked  = errors.New("redirect to another host blocked")
)

const defaultMaxBody int64 = 8 << 20

type Client struct {
	BaseURL *url.URL
	Token   string
	HTTP    *http.Client
	MaxBody int64
}

func (c *Client) Sync(ctx context.Context, req protocol.SyncRequest) (protocol.SyncResponse, error) {
	if err := req.Validate(); err != nil {
		return protocol.SyncResponse{}, err
	}
	body, err := c.post(ctx, "api/v1/sync", req)
	if err != nil {
		return protocol.SyncResponse{}, err
	}
	var resp protocol.SyncResponse
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&resp); err != nil {
		return protocol.SyncResponse{}, fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	if err := ensureEOF(dec); err != nil {
		return protocol.SyncResponse{}, err
	}
	if err := resp.Validate(req.DryRun); err != nil {
		return protocol.SyncResponse{}, fmt.Errorf("%w: %w", ErrInvalidResponse, err)
	}
	return resp, nil
}

func (c *Client) Report(ctx context.Context, req protocol.SyncReportRequest) error {
	if err := req.Validate(); err != nil {
		return err
	}
	_, err := c.post(ctx, "api/v1/sync/report", req)
	return err
}

func (c *Client) post(ctx context.Context, path string, payload any) ([]byte, error) {
	if c.BaseURL == nil {
		return nil, errors.New("api client: missing base URL")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	target := c.BaseURL.JoinPath(path)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(data))
	if err != nil {
		return nil, c.sanitizeError(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		if errors.Is(err, ErrRedirectBlocked) {
			return nil, ErrRedirectBlocked
		}
		return nil, c.sanitizeError(fmt.Errorf("sync API request failed (%s): %w", safeLocation(target), err))
	}
	defer resp.Body.Close()

	limit := c.MaxBody
	if limit <= 0 {
		limit = defaultMaxBody
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, c.sanitizeError(fmt.Errorf("read response (%s): %w", safeLocation(target), err))
	}
	if int64(len(body)) > limit {
		return nil, c.sanitizeError(fmt.Errorf("%w: %s", ErrResponseTooLarge, safeLocation(target)))
	}

	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		return nil, c.sanitizeError(fmt.Errorf("%w: HTTP %d %s", ErrRejected, resp.StatusCode, errorSummary(body)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.sanitizeError(fmt.Errorf("%w: HTTP %d %s", ErrUnexpectedStatus, resp.StatusCode, errorSummary(body)))
	}

	ct := resp.Header.Get("Content-Type")
	if ct != "" && !isJSONContentType(ct) {
		return nil, c.sanitizeError(fmt.Errorf("%w: %s", ErrNotJSON, safeLocation(target)))
	}
	if ct == "" && len(bytes.TrimSpace(body)) > 0 && bytes.TrimSpace(body)[0] != '{' {
		return nil, c.sanitizeError(fmt.Errorf("%w: %s", ErrNotJSON, safeLocation(target)))
	}
	return body, nil
}

func (c *Client) httpClient() *http.Client {
	var hc *http.Client
	if c.HTTP == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	} else {
		clone := *c.HTTP
		hc = &clone
		if hc.Timeout == 0 {
			hc.Timeout = 30 * time.Second
		}
	}
	original := hc.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Host != c.BaseURL.Host {
			return ErrRedirectBlocked
		}
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if original != nil {
			return original(req, via)
		}
		return nil
	}
	return hc
}

func ensureEOF(dec *json.Decoder) error {
	var extra struct{}
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing data", ErrInvalidResponse)
	}
	return nil
}

func isJSONContentType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	mt = strings.ToLower(mt)
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}

func errorSummary(body []byte) string {
	if len(body) > 4096 {
		body = body[:4096]
	}
	var parsed struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Error != "" {
			return parsed.Error
		}
		if parsed.Message != "" {
			return parsed.Message
		}
	}
	text := strings.TrimSpace(string(body))
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 200 {
		text = text[:200] + "..."
	}
	return text
}

// safeLocation returns only host and path, never userinfo or query.
func safeLocation(u *url.URL) string {
	if u.Path == "" {
		return u.Host
	}
	return u.Host + "/" + strings.TrimPrefix(u.Path, "/")
}

func (c *Client) sanitizeError(err error) error {
	if err == nil || c.Token == "" {
		return err
	}
	msg := err.Error()
	if !strings.Contains(msg, c.Token) {
		return err
	}
	return errors.New(strings.ReplaceAll(msg, c.Token, "[redacted]"))
}
