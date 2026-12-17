package main

import (
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
)

// toolStatusRow 是 status 的一行：repository 清单 vs 本机实际。
type toolStatusRow struct {
	ID       string `json:"id"`
	Manager  string `json:"manager"`
	Expected string `json:"expected"`
	Actual   string `json:"actual,omitempty"`
	Path     string `json:"path,omitempty"`
	Action   string `json:"action"` // ok | install | upgrade | downgrade | ahead | pending | conflict | blocked | skipped
	Detail   string `json:"detail,omitempty"`
}

func cmdToolStatus(args []string) int {
	fs := flag.NewFlagSet("tool status", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repoFlag, refFlag := addRepositoryFlags(fs)
	cfgPath := fs.String("config", "", "用户配置文件（默认 ~/.config/ces/config.toml）")
	dir := fs.String("dir", "", "安装目录（默认用户配置 [tools].dir）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出")
	if !parseOrFail(fs, args) {
		return 2
	}
	if fs.NArg() != 0 {
		return fail(fmt.Errorf("用法: ces tool status [--repository URL] [--ref REF] [--json]"))
	}

	ctx, err := loadManagedRepository(*repoFlag, *refFlag, *cfgPath)
	if err != nil {
		return fail(err)
	}
	registerToolDrivers(ctx.cfg)
	store, err := ctx.pendingStore()
	if err != nil {
		return fail(err)
	}
	reportOtherPending(store, ctx.target)
	pending, err := pendingForTarget(store, ctx.target)
	if err != nil {
		return fail(err)
	}
	units, err := ctx.snapshot.LoadTools()
	if err != nil {
		return fail(err)
	}

	override := expandHome(*dir)
	machine := ctx.cfg.machineName()
	rows := make([]toolStatusRow, 0, len(units)+len(pending))
	seen := map[string]bool{}
	drift := false
	statusOne := func(u Unit, listed bool) toolStatusRow {
		seen[u.ID] = true
		row := toolStatusRow{ID: u.ID, Manager: u.Manager, Expected: u.Version}
		if listed {
			row.Expected = u.Version
		}
		if rec, ok := pending[u.ID]; ok {
			probe, serr := probeToolForStatus(ctx.cfg, u, override, rec)
			if serr != nil {
				row.Action = ActionBlocked
				row.Detail = serr.Error()
				drift = true
				return row
			}
			row.Actual, row.Path = probe.Version, probe.Path
			if listed && probe.Installed && probe.Version == rec.Unit.Version && sameUnitContent(u, rec.Unit) {
				row.Action = "ok"
				row.Detail = "远端已包含待发布版本；下次同步会清理记录"
				return row
			}
			switch {
			case rec.Conflict:
				row.Action = "conflict"
				row.Detail = rec.LastError
				if row.Detail == "" {
					row.Detail = "集合仓库中的同一工具已被其他机器修改"
				}
				drift = true
			case !probe.Installed || probe.Version != rec.Unit.Version:
				row.Action = "conflict"
				actual := probe.Version
				if !probe.Installed {
					actual = "未安装"
				}
				row.Detail = fmt.Sprintf("本机版本是 %s，不是待发布版本 %s；记录不会自动发布", actual, rec.Unit.Version)
				drift = true
			default:
				row.Action = "pending"
				row.Detail = fmt.Sprintf("本机已是版本 %s，但尚未进入集合仓库", rec.Unit.Version)
				drift = true
			}
			return row
		}
		if !listed {
			return row
		}
		if !unitMatchesMachine(u, machine) {
			row.Action = "skipped"
			row.Detail = "machines 不匹配"
			return row
		}
		driver, derr := driverFor("tool", u.Manager)
		if derr != nil {
			row.Action = ActionBlocked
			row.Detail = derr.Error()
			drift = true
			return row
		}
		local := u
		local.Install.Dir = toolInstallDir(u, ctx.cfg, override)
		probe, perr := driver.Probe(local)
		if perr != nil {
			row.Action = ActionBlocked
			row.Detail = perr.Error()
			drift = true
			return row
		}
		row.Actual, row.Path = probe.Version, probe.Path
		if probe.Installed && probe.Version != "" && compareVersion(probe.Version, u.Version) > 0 {
			row.Action = "ahead"
			row.Detail = "本机版本高于集合仓库，且没有待发布记录"
			drift = true
			return row
		}
		plan, plerr := driver.Plan(local, probe)
		if plerr != nil {
			row.Action = ActionBlocked
			row.Detail = plerr.Error()
			drift = true
			return row
		}
		row.Action = statusAction(plan.Action)
		row.Detail = plan.Reason
		if row.Action != "ok" && row.Action != "skipped" {
			drift = true
		}
		return row
	}

	for _, u := range units {
		rows = append(rows, statusOne(u, true))
	}
	for id, rec := range pending {
		if seen[id] {
			continue
		}
		rows = append(rows, statusOne(rec.Unit, false))
	}

	if *jsonOut {
		printJSON(struct {
			Repository string          `json:"repository"`
			Ref        string          `json:"ref"`
			Commit     string          `json:"commit"`
			Tools      []toolStatusRow `json:"tools"`
			Drift      bool            `json:"drift"`
		}{ctx.target.Repo, ctx.target.Ref, ctx.snapshot.Commit(), rows, drift})
	} else {
		fmt.Printf("集合仓库: %s@%s (%s)\n", ctx.target.Repo, ctx.target.Ref, shortSHA(ctx.snapshot.Commit()))
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\t期望\t实际\tMANAGER\t动作")
		for _, r := range rows {
			actual := r.Actual
			if actual == "" {
				actual = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.ID, orDash(r.Expected), actual, r.Manager, r.Action)
		}
		_ = w.Flush()
		for _, r := range rows {
			if r.Detail != "" {
				fmt.Printf("%s: %s\n", r.ID, r.Detail)
			}
		}
	}
	if drift {
		return 1
	}
	return 0
}

func probeToolForStatus(cfg config, u Unit, override string, rec pendingPublication) (Probe, error) {
	if rec.Executable != "" {
		probe := Probe{Path: rec.Executable, Manager: u.Manager}
		if _, err := os.Stat(rec.Executable); err == nil {
			probe.Installed = true
			probe.Version = probeVersion(rec.Executable)
		}
		return probe, nil
	}
	driver, err := driverFor("tool", u.Manager)
	if err != nil {
		return Probe{}, err
	}
	local := u
	if rec.InstallDir != "" {
		local.Install.Dir = expandHome(rec.InstallDir)
	} else {
		local.Install.Dir = toolInstallDir(u, cfg, override)
	}
	probe, err := driver.Probe(local)
	return probe, err
}

func statusAction(planAction string) string {
	switch planAction {
	case ActionSkip:
		return "ok"
	case ActionInstall, ActionUpgrade, ActionDowngrade, ActionBlocked:
		return planAction
	default:
		return planAction
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
