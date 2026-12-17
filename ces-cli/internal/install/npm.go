package install

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/internal/protocol"
)

const toolRunTimeout = 10 * time.Minute

var exactNPMVersion = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?$`)

type NPMDriver struct{}

func (d *NPMDriver) Name() string { return protocol.DriverNPM }

func (d *NPMDriver) Apply(ctx context.Context, req ApplyRequest, runner Runner) (ApplyResult, error) {
	spec := req.Target.Install.NPM
	if spec == nil {
		return ApplyResult{}, fmt.Errorf("target %s: missing npm spec", req.Target.ID)
	}
	name, err := splitExactPackage(spec.Package)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("target %s: %w", req.Target.ID, err)
	}
	out, err := runner.Run(ctx, []string{"npm", "install", "-g", spec.Package}, RunOptions{Timeout: toolRunTimeout})
	if err != nil {
		return ApplyResult{}, fmt.Errorf("npm install failed: %w %s", err, firstNonEmptyLine(out.Stderr))
	}
	if err := runVerify(ctx, req.Target, spec.Command, runner); err != nil {
		recErr := recoverNPM(ctx, runner, name, req.Observation)
		if recErr != nil {
			return ApplyResult{}, fmt.Errorf("%v; rollback failed: %v", err, recErr)
		}
		if old := normalizeVersion(req.Observation.Version); req.Observation.Found && old != "" {
			return ApplyResult{}, fmt.Errorf("%v; restored %s@%s", err, name, old)
		}
		return ApplyResult{}, fmt.Errorf("%v; removed newly installed package (no previous version to restore)", err)
	}
	return ApplyResult{
		Action: actionFor(req.Observation.Version, req.Target.Version),
		From:   req.Observation.Version,
		To:     req.Target.Version,
	}, nil
}

func recoverNPM(ctx context.Context, runner Runner, name string, obs inventory.Observation) error {
	if obs.Found {
		if old := normalizeVersion(obs.Version); old != "" && exactNPMVersion.MatchString(old) {
			out, err := runner.Run(ctx, []string{"npm", "install", "-g", name + "@" + old}, RunOptions{Timeout: toolRunTimeout})
			if err != nil {
				return fmt.Errorf("%w %s", err, firstNonEmptyLine(out.Stderr))
			}
			return nil
		}
	}
	out, err := runner.Run(ctx, []string{"npm", "uninstall", "-g", name}, RunOptions{Timeout: toolRunTimeout})
	if err != nil {
		return fmt.Errorf("%w %s", err, firstNonEmptyLine(out.Stderr))
	}
	return nil
}

func splitExactPackage(spec string) (string, error) {
	at := strings.LastIndex(spec, "@")
	if at <= 0 || at == len(spec)-1 {
		return "", fmt.Errorf("npm package must be exact name@version")
	}
	name := spec[:at]
	version := spec[at+1:]
	if !exactNPMVersion.MatchString(version) {
		return "", fmt.Errorf("npm package %q is not an exact version", spec)
	}
	return name, nil
}
