package install

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/yujinping/ces/internal/protocol"
)

type BrewDriver struct{}

func (d *BrewDriver) Name() string { return protocol.DriverBrew }

func (d *BrewDriver) Apply(ctx context.Context, req ApplyRequest, runner Runner) (ApplyResult, error) {
	spec := req.Target.Install.Brew
	if spec == nil {
		return ApplyResult{}, fmt.Errorf("target %s: missing brew spec", req.Target.ID)
	}
	listOut, listErr := runner.Run(ctx, []string{"brew", "list", "--versions", spec.Formula}, RunOptions{Timeout: time.Minute})
	if listErr == nil {
		if installed := parseBrewVersion(listOut.Stdout, spec.Formula); installed != "" {
			if normalizeVersion(installed) == normalizeVersion(req.Target.Version) {
				return ApplyResult{Action: "unchanged", From: installed, To: req.Target.Version}, nil
			}
			return ApplyResult{}, blocked("brew formula %s is installed at %s; refusing to guess %s", spec.Formula, installed, req.Target.Version)
		}
	} else if errors.Is(listErr, exec.ErrNotFound) {
		return ApplyResult{}, fmt.Errorf("brew is not available: %w", listErr)
	}

	instOut, err := runner.Run(ctx, []string{"brew", "install", spec.Formula}, RunOptions{Timeout: 15 * time.Minute})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("brew install failed: %w %s", err, firstNonEmptyLine(instOut.Stderr))
	}
	if err := runVerify(ctx, req.Target, spec.Command, runner); err != nil {
		unOut, unErr := runner.Run(ctx, []string{"brew", "uninstall", spec.Formula}, RunOptions{Timeout: 10 * time.Minute})
		if unErr != nil {
			return ApplyResult{}, fmt.Errorf("%v; rollback failed: %v %s", err, unErr, firstNonEmptyLine(unOut.Stderr))
		}
		return ApplyResult{}, fmt.Errorf("%v; uninstalled newly installed formula (no previous version to restore)", err)
	}
	return ApplyResult{
		Action: actionFor(req.Observation.Version, req.Target.Version),
		From:   req.Observation.Version,
		To:     req.Target.Version,
	}, nil
}

func parseBrewVersion(out []byte, formula string) string {
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == formula {
			return fields[1]
		}
	}
	return ""
}
