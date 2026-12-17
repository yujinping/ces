package install

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/internal/protocol"
)

type fakeRunner struct {
	calls [][]string
	run   func(argv []string) (Output, error)
}

func (f *fakeRunner) Run(ctx context.Context, argv []string, opts RunOptions) (Output, error) {
	f.calls = append(f.calls, append([]string(nil), argv...))
	if f.run != nil {
		return f.run(argv)
	}
	return Output{Stdout: []byte("1.2.3\n")}, nil
}

func blobFor(t *testing.T, payload []byte) (protocol.Artifact, *BlobStore, string) {
	t.Helper()
	sum := sha256.Sum256(payload)
	sha := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	cache := t.TempDir()
	blobs := NewBlobStore(cache)
	path := filepath.Join(cache, "blobs", sha)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	return protocol.Artifact{URL: srv.URL, SHA256: sha, Size: int64(len(payload))}, blobs, srv.URL
}

func releaseTarget(dir, command, version string, artifact protocol.Artifact) protocol.ToolTarget {
	return protocol.ToolTarget{
		Kind:    "tool",
		ID:      "mytool",
		Version: version,
		Install: protocol.InstallSpec{
			Driver: protocol.DriverRelease,
			Release: &protocol.ReleaseSpec{
				Artifact: artifact,
				Command:  command,
				Dir:      dir,
			},
		},
	}
}

func tarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: e.typeflag}
		if e.linkname != "" {
			hdr.Linkname = e.linkname
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type tarEntry struct {
	name     string
	body     string
	typeflag byte
	linkname string
}

func zipFile(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(e.body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type zipEntry struct {
	name string
	body string
}

func TestReleaseBinaryInstallAndVerify(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	artifact, blobs, _ := blobFor(t, []byte("#!/bin/sh\necho 1.2.3\n"))
	artifact.Format = "binary"
	tx := NewFileTransaction(t.TempDir())
	runner := &fakeRunner{}
	d := &ReleaseDriver{Blobs: blobs, Tx: tx}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)

	res, err := d.Apply(context.Background(), ApplyRequest{
		Target:      target,
		Observation: inventory.Observation{Found: true, Version: "1.0.0"},
	}, runner)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if res.Action != "upgraded" || res.From != "1.0.0" || res.To != "1.2.3" {
		t.Fatalf("result = %+v", res)
	}
	if res.CommandPath != targetPath {
		t.Fatalf("CommandPath = %q, want %q", res.CommandPath, targetPath)
	}
	got, _ := os.ReadFile(targetPath)
	if string(got) != "#!/bin/sh\necho 1.2.3\n" {
		t.Fatalf("installed content = %q", got)
	}
	info, _ := os.Stat(targetPath)
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed file is not executable: %v", info.Mode())
	}
	if len(runner.calls) != 1 || !reflect.DeepEqual(runner.calls[0], []string{targetPath, "--version"}) {
		t.Fatalf("verify calls = %v", runner.calls)
	}
	// No recovery files remain.
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Name() != "mytool" {
			t.Fatalf("leftover file %q", e.Name())
		}
	}
}

func TestReleaseVerifyFailureRestoresOld(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	artifact, blobs, _ := blobFor(t, []byte("new binary"))
	artifact.Format = "binary"
	stateDir := t.TempDir()
	tx := NewFileTransaction(stateDir)
	runner := &fakeRunner{run: func(argv []string) (Output, error) {
		return Output{}, errors.New("verify failed")
	}}
	d := &ReleaseDriver{Blobs: blobs, Tx: tx}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)

	_, err := d.Apply(context.Background(), ApplyRequest{
		Target:      target,
		Observation: inventory.Observation{Found: true, Version: "1.0.0"},
	}, runner)
	if err == nil {
		t.Fatal("Apply() succeeded despite verify failure")
	}
	got, _ := os.ReadFile(targetPath)
	if string(got) != "old" {
		t.Fatalf("target = %q, want old", got)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("leftover files after rollback: %v", ents)
	}
	if n := len(recoveryFiles(t, stateDir)); n != 0 {
		t.Fatalf("recovery records = %d after rollback", n)
	}
}

func TestReleaseVerifyVersionMismatchRestoresOld(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	artifact, blobs, _ := blobFor(t, []byte("new binary"))
	artifact.Format = "binary"
	tx := NewFileTransaction(t.TempDir())
	runner := &fakeRunner{run: func(argv []string) (Output, error) {
		return Output{Stdout: []byte("9.9.9\n")}, nil
	}}
	d := &ReleaseDriver{Blobs: blobs, Tx: tx}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	if _, err := d.Apply(context.Background(), ApplyRequest{Target: target}, runner); err == nil {
		t.Fatal("Apply() succeeded with mismatched verify version")
	}
	got, _ := os.ReadFile(targetPath)
	if string(got) != "old" {
		t.Fatalf("target = %q, want old", got)
	}
}

func TestReleaseVerifiesExplicitArgvVerbatim(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	artifact, blobs, _ := blobFor(t, []byte("new binary"))
	artifact.Format = "binary"
	tx := NewFileTransaction(t.TempDir())
	runner := &fakeRunner{run: func(argv []string) (Output, error) {
		return Output{Stdout: []byte("mytool 1.2.3\n")}, nil
	}}
	d := &ReleaseDriver{Blobs: blobs, Tx: tx}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	target.Verify = []string{"mytool", "version"}
	if _, err := d.Apply(context.Background(), ApplyRequest{Target: target}, runner); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(runner.calls) != 1 || !reflect.DeepEqual(runner.calls[0], []string{"mytool", "version"}) {
		t.Fatalf("verify calls = %v", runner.calls)
	}
	if got, _ := os.ReadFile(targetPath); string(got) != "new binary" {
		t.Fatalf("target = %q", got)
	}
}

func TestReleaseTarGzSingleEntry(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	archive := tarGz(t, []tarEntry{{name: "bin/mytool", body: "tar binary", typeflag: tar.TypeReg}})
	artifact, blobs, _ := blobFor(t, archive)
	artifact.Format = "tar.gz"
	artifact.Entry = "bin/mytool"
	tx := NewFileTransaction(t.TempDir())
	d := &ReleaseDriver{Blobs: blobs, Tx: tx}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	if _, err := d.Apply(context.Background(), ApplyRequest{Target: target}, &fakeRunner{}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	got, _ := os.ReadFile(targetPath)
	if string(got) != "tar binary" {
		t.Fatalf("target = %q", got)
	}
}

func TestReleaseZipSingleEntry(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	archive := zipFile(t, []zipEntry{{name: "mytool", body: "zip binary"}})
	artifact, blobs, _ := blobFor(t, archive)
	artifact.Format = "zip"
	artifact.Entry = "mytool"
	tx := NewFileTransaction(t.TempDir())
	d := &ReleaseDriver{Blobs: blobs, Tx: tx}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	if _, err := d.Apply(context.Background(), ApplyRequest{Target: target}, &fakeRunner{}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	got, _ := os.ReadFile(targetPath)
	if string(got) != "zip binary" {
		t.Fatalf("target = %q", got)
	}
}

func TestReleaseRejectsUnsafeArchives(t *testing.T) {
	cases := map[string]struct {
		makeArchive func() []byte
		format      string
		entry       string
		maxSize     int64
	}{
		"extra file": {
			makeArchive: func() []byte {
				return tarGz(t, []tarEntry{
					{name: "bin/tool", body: "a", typeflag: tar.TypeReg},
					{name: "bin/other", body: "b", typeflag: tar.TypeReg},
				})
			},
			format: "tar.gz", entry: "bin/tool",
		},
		"path traversal": {
			makeArchive: func() []byte {
				return tarGz(t, []tarEntry{{name: "../tool", body: "a", typeflag: tar.TypeReg}})
			},
			format: "tar.gz", entry: "../tool",
		},
		"symlink": {
			makeArchive: func() []byte {
				return tarGz(t, []tarEntry{{name: "bin/tool", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}})
			},
			format: "tar.gz", entry: "bin/tool",
		},
		"empty entry": {
			makeArchive: func() []byte {
				return tarGz(t, []tarEntry{{name: "bin/tool", body: "a", typeflag: tar.TypeReg}})
			},
			format: "tar.gz", entry: "",
		},
		"oversized entry": {
			makeArchive: func() []byte {
				return tarGz(t, []tarEntry{{name: "bin/tool", body: strings.Repeat("x", 64), typeflag: tar.TypeReg}})
			},
			format: "tar.gz", entry: "bin/tool", maxSize: 8,
		},
		"zip path traversal": {
			makeArchive: func() []byte {
				return zipFile(t, []zipEntry{{name: "../evil", body: "a"}})
			},
			format: "zip", entry: "../evil",
		},
		"zip extra file": {
			makeArchive: func() []byte {
				return zipFile(t, []zipEntry{{name: "tool", body: "a"}, {name: "other", body: "b"}})
			},
			format: "zip", entry: "tool",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			targetPath := writeTempFile(t, dir, "mytool", "old")
			artifact, blobs, _ := blobFor(t, tc.makeArchive())
			artifact.Format = tc.format
			artifact.Entry = tc.entry
			if tc.maxSize > 0 {
				artifact.Size = tc.maxSize
			}
			tx := NewFileTransaction(t.TempDir())
			runner := &fakeRunner{}
			d := &ReleaseDriver{Blobs: blobs, Tx: tx}
			target := releaseTarget(dir, "mytool", "1.2.3", artifact)
			_, err := d.Apply(context.Background(), ApplyRequest{Target: target}, runner)
			if err == nil {
				t.Fatal("Apply() succeeded for unsafe archive")
			}
			got, _ := os.ReadFile(targetPath)
			if string(got) != "old" {
				t.Fatalf("target modified on rejected archive: %q", got)
			}
			if len(runner.calls) != 0 {
				t.Fatalf("runner called on rejected archive: %v", runner.calls)
			}
			ents, _ := os.ReadDir(dir)
			if len(ents) != 1 {
				t.Fatalf("leftover files: %v", ents)
			}
		})
	}
}

func TestReleaseNoChecksumRejected(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	artifact := protocol.Artifact{URL: "http://example.com/tool", Format: "binary"}
	d := &ReleaseDriver{Blobs: NewBlobStore(t.TempDir()), Tx: NewFileTransaction(t.TempDir())}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	_, err := d.Apply(context.Background(), ApplyRequest{Target: target}, &fakeRunner{})
	if !errors.Is(err, protocol.ErrMissingChecksum) {
		t.Fatalf("Apply() = %v, want ErrMissingChecksum", err)
	}
	got, _ := os.ReadFile(targetPath)
	if string(got) != "old" {
		t.Fatalf("target modified: %q", got)
	}
}

var _ = time.Second
