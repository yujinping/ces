package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/internal/protocol"
)

const (
	defaultRunTimeout   = 2 * time.Minute
	defaultRunMaxOutput = 1 << 20
	verifyTimeout       = 30 * time.Second
)

type RunOptions struct {
	Dir       string
	Timeout   time.Duration
	MaxOutput int64
}

type Output struct {
	Stdout []byte
	Stderr []byte
}

type Runner interface {
	Run(ctx context.Context, argv []string, opts RunOptions) (Output, error)
}

// ExecRunner executes argv directly without a shell, with a timeout and
// bounded output capture.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, argv []string, opts RunOptions) (Output, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return Output{}, errors.New("empty command")
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	maxOut := opts.MaxOutput
	if maxOut <= 0 {
		maxOut = defaultRunMaxOutput
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	stdout := &limitedBuffer{max: maxOut}
	stderr := &limitedBuffer{max: maxOut}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return Output{}, fmt.Errorf("command %s timed out", filepath.Base(argv[0]))
	}
	if stdout.overflow || stderr.overflow {
		return Output{}, fmt.Errorf("command %s output exceeded limit", filepath.Base(argv[0]))
	}
	out := Output{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes()}
	if err != nil {
		return out, fmt.Errorf("command %s failed: %w", filepath.Base(argv[0]), err)
	}
	return out, nil
}

type limitedBuffer struct {
	buf      bytes.Buffer
	max      int64
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if int64(b.buf.Len())+int64(len(p)) > b.max {
		b.overflow = true
		if remaining := b.max - int64(b.buf.Len()); remaining > 0 {
			b.buf.Write(p[:remaining])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

type ApplyRequest struct {
	Target      protocol.ToolTarget
	Observation inventory.Observation
}

type ApplyResult struct {
	Action         string
	From           string
	To             string
	CommandPath    string
	InstalledFiles []string
}

type Driver interface {
	Name() string
	Apply(ctx context.Context, req ApplyRequest, runner Runner) (ApplyResult, error)
}

var versionTokenRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?`)

func normalizeVersion(s string) string {
	return strings.TrimPrefix(strings.TrimSpace(s), "v")
}

func outputMatchesVersion(out []byte, want string) bool {
	w := normalizeVersion(want)
	if w == "" {
		return false
	}
	text := string(out)
	tokens := versionTokenRe.FindAllString(text, -1)
	for _, tok := range tokens {
		if normalizeVersion(tok) == w {
			return true
		}
	}
	if len(tokens) == 0 {
		return strings.Contains(text, strings.TrimSpace(want))
	}
	return false
}

func verifyTargetArgv(target protocol.ToolTarget, resolved string) []string {
	if len(target.Verify) > 0 {
		argv := make([]string, len(target.Verify))
		copy(argv, target.Verify)
		return argv
	}
	return []string{resolved, "--version"}
}

func runVerify(ctx context.Context, target protocol.ToolTarget, resolved string, runner Runner) error {
	argv := verifyTargetArgv(target, resolved)
	out, err := runner.Run(ctx, argv, RunOptions{Timeout: verifyTimeout})
	if err != nil {
		return fmt.Errorf("verify %s failed: %w", filepath.Base(argv[0]), err)
	}
	if !outputMatchesVersion(out.Stdout, target.Version) {
		return fmt.Errorf("verify %s reported %q, want %s", filepath.Base(argv[0]), firstNonEmptyLine(out.Stdout), target.Version)
	}
	return nil
}

func firstNonEmptyLine(b []byte) string {
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line != "" {
			if len(line) > 120 {
				line = line[:120] + "..."
			}
			return line
		}
	}
	return ""
}

func actionFor(from, to string) string {
	f := normalizeVersion(from)
	t := normalizeVersion(to)
	if f == "" {
		return "installed"
	}
	switch compareSemver(f, t) {
	case -1:
		return "upgraded"
	case 1:
		return "downgraded"
	default:
		return "reinstalled"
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
