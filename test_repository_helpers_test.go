package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func makeOriginFromWorkspace(t *testing.T, workspace string) string {
	t.Helper()
	if !isDir(filepath.Join(workspace, ".git")) {
		mustGit(t, workspace, "init", "-b", "main")
	}
	origin := filepath.Join(t.TempDir(), "origin.git")
	mustGit(t, filepath.Dir(origin), "init", "--bare", "-b", "main", origin)
	mustGit(t, workspace, "add", "-A")
	mustGit(t, workspace, "commit", "-q", "--allow-empty", "-m", "seed for test")
	mustGit(t, workspace, "remote", "add", "origin", origin)
	mustGit(t, workspace, "push", "-q", "-u", "origin", "main")
	mustGit(t, origin, "symbolic-ref", "HEAD", "refs/heads/main")
	return origin
}

func commitAndPushWorkspace(t *testing.T, workspace, message string) {
	t.Helper()
	mustGit(t, workspace, "add", "-A")
	mustGit(t, workspace, "commit", "-q", "--allow-empty", "-m", message)
	mustGit(t, workspace, "push", "-q", "origin", "main")
}

func writeAutopushConfig(t *testing.T, repo, ref, workspace, binDir, apiURL string, autopush bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	value := "false"
	if autopush {
		value = "true"
	}
	body := "[repository]\nrepo = " + quoteTOML(repo) + "\nref = " + quoteTOML(ref) + "\n" +
		"[workspace]\nroot = " + quoteTOML(workspace) + "\n" +
		"[tools]\ndir = " + quoteTOML(binDir) + "\ngithub_api = " + quoteTOML(apiURL) +
		"\nmirror = " + quoteTOML(apiURL) + "\nautopush = " + value + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeRepositoryOnlyConfig(t *testing.T, repo, ref, workspace, binDir string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[repository]\nrepo = " + quoteTOML(repo) + "\nref = " + quoteTOML(ref) + "\n" +
		"[workspace]\nroot = " + quoteTOML(workspace) + "\n" +
		"[tools]\ndir = " + quoteTOML(binDir) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func remoteToolUnit(t *testing.T, origin, id string) Unit {
	t.Helper()
	body := mustGit(t, origin, "show", "main:"+toolLockRelPath(id))
	u, err := parseUnit([]byte(body), "remote "+id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func quoteTOML(value string) string {
	return strconv.Quote(value)
}
