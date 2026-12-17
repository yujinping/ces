package discover

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"path"
	"strconv"
)

func (d *Discoverer) directDraft(ctx context.Context, u *url.URL, rawURL string) (Draft, error) {
	filename := path.Base(u.Path)
	if filename == "" || filename == "/" || filename == "." {
		return Draft{}, fmt.Errorf("%w: direct url must include a filename", ErrInvalidURL)
	}
	version, versionOK := versionFromFilename(filename)
	osName, arch, platformOK := classifyAsset(filename)

	draft := baseDraft()
	draft.URL = rawURL
	draft.Driver = "release"
	draft.Source = stripArchiveExt(filename)
	draft.LatestVersion = version
	draft.Command = ""
	draft.Assets = []DraftAsset{}
	draft.Warnings = append(draft.Warnings, "direct URL cannot be checked upstream; confirm install method and command name")
	if !versionOK {
		draft.Warnings = append(draft.Warnings, "could not parse a version from the filename; fill version manually")
	}
	if !platformOK {
		draft.Warnings = append(draft.Warnings, "could not infer os/arch from the filename; fill platform manually")
	}

	asset := DraftAsset{
		ID:       "asset",
		Platform: "",
		Filename: filename,
		URL:      rawURL,
		Selected: true,
	}
	if platformOK {
		asset.Platform = osName + "/" + arch
		asset.ID = osName + "-" + arch
	}
	if format := formatOf(filename); format != "" {
		asset.Kind = format
	}

	stream, err := d.fetch.Stream(ctx, rawURL, d.opts.MaxDownloadBytes)
	if err != nil {
		return Draft{}, err
	}
	defer stream.Body.Close()
	if stream.Status < 200 || stream.Status >= 300 {
		return Draft{}, fmt.Errorf("direct: %s returned status %d", rawURL, stream.Status)
	}
	var size int64
	if stream.Header.Get("Content-Length") != "" {
		if n, err := strconv.ParseInt(stream.Header.Get("Content-Length"), 10, 64); err == nil && n > 0 {
			size = n
		}
	}
	if size > d.opts.MaxDownloadBytes {
		draft.Warnings = append(draft.Warnings, "file exceeds download limit; provide sha256 manually")
		draft.ChecksumSource = ChecksumNone
	} else {
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(stream.Body, d.opts.MaxDownloadBytes+1))
		if err != nil {
			return Draft{}, fmt.Errorf("direct: read %s: %w", rawURL, err)
		}
		if n > d.opts.MaxDownloadBytes {
			draft.Warnings = append(draft.Warnings, "file exceeds download limit; provide sha256 manually")
			draft.ChecksumSource = ChecksumNone
		} else {
			asset.SHA256 = hex.EncodeToString(hash.Sum(nil))
			draft.ChecksumSource = ChecksumComputed
		}
	}
	draft.Assets = []DraftAsset{asset}
	return draft, nil
}
