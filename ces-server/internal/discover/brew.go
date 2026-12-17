package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
)

type brewDoc struct {
	Name     string            `json:"name"`
	Versions map[string]string `json:"versions"`
	Bin      json.RawMessage   `json:"bin"`
}

func (d *Discoverer) fetchBrew(ctx context.Context, formula string) (*brewDoc, error) {
	endpoint := strings.TrimRight(d.opts.BrewAPI, "/") + "/formula/" + formula + ".json"
	resp, err := d.fetch.Get(ctx, endpoint, d.opts.MaxBytes)
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("brew: %s returned status %d", endpoint, resp.Status)
	}
	var doc brewDoc
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		return nil, fmt.Errorf("brew: decode formula: %w", err)
	}
	if doc.Name == "" {
		doc.Name = formula
	}
	return &doc, nil
}

func brewCommand(raw json.RawMessage, fallback string) (command string, ambiguous bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return fallback, false
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		if len(list) == 1 {
			return filepath.Base(list[0]), false
		}
		for _, entry := range list {
			if filepath.Base(entry) == fallback {
				return fallback, false
			}
		}
		return "", true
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
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return filepath.Base(single), false
	}
	return fallback, false
}

func (d *Discoverer) brewDraft(ctx context.Context, rawURL, formula string) (Draft, error) {
	doc, err := d.fetchBrew(ctx, formula)
	if err != nil {
		return Draft{}, err
	}
	version := doc.Versions["stable"]
	if version == "" {
		return Draft{}, fmt.Errorf("brew: formula %s has no stable version", formula)
	}
	command, ambiguous := brewCommand(doc.Bin, formula)
	draft := baseDraft()
	draft.URL = rawURL
	draft.Driver = "brew"
	draft.Source = formula
	draft.LatestVersion = version
	draft.ChecksumSource = ChecksumBrew
	draft.Command = command
	draft.Assets = []DraftAsset{}
	if ambiguous {
		draft.Warnings = append(draft.Warnings, "multiple binaries in formula; choose the command name")
	}
	return draft, nil
}
