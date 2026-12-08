package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfiguredStateDir(t *testing.T) {
	e := newEnv(t)
	e.createRepo("svc-auth")
	e.init()
	e.writeConfig("state_dir = \"~/state\"\n")
	configPath := filepath.Join(e.groveDir, "config.toml")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	e.mustGW("create", "test-ws", "--branch", "feat/e2e", "--repos", "svc-auth")
	if workspaceNamed(e.listWorkspaces(), "test-ws") == nil {
		t.Error("workspace missing from list")
	}
	if got := e.showWorkspace("test-ws").Name; got != "test-ws" {
		t.Errorf("workspace name = %q, want test-ws", got)
	}
	stateDir := filepath.Join(e.home, "state")
	for _, name := range []string{"state.json", "state.lock"} {
		if _, err := os.Stat(filepath.Join(stateDir, name)); err != nil {
			t.Errorf("configured state directory: %s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(e.groveDir, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected %s in config directory: %v", name, err)
		}
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Error("workspace commands changed config.toml")
	}
}

// A config that cannot be read must not send commands to the default state
// directory: with state_dir set, stale records may still live there.
func TestUnreadableConfigDoesNotFallBackToDefaultState(t *testing.T) {
	e := newEnv(t)
	e.createRepo("svc-auth")
	e.init()
	e.mustGW("create", "stale-ws", "--branch", "feat/stale", "--repos", "svc-auth")
	e.writeConfig("state_dir = \"~/state\"\n")
	e.mustGW("create", "real-ws", "--branch", "feat/real", "--repos", "svc-auth")
	e.writeConfig("state_dir = \"~/state\"\nthis is not toml [\n")

	for _, args := range [][]string{
		{"list"},
		{"ws", "show", "stale-ws"},
		{"status", "stale-ws"},
		{"delete", "stale-ws"},
	} {
		res := e.gw(args...)
		if res.code == 0 {
			t.Errorf("gw %v succeeded with an unparseable config:\n%s", args, res.combined())
		}
		e.requireContains(res.combined(), "parsing config", "gw "+args[0])
	}
	e.requireExists(e.worktree("stale-ws", "svc-auth"))
}

func TestRelativeStateDirIsRejected(t *testing.T) {
	e := newEnv(t)
	e.createRepo("svc-auth")
	e.init()
	e.writeConfig("state_dir = \"state\"\n")

	res := e.gw("create", "test-ws", "--branch", "feat/e2e", "--repos", "svc-auth")
	if res.code == 0 {
		t.Fatalf("create succeeded with a relative state_dir:\n%s", res.combined())
	}
	e.requireContains(res.combined(), "state_dir", "relative state_dir error")
	e.requireMissing(e.workspacePath("test-ws"))
}
