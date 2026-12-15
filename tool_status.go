package main

import (
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
)

// toolStatusRow 是 status 的一行：期望 vs 实际。
type toolStatusRow struct {
	ID       string `json:"id"`
	Manager  string `json:"manager"`
	Expected string `json:"expected"`
	Actual   string `json:"actual,omitempty"`
	Path     string `json:"path,omitempty"`
	Action   string `json:"action"` // ok | install | upgrade | downgrade | blocked | skipped
	Detail   string `json:"detail,omitempty"`
}

func cmdToolStatus(args []string) int {
	fs := flag.NewFlagSet("tool status", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root, jsonOut := commonFlags(fs)
	cfgPath := fs.String("config", "", "配置文件（默认仓库 config 或 ~/.config/skills/config.toml）")
	dir := fs.String("dir", "", "安装目录（默认配置 [tools].dir）")
	if !parseOrFail(fs, args) {
		return 2
	}
	rootDir, err := findRoot(defaultRoot(*root))
	if err != nil {
		return fail(err)
	}
	cfg, _, cerr := loadConfig(rootDir, *cfgPath)
	if cerr != nil {
		return fail(cerr)
	}
	units, uerr := loadToolsDir(rootDir)
	if uerr != nil {
		return fail(uerr)
	}
	registerToolDrivers(cfg)
	override := *dir
	if override != "" {
		override = expandHome(override)
	}
	machine := cfg.machineName()
	rows := make([]toolStatusRow, 0, len(units))
	drift := false
	for _, u := range units {
		if !unitMatchesMachine(u, machine) {
			rows = append(rows, toolStatusRow{ID: u.ID, Manager: u.Manager, Expected: u.Version, Action: "skipped", Detail: "machines 不匹配"})
			continue
		}
		u.Install.Dir = toolInstallDir(u, cfg, override)
		drv, derr := driverFor("tool", u.Manager)
		if derr != nil {
			rows = append(rows, toolStatusRow{ID: u.ID, Manager: u.Manager, Expected: u.Version, Action: "blocked", Detail: derr.Error()})
			drift = true
			continue
		}
		p, perr := drv.Probe(u)
		if perr != nil {
			rows = append(rows, toolStatusRow{ID: u.ID, Manager: u.Manager, Expected: u.Version, Action: "blocked", Detail: perr.Error()})
			drift = true
			continue
		}
		pl, plerr := drv.Plan(u, p)
		if plerr != nil {
			rows = append(rows, toolStatusRow{ID: u.ID, Manager: u.Manager, Expected: u.Version, Action: "blocked", Detail: plerr.Error()})
			drift = true
			continue
		}
		action := statusAction(pl.Action)
		if action != "ok" && action != "skipped" {
			drift = true
		}
		rows = append(rows, toolStatusRow{ID: u.ID, Manager: u.Manager, Expected: u.Version, Actual: p.Version, Path: p.Path, Action: action, Detail: pl.Reason})
	}
	if *jsonOut {
		printJSON(struct {
			Root  string          `json:"root"`
			Tools []toolStatusRow `json:"tools"`
			Drift bool            `json:"drift"`
		}{rootDir, rows, drift})
	} else {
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
			if r.Action == ActionBlocked || r.Action == "blocked" {
				fmt.Printf("%s: %s\n", r.ID, r.Detail)
			}
		}
	}
	if drift {
		return 1
	}
	return 0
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

// defaultRoot 把可能为空的 --root 回落到当前目录。
func defaultRoot(root string) string {
	if root != "" {
		return root
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}
