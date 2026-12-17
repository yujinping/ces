package install

import (
	"context"
	"fmt"
	"strings"

	"github.com/yujinping/ces/internal/protocol"
)

type SelfDriver struct{}

func (d *SelfDriver) Name() string { return protocol.DriverSelf }

func (d *SelfDriver) Apply(ctx context.Context, req ApplyRequest, runner Runner) (ApplyResult, error) {
	spec := req.Target.Install.Self
	if spec == nil {
		return ApplyResult{}, fmt.Errorf("target %s: missing self spec", req.Target.ID)
	}
	argv, err := expandSelfArgv(spec.Update, spec.Command, req.Target.Version)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("target %s: %w", req.Target.ID, err)
	}
	out, err := runner.Run(ctx, argv, RunOptions{Timeout: toolRunTimeout})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("self update failed: %w %s", err, firstNonEmptyLine(out.Stderr))
	}
	if err := runVerify(ctx, req.Target, spec.Command, runner); err != nil {
		return ApplyResult{}, fmt.Errorf("%v; self update cannot be rolled back automatically", err)
	}
	return ApplyResult{
		Action: actionFor(req.Observation.Version, req.Target.Version),
		From:   req.Observation.Version,
		To:     req.Target.Version,
	}, nil
}

// expandSelfArgv substitutes only the whitelisted {{version}} and {{command}}
// placeholders; the result is still executed as an argv slice, never a shell.
func expandSelfArgv(template []string, command, version string) ([]string, error) {
	if len(template) == 0 {
		return nil, fmt.Errorf("empty self update argv")
	}
	out := make([]string, len(template))
	for i, arg := range template {
		replaced := strings.ReplaceAll(arg, "{{version}}", version)
		replaced = strings.ReplaceAll(replaced, "{{command}}", command)
		if idx := strings.Index(replaced, "{{"); idx >= 0 {
			if strings.Contains(replaced[idx:], "}}") {
				return nil, fmt.Errorf("unknown placeholder in %q", arg)
			}
		}
		if strings.TrimSpace(replaced) == "" {
			return nil, fmt.Errorf("empty self update argument")
		}
		out[i] = replaced
	}
	return out, nil
}
