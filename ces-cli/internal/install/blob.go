package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yujinping/ces/internal/protocol"
)

const (
	defaultHTTPTimeout = 5 * time.Minute
	defaultMaxBlobSize = int64(1 << 30) // 1 GiB
)

type BlobStore struct {
	CacheDir string
	HTTP     *http.Client
	MaxSize  int64
}

func NewBlobStore(cacheDir string) *BlobStore {
	return &BlobStore{
		CacheDir: cacheDir,
		HTTP:     &http.Client{Timeout: defaultHTTPTimeout},
		MaxSize:  defaultMaxBlobSize,
	}
}

// Fetch downloads artifact to the content-addressed cache, verifying length and
// sha256 before the final blob becomes visible. Blobs are only reused by sha256.
func (s *BlobStore) Fetch(ctx context.Context, a protocol.Artifact) (string, error) {
	if a.SHA256 == "" {
		return "", protocol.ErrMissingChecksum
	}
	if !validSHA256(a.SHA256) {
		return "", protocol.ErrInvalidChecksum
	}
	u, err := url.Parse(a.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid artifact url")
	}
	maxSize := s.MaxSize
	if maxSize <= 0 {
		maxSize = defaultMaxBlobSize
	}
	if a.Size > maxSize {
		return "", fmt.Errorf("artifact size %d exceeds limit %d", a.Size, maxSize)
	}

	blobsDir := filepath.Join(s.CacheDir, "blobs")
	finalPath := filepath.Join(blobsDir, a.SHA256)
	if info, err := os.Stat(finalPath); err == nil && info.Mode().IsRegular() {
		if a.Size <= 0 || info.Size() == a.Size {
			return finalPath, nil
		}
		// Size mismatch means the cached blob no longer matches the artifact;
		// drop it and re-download.
		_ = os.Remove(finalPath)
	}
	if err := os.MkdirAll(blobsDir, 0o755); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return "", err
	}
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download artifact: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return "", fmt.Errorf("download artifact: HTTP %d", resp.StatusCode)
	}

	limit := maxSize
	if a.Size > 0 {
		limit = a.Size
	}
	tmp, err := os.CreateTemp(blobsDir, ".download-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		cleanup()
		return "", fmt.Errorf("download artifact: %w", err)
	}
	if written > limit {
		cleanup()
		return "", fmt.Errorf("download artifact: content exceeds declared size")
	}
	if a.Size > 0 && written != a.Size {
		cleanup()
		return "", fmt.Errorf("download artifact: got %d bytes, want %d", written, a.Size)
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	if sum != a.SHA256 {
		cleanup()
		return "", fmt.Errorf("download artifact: sha256 mismatch")
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, finalPath); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return finalPath, nil
}

func validSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isMissing(err error) bool {
	return err != nil && (os.IsNotExist(err) || errors.Is(err, os.ErrNotExist))
}

var _ = strings.TrimSpace
