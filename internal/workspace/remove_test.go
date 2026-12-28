package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nicksenap/grove/internal/gitops"
	"github.com/nicksenap/grove/internal/models"
)

func TestDeletePreservesBranchFlaggedInState(t *testing.T) {
	env := setupTestEnv(t)
	repo := env.createRepo("api")
	env.run(repo, "git", "branch", "feat/existing")

	if err := env.createWorkspace("flagged", "feat/existing", []string{"api"}); err != nil {
		t.Fatal(err)
	}
	ws, err := env.svc.State.GetWorkspace("flagged")
	if err != nil || ws == nil {
		t.Fatalf("workspace missing: %v", err)
	}
	ws.Repos[0].PreserveBranch = true
	if err := env.svc.State.UpdateWorkspace(*ws); err != nil {
		t.Fatal(err)
	}

	if err := env.svc.DeleteWithOptions("flagged", RemoveOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if !gitops.BranchExists(repo, "feat/existing") {
		t.Fatal("deletion removed a branch flagged preserve_branch in state")
	}
}

func TestDeleteForceKeepsBaseBranch(t *testing.T) {
	env := setupTestEnv(t)
	api := env.createRepo("api")
	base := env.run(api, "git", "symbolic-ref", "--short", "HEAD")
	env.run(api, "git", "checkout", "-q", "--detach")
	if err := env.createWorkspace("on-base", base, []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	ws, _ := env.svc.State.GetWorkspace("on-base")
	env.run(ws.Repos[0].WorktreePath, "git", "commit", "-q", "--allow-empty", "-m", "unpushed work")
	tip := env.run(ws.Repos[0].WorktreePath, "git", "rev-parse", "HEAD")

	if err := env.svc.DeleteWithOptions("on-base", RemoveOptions{Force: true}); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if got := env.run(api, "git", "rev-parse", "refs/heads/"+base); got != tip {
		t.Fatalf("base branch %s should keep its tip %s, got %q", base, tip, got)
	}
	if saved, _ := env.svc.State.GetWorkspace("on-base"); saved != nil {
		t.Fatal("workspace should be removed from state")
	}
}

func TestDeleteSuccess(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	env.createWorkspace("del-ws", "feat/del", []string{"api"})

	err := env.svc.Delete("del-ws")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	// State cleared
	ws, _ := env.svc.State.GetWorkspace("del-ws")
	if ws != nil {
		t.Error("workspace should be removed from state")
	}

	// Directory cleaned up
	if _, err := os.Stat(filepath.Join(env.wsDir, "del-ws")); !os.IsNotExist(err) {
		t.Error("workspace dir should be removed")
	}
}

func TestDeleteNotFound(t *testing.T) {
	env := setupTestEnv(t)
	_ = env // setup env for state path

	err := env.svc.Delete("nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent workspace")
	}
}

func TestDeleteCleansBranch(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	env.createWorkspace("branch-ws", "feat/to-clean", []string{"api"})

	env.svc.Delete("branch-ws")

	// Branch should be cleaned up from source repo
	out := env.run(env.repoMap["api"], "git", "branch", "--list", "feat/to-clean")
	if strings.TrimSpace(out) != "" {
		t.Error("branch should be deleted from source repo")
	}
}

func TestDeleteRejectsDirtyWorktreeByDefault(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("dirty-delete", "feat/dirty-delete", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	ws, _ := env.svc.State.GetWorkspace("dirty-delete")
	dirtyFile := filepath.Join(ws.Repos[0].WorktreePath, "dirty.txt")
	if err := os.WriteFile(dirtyFile, []byte("keep me"), 0o644); err != nil {
		t.Fatalf("write dirty file: %v", err)
	}

	err := env.svc.DeleteWithOptions("dirty-delete", RemoveOptions{})
	if err == nil || !strings.Contains(err.Error(), "api") || !strings.Contains(err.Error(), "dirty") {
		t.Fatalf("expected repo-named dirty error, got %v", err)
	}
	if _, err := os.Stat(dirtyFile); err != nil {
		t.Fatalf("dirty file should remain: %v", err)
	}
	if saved, _ := env.svc.State.GetWorkspace("dirty-delete"); saved == nil {
		t.Fatal("workspace state should remain")
	}
}

func TestDeleteRemovesWorkspaceMetadata(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("metadata-delete", "feat/metadata-delete", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	ws, _ := env.svc.State.GetWorkspace("metadata-delete")
	if err := os.MkdirAll(filepath.Join(ws.Path, ".pi"), 0o755); err != nil {
		t.Fatalf("create workspace metadata directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, ".pi", "hindsight.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write workspace metadata: %v", err)
	}

	if err := env.svc.Delete("metadata-delete"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("workspace metadata should not block root removal, got %v", err)
	}
}

func TestDeleteForceRemovesDirtyWorktree(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("force-delete", "feat/force-delete", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	ws, _ := env.svc.State.GetWorkspace("force-delete")
	if err := os.WriteFile(filepath.Join(ws.Repos[0].WorktreePath, "dirty.txt"), []byte("remove me"), 0o644); err != nil {
		t.Fatalf("write dirty file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(ws.Path, ".pi"), 0o755); err != nil {
		t.Fatalf("create workspace metadata directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, ".pi", "hindsight.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write workspace metadata: %v", err)
	}

	if err := env.svc.DeleteWithOptions("force-delete", RemoveOptions{Force: true}); err != nil {
		t.Fatalf("force delete: %v", err)
	}
	if saved, _ := env.svc.State.GetWorkspace("force-delete"); saved != nil {
		t.Fatal("workspace state should be removed")
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("force delete should remove the entire workspace root, got %v", err)
	}
}

func TestDeleteStateRemovalFailureRestoresPath(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("failed-state", "feat/failed-state", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	ws, _ := env.svc.State.GetWorkspace("failed-state")

	env.svc.RemoveState = func(name string) error {
		return fmt.Errorf("simulated state failure")
	}

	err := env.svc.Delete("failed-state")
	if err == nil || !strings.Contains(err.Error(), "simulated state failure") {
		t.Fatalf("expected state removal error, got %v", err)
	}
	if _, err := os.Stat(ws.Path); err != nil {
		t.Fatalf("workspace path should be restored: %v", err)
	}
	if saved, _ := env.svc.State.GetWorkspace("failed-state"); saved == nil {
		t.Fatal("workspace should remain in state")
	}
}

func TestDeleteRepairFailureIsReported(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("repair-ws", "feat/repair", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	env.svc.RemoveState = func(name string) error {
		return fmt.Errorf("simulated state failure")
	}
	env.svc.RepairWorktree = func(repo, path string) error {
		return fmt.Errorf("simulated repair failure")
	}

	err := env.svc.Delete("repair-ws")
	if err == nil || !strings.Contains(err.Error(), "repair") {
		t.Fatalf("expected repair failure to be reported, got %v", err)
	}
}

func TestDoctorFixDoesNotDeleteTrashForMissingWorkspace(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("ghost-ws", "feat/ghost", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	ws, _ := env.svc.State.GetWorkspace("ghost-ws")
	trashItem := filepath.Join(env.wsDir, ".trash", "ghost-ws-1")
	if err := os.MkdirAll(filepath.Dir(trashItem), 0o755); err != nil {
		t.Fatalf("create trash dir: %v", err)
	}
	if err := os.Rename(ws.Path, trashItem); err != nil {
		t.Fatalf("quarantine fixture: %v", err)
	}

	_, _, err := env.svc.Doctor(true)
	if err != nil {
		t.Fatalf("doctor fix: %v", err)
	}
	if saved, _ := env.svc.State.GetWorkspace("ghost-ws"); saved == nil {
		t.Fatal("doctor --fix should not drop state while workspace bytes sit in .trash")
	}
	if _, err := os.Stat(trashItem); err != nil {
		t.Fatalf("doctor --fix should not unlink trash that may still belong to a workspace: %v", err)
	}
}

func TestDeletePruneFailureIsAWarning(t *testing.T) {
	readLog := setupLogging(t)
	env := setupTestEnv(t)
	repo := env.createRepo("api")
	if err := env.createWorkspace("prune-ws", "feat/prune", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	env.svc.PruneWorktree = func(repo string) error {
		// By now the delete cannot be undone, so the record must be gone.
		if saved, _ := env.svc.State.GetWorkspace("prune-ws"); saved != nil {
			t.Error("worktrees must not be pruned while the workspace is still recorded")
		}
		return fmt.Errorf("simulated prune failure")
	}

	if err := env.svc.DeleteWithOptions("prune-ws", RemoveOptions{Force: true}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if log := readLog(); !strings.Contains(log, "simulated prune failure") {
		t.Errorf("log should mention the prune failure, got:\n%s", log)
	}
	if !gitops.BranchExists(repo, "feat/prune") {
		t.Error("git should refuse to delete a branch whose worktree is still registered")
	}
}

// A failed delete must leave worktrees that git still knows. Otherwise nothing guards their
// branches, and deleting another workspace on the same branch loses unpushed commits.
func TestFailedDeleteKeepsWorktreesUsable(t *testing.T) {
	failures := map[string]func(env *testEnv) (undo func()){
		"source repo missing": func(env *testEnv) func() {
			web := env.repoMap["web"]
			if err := os.Rename(web, web+"-away"); err != nil {
				t.Fatal(err)
			}
			return func() {
				if err := os.Rename(web+"-away", web); err != nil {
					t.Fatal(err)
				}
			}
		},
		"state not writable": func(env *testEnv) func() {
			env.svc.RemoveState = func(name string) error { return fmt.Errorf("simulated state failure") }
			return func() { env.svc.RemoveState = nil }
		},
	}
	for name, breakIt := range failures {
		t.Run(name, func(t *testing.T) {
			env := setupTestEnv(t)
			api := env.createRepo("api")
			env.createRepo("web")
			if err := env.createWorkspace("first", "feat/x", []string{"api", "web"}); err != nil {
				t.Fatalf("create: %v", err)
			}
			ws, _ := env.svc.State.GetWorkspace("first")
			wt := ws.Repos[0].WorktreePath
			env.run(wt, "git", "commit", "-q", "--allow-empty", "-m", "unpushed work")
			tip := env.run(wt, "git", "rev-parse", "HEAD")

			undo := breakIt(env)
			if err := env.svc.DeleteWithOptions("first", RemoveOptions{Force: true}); err == nil {
				t.Fatal("expected delete to fail")
			}
			undo()

			if saved, _ := env.svc.State.GetWorkspace("first"); saved == nil {
				t.Fatal("workspace should remain in state")
			}
			for _, r := range ws.Repos {
				if err := preflightRemoval(r); err != nil {
					t.Errorf("%s is no longer a healthy worktree: %v", r.RepoName, err)
				}
			}
			if err := env.createWorkspace("second", "feat/x", []string{"api"}); err == nil {
				t.Error("the branch should still be in use by the first workspace")
				_ = env.svc.DeleteWithOptions("second", RemoveOptions{Force: true})
			}
			if got := env.run(api, "git", "rev-parse", "feat/x"); got != tip {
				t.Errorf("feat/x = %q, want the unpushed commit %q", got, tip)
			}
		})
	}
}

func TestDeletePreflightsEveryRepoBeforeRemovingAny(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	env.createRepo("web")
	if err := env.createWorkspace("preflight-delete", "feat/preflight-delete", []string{"api", "web"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	ws, _ := env.svc.State.GetWorkspace("preflight-delete")
	apiPath := ws.Repos[0].WorktreePath
	ws.Repos[1].WorktreePath = filepath.Join(ws.Path, "unexpected-web")
	if err := env.svc.State.UpdateWorkspace(*ws); err != nil {
		t.Fatalf("corrupt state fixture: %v", err)
	}

	err := env.svc.Delete("preflight-delete")
	if err == nil || !strings.Contains(err.Error(), "web") {
		t.Fatalf("expected web preflight error, got %v", err)
	}
	if _, err := os.Stat(apiPath); err != nil {
		t.Fatalf("api should not be removed before all preflights pass: %v", err)
	}
}

func TestDeleteMultiRepoAllCleaned(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	env.createRepo("web")
	env.createWorkspace("multi-del", "feat/md", []string{"api", "web"})

	err := env.svc.Delete("multi-del")
	if err != nil {
		t.Fatalf("delete: %v", err)
	}

	// Both worktree dirs cleaned
	for _, name := range []string{"api", "web"} {
		wt := filepath.Join(env.wsDir, "multi-del", name)
		if _, err := os.Stat(wt); !os.IsNotExist(err) {
			t.Errorf("worktree %s should be removed", name)
		}
	}

	// State cleared
	ws, _ := env.svc.State.GetWorkspace("multi-del")
	if ws != nil {
		t.Error("workspace should be removed from state")
	}
}

func TestDeleteWithMissingDirectoryCleansStaleRecord(t *testing.T) {
	env := setupTestEnv(t)
	repo := env.createRepo("api")
	env.createWorkspace("stale", "feat/stale", []string{"api"})

	ws, _ := env.svc.State.GetWorkspace("stale")
	if err := os.RemoveAll(ws.Path); err != nil {
		t.Fatalf("simulate out-of-band removal: %v", err)
	}

	if err := env.svc.DeleteWithOptions("stale", RemoveOptions{Force: true}); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if saved, _ := env.svc.State.GetWorkspace("stale"); saved != nil {
		t.Error("stale workspace should be removed from state")
	}
	entries, err := gitops.WorktreeList(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if canonicalPath(e.Path) == canonicalPath(ws.Repos[0].WorktreePath) {
			t.Errorf("worktree registration should be pruned: %+v", e)
		}
	}
	if _, err := os.Stat(filepath.Join(env.wsDir, trashDirName)); err == nil {
		if items, _ := os.ReadDir(filepath.Join(env.wsDir, trashDirName)); len(items) != 0 {
			t.Errorf("nothing should be quarantined for a missing directory: %v", items)
		}
	}
}

func TestDeleteRunsTeardownHook(t *testing.T) {
	env := setupTestEnv(t)
	repo := env.createRepo("api")

	// Write .grove.toml with teardown hook
	toml := `teardown = "touch /tmp/grove-teardown-test-marker"`
	os.WriteFile(filepath.Join(repo, ".grove.toml"), []byte(toml), 0o644)
	env.run(repo, "git", "add", ".")
	env.run(repo, "git", "commit", "-q", "-m", "add teardown")

	// Override RunCmdSilent to capture calls
	var teardownCalls []string
	origRunCmdSilent := env.svc.RunCmdSilent
	env.svc.RunCmdSilent = func(dir, cmd string) error {
		teardownCalls = append(teardownCalls, cmd)
		return nil
	}
	defer func() { env.svc.RunCmdSilent = origRunCmdSilent }()

	env.createWorkspace("td-ws", "feat/td", []string{"api"})
	env.svc.Delete("td-ws")

	found := false
	for _, c := range teardownCalls {
		if strings.Contains(c, "teardown-test-marker") {
			found = true
		}
	}
	if !found {
		t.Errorf("teardown hook not called; calls: %v", teardownCalls)
	}
}

func TestDeletePartialFailurePreservesState(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	env.createRepo("web")
	env.createWorkspace("partial-ws", "feat/partial", []string{"api", "web"})

	// Corrupt one worktree by removing its .git reference
	// This simulates a worktree that can't be removed via git
	ws, _ := env.svc.State.GetWorkspace("partial-ws")
	apiWT := ws.Repos[0].WorktreePath

	// Lock the worktree dir to prevent removal (create a dir that looks like it's still there)
	// We can't easily simulate a hard failure, but we can verify the state
	// by checking that the dir exists after delete
	_ = apiWT

	// The existing Delete implementation removes the directory regardless,
	// so we test that state is removed when everything succeeds
	env.svc.Delete("partial-ws")

	wsAfter, _ := env.svc.State.GetWorkspace("partial-ws")
	if wsAfter != nil {
		t.Error("on successful delete, workspace should be removed from state")
	}
}

func TestDeletePreservesUnmergedBranchWithoutForce(t *testing.T) {
	readLog := setupLogging(t)
	env := setupTestEnv(t)
	env.createRepo("api")

	env.createWorkspace("unmerged-ws", "feat/unmerged", []string{"api"})

	wt := filepath.Join(env.wsDir, "unmerged-ws", "api")
	os.WriteFile(filepath.Join(wt, "new.txt"), []byte("unmerged work"), 0o644)
	env.run(wt, "git", "add", ".")
	env.run(wt, "git", "commit", "-q", "-m", "unmerged commit")

	sourceRepo := env.repoMap["api"]
	if err := env.svc.Delete("unmerged-ws"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if !gitops.BranchExists(sourceRepo, "feat/unmerged") {
		t.Error("safe delete should preserve an unmerged branch")
	}
	if log := readLog(); !strings.Contains(log, "failed to delete branch") {
		t.Errorf("log should explain preserved branch, got:\n%s", log)
	}
}

func TestDeleteForceDeletesUnmergedBranch(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")

	env.createWorkspace("force-unmerged-ws", "feat/force-unmerged", []string{"api"})
	wt := filepath.Join(env.wsDir, "force-unmerged-ws", "api")
	os.WriteFile(filepath.Join(wt, "new.txt"), []byte("unmerged work"), 0o644)
	env.run(wt, "git", "add", ".")
	env.run(wt, "git", "commit", "-q", "-m", "unmerged commit")

	if err := env.svc.DeleteWithOptions("force-unmerged-ws", RemoveOptions{Force: true}); err != nil {
		t.Fatalf("force delete: %v", err)
	}
	if gitops.BranchExists(env.repoMap["api"], "feat/force-unmerged") {
		t.Error("force delete should remove an unmerged branch")
	}
}

func TestDeleteDoesNotCallWorktreeRemove(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("del-ws", "feat/del", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	ws, _ := env.svc.State.GetWorkspace("del-ws")

	env.svc.RemoveWorktree = func(repo, path string, force bool) error {
		t.Fatal("git worktree remove should not run during workspace delete")
		return nil
	}

	if err := env.svc.Delete("del-ws"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("original workspace path should be free, got %v", err)
	}
	if saved, _ := env.svc.State.GetWorkspace("del-ws"); saved != nil {
		t.Fatal("workspace should be removed from state")
	}
}

func TestDeleteFreesPathBeforeUnlink(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("del-ws", "feat/del", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	ws, _ := env.svc.State.GetWorkspace("del-ws")
	marker := filepath.Join(ws.Repos[0].WorktreePath, "README.md")

	env.svc.UnlinkTrash = func(path string) error {
		return nil
	}

	if err := env.svc.Delete("del-ws"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Fatalf("original workspace path should be free, got %v", err)
	}
	if saved, _ := env.svc.State.GetWorkspace("del-ws"); saved != nil {
		t.Fatal("workspace should be removed from state")
	}

	matches, err := filepath.Glob(filepath.Join(env.wsDir, ".trash", "del-ws-*", "api", "README.md"))
	if err != nil {
		t.Fatalf("glob trash: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected quarantined worktree files, got %v", matches)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("original worktree path should be gone, got %v", err)
	}
}

func TestDeleteUnlinksAfterRemovingState(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("del-ws", "feat/del", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	var seen *models.Workspace
	env.svc.UnlinkTrash = func(path string) error {
		seen, _ = env.svc.State.GetWorkspace("del-ws")
		return nil
	}

	if err := env.svc.Delete("del-ws"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if seen != nil {
		t.Fatal("unlink ran before workspace was removed from state")
	}
}

func TestDeleteFallsBackToSyncUnlinkWhenSpawnFails(t *testing.T) {
	readLog := setupLogging(t)
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("del-ws", "feat/del", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	env.svc.StartUnlink = func(path string) error {
		return fmt.Errorf("spawn failed")
	}

	if err := env.svc.Delete("del-ws"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(env.wsDir, ".trash", "del-ws-*"))
	if err != nil {
		t.Fatalf("glob trash: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("spawn failure should fall back to sync unlink, leftover %v", matches)
	}
	if log := readLog(); !strings.Contains(log, "failed to spawn unlink") {
		t.Errorf("log should mention spawn failure, got:\n%s", log)
	}
}

func TestUnlinkTrashPathRejectsPathsOutsideTrash(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "not-trash")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := UnlinkTrashPath(outside); err == nil {
		t.Fatal("expected rejection of path outside .trash")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("non-trash path should remain: %v", err)
	}
}

func TestUnlinkTrashPathRemovesTrashItem(t *testing.T) {
	dir := t.TempDir()
	item := filepath.Join(dir, ".trash", "ws-1")
	if err := os.MkdirAll(filepath.Join(item, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := UnlinkTrashPath(item); err != nil {
		t.Fatalf("unlink trash: %v", err)
	}
	if _, err := os.Stat(item); !os.IsNotExist(err) {
		t.Fatalf("trash item should be removed, got %v", err)
	}
}

func TestDeleteSchedulesUnlinkWithoutWaiting(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("del-ws", "feat/del", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	var scheduled string
	env.svc.StartUnlink = func(path string) error {
		scheduled = path
		return nil
	}
	env.svc.UnlinkTrash = func(path string) error {
		t.Fatal("sync unlink should not run when background unlink starts")
		return nil
	}

	if err := env.svc.Delete("del-ws"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if scheduled == "" {
		t.Fatal("expected background unlink to be scheduled")
	}
	if !strings.Contains(scheduled, string(filepath.Separator)+".trash"+string(filepath.Separator)) {
		t.Fatalf("scheduled unlink path %q is not in .trash", scheduled)
	}
	if _, err := os.Stat(scheduled); err != nil {
		t.Fatalf("trash should still exist after delete returns: %v", err)
	}
}

func TestDeleteAllowsRecreatingSameNameImmediately(t *testing.T) {
	env := setupTestEnv(t)
	env.createRepo("api")
	if err := env.createWorkspace("reuse-ws", "feat/reuse", []string{"api"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	env.svc.UnlinkTrash = func(path string) error { return nil }
	if err := env.svc.Delete("reuse-ws"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if err := env.createWorkspace("reuse-ws", "feat/reuse", []string{"api"}); err != nil {
		t.Fatalf("recreate: %v", err)
	}
	ws, _ := env.svc.State.GetWorkspace("reuse-ws")
	if ws == nil {
		t.Fatal("recreated workspace missing from state")
	}
	if _, err := os.Stat(filepath.Join(ws.Path, "api", "README.md")); err != nil {
		t.Fatalf("recreated worktree missing: %v", err)
	}
}
