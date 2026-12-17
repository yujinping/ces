package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yujinping/ces/internal/protocol"
)

func shaOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestBlobFetchVerifiesAndCaches(t *testing.T) {
	payload := []byte("hello blob")
	sha := shaOf(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	cache := t.TempDir()
	blobs := NewBlobStore(cache)
	path, err := blobs.Fetch(context.Background(), protocol.Artifact{
		URL: srv.URL, SHA256: sha, Size: int64(len(payload)),
	})
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	want := filepath.Join(cache, "blobs", sha)
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("blob content = %q", got)
	}
	ents, _ := os.ReadDir(filepath.Join(cache, "blobs"))
	if len(ents) != 1 {
		t.Fatalf("blobs dir has %d entries, want 1", len(ents))
	}
	// Second fetch must reuse the cached blob without contacting the server.
	srv.Close()
	if _, err := blobs.Fetch(context.Background(), protocol.Artifact{URL: srv.URL, SHA256: sha, Size: int64(len(payload))}); err != nil {
		t.Fatalf("cached Fetch() error = %v", err)
	}
}

func TestBlobFetchFailuresLeaveNoBlob(t *testing.T) {
	payload := []byte("payload")
	sha := shaOf(payload)

	cases := []struct {
		name     string
		artifact protocol.Artifact
		handler  http.HandlerFunc
	}{
		{
			name:     "missing sha",
			artifact: protocol.Artifact{URL: "http://example.com/x"},
		},
		{
			name:     "bad checksum format",
			artifact: protocol.Artifact{URL: "http://example.com/x", SHA256: strings.ToUpper(sha)},
		},
		{
			name:     "download failure",
			artifact: protocol.Artifact{URL: "http://example.com/x", SHA256: sha},
			handler:  func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) },
		},
		{
			name:     "checksum mismatch",
			artifact: protocol.Artifact{URL: "http://example.com/x", SHA256: sha},
			handler:  func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("different")) },
		},
		{
			name:     "too long",
			artifact: protocol.Artifact{URL: "http://example.com/x", SHA256: sha, Size: int64(len(payload) - 1)},
			handler:  func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(payload) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache := t.TempDir()
			if tc.handler != nil {
				srv := httptest.NewServer(tc.handler)
				defer srv.Close()
				tc.artifact.URL = srv.URL
			}
			blobs := NewBlobStore(cache)
			_, err := blobs.Fetch(context.Background(), tc.artifact)
			if err == nil {
				t.Fatal("Fetch() succeeded, want error")
			}
			if tc.name == "missing sha" && !errors.Is(err, protocol.ErrMissingChecksum) {
				t.Fatalf("error = %v, want ErrMissingChecksum", err)
			}
			ents, _ := os.ReadDir(filepath.Join(cache, "blobs"))
			if len(ents) != 0 {
				t.Fatalf("failed fetch left files: %v", ents)
			}
		})
	}
}

func TestBlobFetchConcurrent(t *testing.T) {
	payload := []byte(strings.Repeat("concurrent-", 1000))
	sha := shaOf(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	cache := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			b := NewBlobStore(cache)
			_, errs[i] = b.Fetch(context.Background(), protocol.Artifact{URL: srv.URL, SHA256: sha, Size: int64(len(payload))})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d error = %v", i, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(cache, "blobs", sha))
	if err != nil {
		t.Fatal(err)
	}
	if shaOf(data) != sha {
		t.Fatal("final blob corrupted")
	}
	ents, _ := os.ReadDir(filepath.Join(cache, "blobs"))
	if len(ents) != 1 {
		t.Fatalf("blobs dir has %d entries after concurrent fetch", len(ents))
	}
}
