package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/yujinping/ces/ces-server/internal/catalog"
)

type npmVersion struct {
	Version string          `json:"version"`
	Bin     json.RawMessage `json:"bin"`
}

type npmDoc struct {
	Name     string                `json:"name"`
	DistTags map[string]string     `json:"dist-tags"`
	Versions map[string]npmVersion `json:"versions"`
}

func npmRegistryPath(pkg string) string {
	if strings.HasPrefix(pkg, "@") {
		return strings.Replace(pkg, "/", "%2F", 1)
	}
	return pkg
}

func (d *Discoverer) fetchNPM(ctx context.Context, pkg string) (*npmDoc, error) {
	endpoint := strings.TrimRight(d.opts.NPMRegistry, "/") + "/" + npmRegistryPath(pkg)
	resp, err := d.fetch.Get(ctx, endpoint, d.opts.MaxBytes)
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("npm: %s returned status %d", endpoint, resp.Status)
	}
	var doc npmDoc
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		return nil, fmt.Errorf("npm: decode package: %w", err)
	}
	if doc.Name == "" {
		doc.Name = pkg
	}
	return &doc, nil
}

func binCommand(raw json.RawMessage, fallback string) (command string, ambiguous bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return fallback, false
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return fallback, false
	}
	var mapping map[string]string
	if err := json.Unmarshal(raw, &mapping); err == nil {
		if len(mapping) == 1 {
			for k := range mapping {
				return k, false
			}
		}
		if _, ok := mapping[fallback]; ok {
			return fallback, false
		}
		return "", true
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		return list[0], false
	}
	return fallback, false
}

func npmBaseName(pkg string) string {
	if idx := strings.LastIndex(pkg, "/"); idx >= 0 {
		return pkg[idx+1:]
	}
	return pkg
}

func latestNPMVersion(doc *npmDoc) string {
	if v := doc.DistTags["latest"]; v != "" {
		return v
	}
	names := make([]string, 0, len(doc.Versions))
	for v := range doc.Versions {
		names = append(names, v)
	}
	if v, ok := catalog.LatestVersion(names, false); ok {
		return v
	}
	return ""
}

func (d *Discoverer) npmDraft(ctx context.Context, rawURL, pkg string) (Draft, error) {
	doc, err := d.fetchNPM(ctx, pkg)
	if err != nil {
		return Draft{}, err
	}
	version := latestNPMVersion(doc)
	if version == "" {
		return Draft{}, fmt.Errorf("npm: package %s has no version", pkg)
	}
	base := npmBaseName(pkg)
	command, ambiguous := binCommand(json.RawMessage("null"), base)
	if v, ok := doc.Versions[version]; ok {
		command, ambiguous = binCommand(v.Bin, base)
	}
	draft := baseDraft()
	draft.URL = rawURL
	draft.Driver = "npm"
	draft.Source = pkg
	draft.LatestVersion = version
	draft.ChecksumSource = ChecksumNPM
	draft.Command = command
	draft.Assets = []DraftAsset{}
	if ambiguous {
		draft.Warnings = append(draft.Warnings, "multiple bin entries in package; choose the command name")
	}
	if command == "" {
		draft.Warnings = append(draft.Warnings, "command name is ambiguous; fill it manually")
	}
	if v, ok := doc.Versions[version]; !ok || len(v.Bin) == 0 || string(v.Bin) == "null" {
		draft.Warnings = append(draft.Warnings, "package has no bin metadata; command name inferred from package name")
	}
	return draft, nil
}
