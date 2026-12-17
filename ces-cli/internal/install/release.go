package install

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/yujinping/ces/internal/protocol"
)

const defaultMaxArchiveSize = int64(512 << 20)

type ReleaseDriver struct {
	Blobs          *BlobStore
	Tx             Transaction
	MaxArchiveSize int64
}

func (d *ReleaseDriver) Name() string { return protocol.DriverRelease }

func (d *ReleaseDriver) Apply(ctx context.Context, req ApplyRequest, runner Runner) (ApplyResult, error) {
	spec := req.Target.Install.Release
	if spec == nil {
		return ApplyResult{}, fmt.Errorf("target %s: missing release spec", req.Target.ID)
	}
	if !filepath.IsAbs(spec.Dir) {
		return ApplyResult{}, fmt.Errorf("target %s: release dir must be absolute", req.Target.ID)
	}
	if err := validateCommandName(spec.Command); err != nil {
		return ApplyResult{}, fmt.Errorf("target %s: %w", req.Target.ID, err)
	}
	format, err := artifactFormat(spec.Artifact)
	if err != nil {
		return ApplyResult{}, err
	}
	entry := ""
	if format != "" {
		entry = strings.TrimSpace(spec.Artifact.Entry)
		if entry == "" {
			return ApplyResult{}, fmt.Errorf("target %s: archive artifact requires entry", req.Target.ID)
		}
	}
	blobPath, err := d.Blobs.Fetch(ctx, spec.Artifact)
	if err != nil {
		return ApplyResult{}, err
	}
	if err := os.MkdirAll(spec.Dir, 0o755); err != nil {
		return ApplyResult{}, err
	}
	targetPath := filepath.Join(spec.Dir, spec.Command)
	tmp, err := os.CreateTemp(spec.Dir, ".ces-tmp-*")
	if err != nil {
		return ApplyResult{}, err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	limit := d.maxArchiveSize(spec.Artifact)
	switch format {
	case "":
		err = copyInto(tmp, blobPath)
	case "tar.gz":
		err = extractTarGz(blobPath, entry, tmp, limit)
	case "zip":
		err = extractZip(blobPath, entry, tmp, limit)
	default:
		err = fmt.Errorf("unsupported artifact format %q", format)
	}
	if err != nil {
		cleanup()
		return ApplyResult{}, err
	}
	if err := tmp.Chmod(0o755); err != nil {
		cleanup()
		return ApplyResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return ApplyResult{}, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return ApplyResult{}, err
	}

	rec, err := d.Tx.Replace(tmpPath, targetPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return ApplyResult{}, err
	}
	if err := runVerify(ctx, req.Target, targetPath, runner); err != nil {
		if rbErr := d.Tx.Rollback(rec); rbErr != nil {
			return ApplyResult{}, fmt.Errorf("%v; rollback failed: %v", err, rbErr)
		}
		return ApplyResult{}, err
	}
	if err := d.Tx.Commit(rec); err != nil {
		return ApplyResult{}, fmt.Errorf("install verification succeeded but cleanup failed: %w", err)
	}
	return ApplyResult{
		Action:         actionFor(req.Observation.Version, req.Target.Version),
		From:           req.Observation.Version,
		To:             req.Target.Version,
		CommandPath:    targetPath,
		InstalledFiles: []string{targetPath},
	}, nil
}

func (d *ReleaseDriver) maxArchiveSize(a protocol.Artifact) int64 {
	limit := d.MaxArchiveSize
	if limit <= 0 {
		limit = defaultMaxArchiveSize
	}
	if a.Size > 0 && a.Size < limit {
		limit = a.Size
	}
	return limit
}

func validateCommandName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("empty command name")
	}
	if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return fmt.Errorf("invalid command name %q", name)
	}
	return nil
}

func artifactFormat(a protocol.Artifact) (string, error) {
	f := strings.ToLower(strings.TrimSpace(a.Format))
	switch f {
	case "binary":
		return "", nil
	case "", "tar.gz", "tgz", "targz", "zip":
		if f != "" {
			if f == "tgz" || f == "targz" {
				return "tar.gz", nil
			}
			return f, nil
		}
		u, err := url.Parse(a.URL)
		if err != nil {
			return "", fmt.Errorf("invalid artifact url")
		}
		p := strings.ToLower(u.Path)
		switch {
		case strings.HasSuffix(p, ".tar.gz"), strings.HasSuffix(p, ".tgz"):
			return "tar.gz", nil
		case strings.HasSuffix(p, ".zip"):
			return "zip", nil
		default:
			return "", nil
		}
	default:
		return "", fmt.Errorf("unsupported artifact format %q", a.Format)
	}
}

func copyInto(dst *os.File, srcPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	_, err = io.Copy(dst, src)
	return err
}

func validateArchiveName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("empty archive entry name")
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return fmt.Errorf("absolute archive path %q", name)
	}
	if len(name) >= 2 && name[1] == ':' {
		return fmt.Errorf("absolute archive path %q", name)
	}
	normalized := strings.ReplaceAll(name, `\`, "/")
	for _, part := range strings.Split(normalized, "/") {
		if part == ".." {
			return fmt.Errorf("archive path traversal %q", name)
		}
	}
	return nil
}

func normalizeEntry(entry string) (string, error) {
	if err := validateArchiveName(entry); err != nil {
		return "", err
	}
	cleaned := path.Clean(strings.ReplaceAll(entry, `\`, "/"))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("invalid archive entry %q", entry)
	}
	return cleaned, nil
}

func extractTarGz(blobPath, entry string, w io.Writer, limit int64) error {
	want, err := normalizeEntry(entry)
	if err != nil {
		return err
	}
	f, err := os.Open(blobPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("invalid tar.gz archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid tar archive: %w", err)
		}
		count++
		if count > 1 {
			return fmt.Errorf("archive must contain exactly one entry")
		}
		if err := validateArchiveName(hdr.Name); err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return fmt.Errorf("archive entry %q is not a regular file", hdr.Name)
		}
		if hdr.Size < 0 || hdr.Size > limit {
			return fmt.Errorf("archive entry %q exceeds size limit", hdr.Name)
		}
		cleaned := path.Clean(strings.ReplaceAll(hdr.Name, `\`, "/"))
		if cleaned != want {
			return fmt.Errorf("archive entry %q does not match expected %q", hdr.Name, entry)
		}
		n, err := io.Copy(w, io.LimitReader(tr, limit+1))
		if err != nil {
			return err
		}
		if n > limit {
			return fmt.Errorf("archive entry %q exceeds size limit", hdr.Name)
		}
		if n != hdr.Size {
			return fmt.Errorf("archive entry %q is truncated", hdr.Name)
		}
	}
	if count != 1 {
		return fmt.Errorf("archive must contain exactly one entry")
	}
	return nil
}

func extractZip(blobPath, entry string, w io.Writer, limit int64) error {
	want, err := normalizeEntry(entry)
	if err != nil {
		return err
	}
	zr, err := zip.OpenReader(blobPath)
	if err != nil {
		return fmt.Errorf("invalid zip archive: %w", err)
	}
	defer zr.Close()
	if len(zr.File) != 1 {
		return fmt.Errorf("archive must contain exactly one entry")
	}
	f := zr.File[0]
	if err := validateArchiveName(f.Name); err != nil {
		return err
	}
	mode := f.Mode()
	if mode.IsDir() || mode&(os.ModeSymlink|os.ModeNamedPipe|os.ModeSocket|os.ModeDevice|os.ModeCharDevice|os.ModeIrregular) != 0 {
		return fmt.Errorf("archive entry %q is not a regular file", f.Name)
	}
	if path.Clean(strings.ReplaceAll(f.Name, `\`, "/")) != want {
		return fmt.Errorf("archive entry %q does not match expected %q", f.Name, entry)
	}
	if f.UncompressedSize64 > uint64(limit) {
		return fmt.Errorf("archive entry %q exceeds size limit", f.Name)
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	n, err := io.Copy(w, io.LimitReader(rc, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("archive entry %q exceeds size limit", f.Name)
	}
	if uint64(n) != f.UncompressedSize64 {
		return fmt.Errorf("archive entry %q is truncated", f.Name)
	}
	return nil
}
