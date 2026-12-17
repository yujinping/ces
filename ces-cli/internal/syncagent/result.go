package syncagent

import (
	"regexp"
	"strings"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/internal/protocol"
)

type Result struct {
	Surface string `json:"surface"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Action  string `json:"action"`
	Status  string `json:"status"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func (r Result) toProtocol() protocol.SyncResult {
	return protocol.SyncResult{
		Surface: r.Surface,
		Kind:    r.Kind,
		ID:      r.ID,
		Action:  r.Action,
		Status:  r.Status,
		From:    r.From,
		To:      r.To,
		Reason:  r.Reason,
	}
}

type ClientUpdateResult struct {
	Version string `json:"version"`
	Action  string `json:"action"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

type Summary struct {
	StateID      string              `json:"state_id,omitempty"`
	DryRun       bool                `json:"dry_run,omitempty"`
	Results      []Result            `json:"results"`
	ClientUpdate *ClientUpdateResult `json:"client_update,omitempty"`
}

var versionTokenRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?`)

func normalizeVersion(s string) string {
	return strings.TrimPrefix(strings.TrimSpace(s), "v")
}

func versionsMatch(observed, want string) bool {
	o := normalizeVersion(observed)
	w := normalizeVersion(want)
	if o == "" || w == "" {
		return o == w
	}
	if o == w {
		return true
	}
	for _, tok := range versionTokenRe.FindAllString(o, -1) {
		if normalizeVersion(tok) == w {
			return true
		}
	}
	return false
}

func plannedAction(obs inventory.Observation, targetVersion string) string {
	if !obs.Found {
		return "install"
	}
	switch compareSemver(obs.Version, targetVersion) {
	case -1:
		return "upgrade"
	case 1:
		return "downgrade"
	default:
		return "reinstall"
	}
}

func compareSemver(a, b string) int {
	pa, oka := splitSemver(a)
	pb, okb := splitSemver(b)
	if !oka || !okb {
		return strings.Compare(a, b)
	}
	for i := 0; i < 3; i++ {
		if pa.nums[i] != pb.nums[i] {
			if pa.nums[i] < pb.nums[i] {
				return -1
			}
			return 1
		}
	}
	if pa.pre == pb.pre {
		return 0
	}
	if pa.pre == "" {
		return 1
	}
	if pb.pre == "" {
		return -1
	}
	return strings.Compare(pa.pre, pb.pre)
}

type semver struct {
	nums [3]int
	pre  string
}

func splitSemver(v string) (semver, bool) {
	v = normalizeVersion(v)
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	var p semver
	if i := strings.IndexByte(v, '-'); i >= 0 {
		p.pre = v[i+1:]
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	for i, part := range parts {
		if part == "" {
			return semver{}, false
		}
		n := 0
		for _, c := range part {
			if c < '0' || c > '9' {
				return semver{}, false
			}
			n = n*10 + int(c-'0')
		}
		p.nums[i] = n
	}
	return p, true
}
