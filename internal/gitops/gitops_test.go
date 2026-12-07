package gitops

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// initBareRepo creates a bare git repo and a clone of it for testing.
// Returns (clonePath, barePath). The clone has an initial commit.
func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	bare := filepath.Join(dir, "origin.git")
	clone := filepath.Join(dir, "repo")

	// Create bare repo
	run(t, dir, "git", "init", "--bare", bare)

	// Clone it
	run(t, dir, "git", "clone", bare, clone)

	// Configure user
	run(t, clone, "git", "config", "user.email", "test@test.com")
	run(t, clone, "git", "config", "user.name", "Test")

	// Initial commit on main
	os.WriteFile(filepath.Join(clone, "README.md"), []byte("# test"), 0o644)
	run(t, clone, "git", "add", ".")
	run(t, clone, "git", "commit", "-m", "initial")
	run(t, clone, "git", "push", "origin", "HEAD")

	return clone
}

func run(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	// Filter out GIT_DIR/GIT_WORK_TREE/GIT_INDEX_FILE to prevent leaking
	// from parent process (e.g. when tests run inside a pre-commit hook).
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GIT_DIR=") ||
			strings.HasPrefix(kv, "GIT_WORK_TREE=") ||
			strings.HasPrefix(kv, "GIT_INDEX_FILE=") {
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s failed: %s\n%s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestIsGitRepo(t *testing.T) {
	repo := initTestRepo(t)

	if !IsGitRepo(repo) {
		t.Error("expected true for git repo")
	}

	notRepo := t.TempDir()
	if IsGitRepo(notRepo) {
		t.Error("expected false for non-repo dir")
	}
}

func TestBranchExists(t *testing.T) {
	repo := initTestRepo(t)

	// main/master should exist
	branch := currentBranch(t, repo)
	if !BranchExists(repo, branch) {
		t.Errorf("expected branch %q to exist", branch)
	}

	if BranchExists(repo, "nonexistent-branch") {
		t.Error("expected false for nonexistent branch")
	}
}

func TestCreateAndDeleteBranch(t *testing.T) {
	repo := initTestRepo(t)

	if err := CreateBranch(repo, "feat/test", ""); err != nil {
		t.Fatalf("create: %v", err)
	}

	if !BranchExists(repo, "feat/test") {
		t.Error("branch should exist after creation")
	}

	if err := DeleteBranch(repo, "feat/test", false); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if BranchExists(repo, "feat/test") {
		t.Error("branch should not exist after deletion")
	}
}

func TestCreateBranchWithStartPoint(t *testing.T) {
	repo := initTestRepo(t)
	branch := currentBranch(t, repo)

	if err := CreateBranch(repo, "feat/from-point", "origin/"+branch); err != nil {
		t.Fatalf("create with start point: %v", err)
	}

	if !BranchExists(repo, "feat/from-point") {
		t.Error("branch should exist")
	}
}

func TestCreateBranchDoesNotTrackStartPoint(t *testing.T) {
	repo := initTestRepo(t)
	branch := currentBranch(t, repo)
	// Explicit, so the test does not depend on the user's git configuration.
	run(t, repo, "git", "config", "branch.autoSetupMerge", "true")

	if err := CreateBranch(repo, "feat/no-upstream", "origin/"+branch); err != nil {
		t.Fatalf("create: %v", err)
	}

	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "feat/no-upstream@{upstream}")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("new branch inherited upstream %s", strings.TrimSpace(string(out)))
	}
}

func TestWorktreeAddAndRemove(t *testing.T) {
	repo := initTestRepo(t)

	// Create a branch for the worktree
	CreateBranch(repo, "feat/wt-test", "")

	wtPath := filepath.Join(t.TempDir(), "worktree")

	if err := WorktreeAdd(repo, wtPath, "feat/wt-test"); err != nil {
		t.Fatalf("add: %v", err)
	}

	// Worktree dir should exist
	if _, err := os.Stat(wtPath); os.IsNotExist(err) {
		t.Error("worktree directory should exist")
	}

	// Should appear in list
	entries, err := WorktreeList(repo)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, e := range entries {
		if e.Branch == "feat/wt-test" {
			found = true
		}
	}
	if !found {
		t.Error("worktree should appear in list")
	}

	// Remove
	if err := WorktreeRemove(repo, wtPath, true); err != nil {
		t.Fatalf("remove: %v", err)
	}
}

func TestWorktreePruneDropsMissingDirectory(t *testing.T) {
	repo := initTestRepo(t)
	CreateBranch(repo, "feat/prune-test", "")
	wtPath := filepath.Join(t.TempDir(), "worktree")
	if err := WorktreeAdd(repo, wtPath, "feat/prune-test"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := os.RemoveAll(wtPath); err != nil {
		t.Fatalf("remove worktree dir: %v", err)
	}
	if err := WorktreePrune(repo); err != nil {
		t.Fatalf("prune: %v", err)
	}
	entries, err := WorktreeList(repo)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, e := range entries {
		if e.Branch == "feat/prune-test" {
			t.Fatal("pruned worktree should not remain registered")
		}
	}
}

func TestRemoteBranchExists(t *testing.T) {
	repo := initTestRepo(t)

	// Push a new branch to origin so a remote-tracking ref can exist.
	run(t, repo, "git", "checkout", "-b", "feat/remote-only")
	run(t, repo, "git", "push", "origin", "feat/remote-only")
	run(t, repo, "git", "checkout", "-")
	// Drop the local branch; only the remote-tracking ref should remain.
	run(t, repo, "git", "branch", "-D", "feat/remote-only")

	if !RemoteBranchExists(repo, "feat/remote-only") {
		t.Error("expected remote-tracking ref for feat/remote-only to exist")
	}
	if RemoteBranchExists(repo, "feat/does-not-exist") {
		t.Error("expected false for a branch with no remote-tracking ref")
	}
}

func TestWorktreeAddTracking(t *testing.T) {
	repo := initTestRepo(t)

	// Simulate a PR head branch living on origin.
	run(t, repo, "git", "checkout", "-b", "feat/pr-head")
	os.WriteFile(filepath.Join(repo, "pr.txt"), []byte("pr work"), 0o644)
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "pr commit")
	run(t, repo, "git", "push", "origin", "feat/pr-head")
	run(t, repo, "git", "checkout", "-")
	run(t, repo, "git", "branch", "-D", "feat/pr-head")

	wtPath := filepath.Join(t.TempDir(), "pr-worktree")
	if err := WorktreeAddTracking(repo, wtPath, "feat/pr-head"); err != nil {
		t.Fatalf("tracking add: %v", err)
	}

	// The worktree should be on the PR branch with the PR's file present.
	if _, err := os.Stat(filepath.Join(wtPath, "pr.txt")); os.IsNotExist(err) {
		t.Error("expected PR head content (pr.txt) in tracking worktree")
	}
	br, err := CurrentBranch(wtPath)
	if err != nil {
		t.Fatalf("current branch: %v", err)
	}
	if br != "feat/pr-head" {
		t.Errorf("expected worktree on feat/pr-head, got %q", br)
	}

	// The new local branch should track origin/feat/pr-head.
	upstream, _ := runGit(wtPath, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	if upstream != "origin/feat/pr-head" {
		t.Errorf("expected upstream origin/feat/pr-head, got %q", upstream)
	}

	WorktreeRemove(repo, wtPath, true)
}

func TestWorktreeHasBranch(t *testing.T) {
	repo := initTestRepo(t)

	CreateBranch(repo, "feat/check", "")
	wtPath := filepath.Join(t.TempDir(), "wt")
	WorktreeAdd(repo, wtPath, "feat/check")

	has, err := WorktreeHasBranch(repo, "feat/check")
	if err != nil {
		t.Fatalf("has branch: %v", err)
	}
	if !has {
		t.Error("expected branch to have a worktree")
	}

	has, err = WorktreeHasBranch(repo, "nonexistent")
	if err != nil {
		t.Fatalf("has branch: %v", err)
	}
	if has {
		t.Error("expected false for nonexistent branch")
	}

	// Cleanup
	WorktreeRemove(repo, wtPath, true)
}

func TestWorktreeListParsing(t *testing.T) {
	repo := initTestRepo(t)

	entries, err := WorktreeList(repo)
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	// Should have at least the main worktree
	if len(entries) < 1 {
		t.Error("expected at least 1 worktree entry")
	}

	// Main worktree should have a path
	if entries[0].Path == "" {
		t.Error("expected non-empty path for main worktree")
	}
}

func TestDefaultBranch(t *testing.T) {
	repo := initTestRepo(t)

	branch, err := DefaultBranch(repo)
	if err != nil {
		t.Fatalf("default branch: %v", err)
	}
	// Should be main or master
	if branch != "main" && branch != "master" {
		t.Errorf("expected 'main' or 'master', got %q", branch)
	}
}

func TestRepoStatus(t *testing.T) {
	repo := initTestRepo(t)

	// Clean repo
	status, err := RepoStatus(repo)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status != "" {
		t.Errorf("expected clean, got %q", status)
	}

	// Create a file to make it dirty
	os.WriteFile(filepath.Join(repo, "new.txt"), []byte("dirty"), 0o644)

	status, err = RepoStatus(repo)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status == "" {
		t.Error("expected non-empty status for dirty repo")
	}
}

func TestCurrentBranch(t *testing.T) {
	repo := initTestRepo(t)

	branch, err := CurrentBranch(repo)
	if err != nil {
		t.Fatalf("current branch: %v", err)
	}
	if branch == "" {
		t.Error("expected non-empty branch name")
	}
}

func TestSwitch(t *testing.T) {
	repo := initTestRepo(t)
	home := currentBranch(t, repo)

	if err := CreateBranch(repo, "feat/other", ""); err != nil {
		t.Fatalf("create branch: %v", err)
	}
	if err := Switch(repo, "feat/other", false); err != nil {
		t.Fatalf("switch: %v", err)
	}
	got, err := CurrentBranch(repo)
	if err != nil {
		t.Fatalf("current branch: %v", err)
	}
	if got != "feat/other" {
		t.Errorf("branch after switch: got %q, want feat/other", got)
	}

	if err := Switch(repo, home, false); err != nil {
		t.Fatalf("switch back: %v", err)
	}
}

func TestSwitchDiscard(t *testing.T) {
	repo := initTestRepo(t)
	home := currentBranch(t, repo)
	original, err := os.ReadFile(filepath.Join(repo, "README.md"))
	if err != nil {
		t.Fatalf("read README: %v", err)
	}

	if err := CreateBranch(repo, "feat/other", ""); err != nil {
		t.Fatalf("create branch: %v", err)
	}
	if err := Switch(repo, "feat/other", false); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("dirty"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := Switch(repo, home, true); err != nil {
		t.Fatalf("switch --discard-changes: %v", err)
	}
	got, err := CurrentBranch(repo)
	if err != nil {
		t.Fatalf("current branch: %v", err)
	}
	if got != home {
		t.Errorf("branch: got %q, want %q", got, home)
	}
	content, err := os.ReadFile(filepath.Join(repo, "README.md"))
	if err != nil {
		t.Fatalf("read README: %v", err)
	}
	if string(content) != string(original) {
		t.Errorf("README after discard: got %q, want %q", content, original)
	}
}

func TestSwitchMissingBranch(t *testing.T) {
	repo := initTestRepo(t)
	if err := Switch(repo, "does-not-exist", false); err == nil {
		t.Fatal("expected error switching to missing branch")
	}
}

func TestFetch(t *testing.T) {
	repo := initTestRepo(t)

	// Should succeed (no-op on fresh clone)
	if err := Fetch(repo); err != nil {
		t.Fatalf("fetch: %v", err)
	}
}

func TestRebaseOnto(t *testing.T) {
	repo := initTestRepo(t)
	mainBranch := currentBranch(t, repo)

	// Create a feature branch
	CreateBranch(repo, "feat/rebase", "")
	wtPath := filepath.Join(t.TempDir(), "wt-rebase")
	WorktreeAdd(repo, wtPath, "feat/rebase")

	// Add a commit on main
	os.WriteFile(filepath.Join(repo, "main-change.txt"), []byte("main"), 0o644)
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-m", "main commit")

	// Rebase feature onto main
	if err := RebaseOnto(wtPath, mainBranch); err != nil {
		t.Fatalf("rebase: %v", err)
	}

	// Cleanup
	WorktreeRemove(repo, wtPath, true)
}

func TestCommitsAheadBehind(t *testing.T) {
	repo := initTestRepo(t)
	mainBranch := currentBranch(t, repo)

	// Create feature branch with an extra commit
	CreateBranch(repo, "feat/count", "")
	wtPath := filepath.Join(t.TempDir(), "wt-count")
	WorktreeAdd(repo, wtPath, "feat/count")

	// Configure git user in worktree
	run(t, wtPath, "git", "config", "user.email", "test@test.com")
	run(t, wtPath, "git", "config", "user.name", "Test")

	os.WriteFile(filepath.Join(wtPath, "feature.txt"), []byte("feat"), 0o644)
	run(t, wtPath, "git", "add", ".")
	run(t, wtPath, "git", "commit", "-m", "feature commit")

	ahead, behind, err := CommitsAheadBehind(wtPath, mainBranch)
	if err != nil {
		t.Fatalf("ahead/behind: %v", err)
	}
	if ahead != 1 {
		t.Errorf("expected 1 ahead, got %d", ahead)
	}
	if behind != 0 {
		t.Errorf("expected 0 behind, got %d", behind)
	}

	// Cleanup
	WorktreeRemove(repo, wtPath, true)
}

func TestCanonicalRemoteIdentity(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"https://GitHub.com/Acme/example.git", "github.com/Acme/example"},
		{"git@github.com:Acme/example.git", "github.com/Acme/example"},
		{"ssh://git@github.com/Acme/example.git", "github.com/Acme/example"},
		{"git://github.com/Acme/example", "github.com/Acme/example"},
	}
	for _, tt := range tests {
		got, err := CanonicalRemoteIdentity(tt.input)
		if err != nil {
			t.Fatalf("CanonicalRemoteIdentity(%q): %v", tt.input, err)
		}
		if got != tt.want {
			t.Errorf("CanonicalRemoteIdentity(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestRemoteURL(t *testing.T) {
	repo := initTestRepo(t)

	url := RemoteURL(repo, "origin")
	if url == "" {
		t.Error("expected non-empty URL")
	}
}

func TestRemoteURLNonexistent(t *testing.T) {
	repo := initTestRepo(t)

	url := RemoteURL(repo, "nonexistent")
	if url != "" {
		t.Errorf("expected empty for nonexistent remote, got %q", url)
	}
}

func TestParseRemoteName(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"git@github.com:owner/repo.git", "owner/repo"},
		{"git@github.com:owner/repo", "owner/repo"},
		{"https://github.com/owner/repo.git", "owner/repo"},
		{"https://github.com/owner/repo", "owner/repo"},
		{"git@gitlab.com:org/group/project.git", "org/group/project"},
		{"", ""},
	}
	for _, tt := range tests {
		got := ParseRemoteName(tt.url)
		if got != tt.want {
			t.Errorf("ParseRemoteName(%q) = %q, want %q", tt.url, got, tt.want)
		}
	}
}

func TestResolveBaseBranch(t *testing.T) {
	repo := initTestRepo(t)

	base, err := ResolveBaseBranch(repo)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !strings.HasPrefix(base, "origin/") {
		t.Errorf("expected origin/ prefix, got %q", base)
	}
}

func TestRepoBaseBranchEmpty(t *testing.T) {
	repo := initTestRepo(t)
	// No .grove.toml — should return ""
	base := RepoBaseBranch(repo)
	if base != "" {
		t.Errorf("expected empty, got %q", base)
	}
}

func TestReadGroveConfig(t *testing.T) {
	ClearGroveConfigCache()
	repo := initTestRepo(t)

	// No .grove.toml — should return nil, nil
	cfg, err := ReadGroveConfig(repo)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if cfg != nil {
		t.Error("expected nil for missing .grove.toml")
	}

	// Clear cache and write a .grove.toml
	ClearGroveConfigCache()
	tomlContent := `base_branch = "stage"
setup = "npm install"
run = ["make build", "make serve"]
teardown = "make clean"
`
	os.WriteFile(filepath.Join(repo, ".grove.toml"), []byte(tomlContent), 0o644)

	cfg, err = ReadGroveConfig(repo)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if cfg == nil {
		t.Fatal("expected non-nil config")
	}
	if cfg.BaseBranch != "stage" {
		t.Errorf("base_branch: got %q", cfg.BaseBranch)
	}
	if len(cfg.Setup) != 1 || cfg.Setup[0] != "npm install" {
		t.Errorf("setup: got %v", cfg.Setup)
	}
	if cfg.Teardown != "make clean" {
		t.Errorf("teardown: got %q", cfg.Teardown)
	}
}

func TestGitError(t *testing.T) {
	err := &GitError{Cmd: "status", Stderr: "not a repo"}
	if !strings.Contains(err.Error(), "status") {
		t.Error("error should contain command")
	}
	if !strings.Contains(err.Error(), "not a repo") {
		t.Error("error should contain stderr")
	}
}

func TestWorktreeRepair(t *testing.T) {
	repo := initTestRepo(t)

	CreateBranch(repo, "feat/repair", "")
	wtPath := filepath.Join(t.TempDir(), "wt-repair")
	WorktreeAdd(repo, wtPath, "feat/repair")

	// Repair should succeed (no-op when nothing is broken)
	if err := WorktreeRepair(repo, wtPath); err != nil {
		t.Fatalf("repair: %v", err)
	}

	WorktreeRemove(repo, wtPath, true)
}

func TestDeleteBranchForce(t *testing.T) {
	repo := initTestRepo(t)

	CreateBranch(repo, "feat/force-del", "")

	// Force delete with -D
	if err := DeleteBranch(repo, "feat/force-del", true); err != nil {
		t.Fatalf("force delete: %v", err)
	}

	if BranchExists(repo, "feat/force-del") {
		t.Error("branch should be deleted")
	}
}

func TestPRStatusNoGH(t *testing.T) {
	repo := initTestRepo(t)

	// If gh isn't available or no PR exists, should return nil
	result := PRStatus(repo)
	// Either nil (no gh) or nil (no PR) — both are fine
	if result != nil {
		t.Logf("PR status returned: %v (gh must be available)", result)
	}
}

func TestIsGitURL(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"https://github.com/owner/repo.git", true},
		{"http://github.com/owner/repo.git", true},
		{"https://github.com/owner/repo", true},
		{"git@github.com:owner/repo.git", true},
		{"git@gitlab.com:org/project.git", true},
		{"my-repo", false},
		{"some-local-name", false},
		{"", false},
		{"file:///tmp/repos/my-repo.git", true},
		{"https://", true}, // degenerate but still a URL
	}
	for _, tt := range tests {
		got := IsGitURL(tt.input)
		if got != tt.want {
			t.Errorf("IsGitURL(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestRepoNameFromURL(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{"https://github.com/owner/my-repo.git", "my-repo"},
		{"https://github.com/owner/my-repo", "my-repo"},
		{"git@github.com:owner/my-repo.git", "my-repo"},
		{"git@github.com:owner/my-repo", "my-repo"},
		{"https://github.com/owner/my-repo/", "my-repo"},
		{"https://github.com/owner/my-repo.git/", "my-repo"},
		{"file:///tmp/repos/remote-origin.git", "remote-origin"},
		{"", ""},
	}
	for _, tt := range tests {
		got := RepoNameFromURL(tt.url)
		if got != tt.want {
			t.Errorf("RepoNameFromURL(%q) = %q, want %q", tt.url, got, tt.want)
		}
	}
}

func TestClone(t *testing.T) {
	// Create a bare repo to serve as the "remote"
	dir := t.TempDir()
	bare := filepath.Join(dir, "origin.git")
	run(t, dir, "git", "init", "--bare", bare)

	// Seed it with a commit via a temp clone
	tmp := filepath.Join(dir, "tmp")
	run(t, dir, "git", "clone", bare, tmp)
	run(t, tmp, "git", "config", "user.email", "test@test.com")
	run(t, tmp, "git", "config", "user.name", "Test")
	os.WriteFile(filepath.Join(tmp, "README.md"), []byte("# test"), 0o644)
	run(t, tmp, "git", "add", ".")
	run(t, tmp, "git", "commit", "-m", "initial")
	run(t, tmp, "git", "push", "origin", "HEAD")

	// Clone using our function (bare path acts as a local URL)
	destDir := filepath.Join(dir, "repos")
	os.MkdirAll(destDir, 0o755)

	clonedPath, name, err := Clone(bare, destDir)
	if err != nil {
		t.Fatalf("Clone: %v", err)
	}

	if !IsGitRepo(clonedPath) {
		t.Error("cloned path should be a git repo")
	}
	if name != "origin" {
		t.Errorf("expected name %q, got %q", "origin", name)
	}

	// Clone again — should succeed (repo already exists)
	clonedPath2, _, err := Clone(bare, destDir)
	if err != nil {
		t.Fatalf("Clone (idempotent): %v", err)
	}
	if clonedPath != clonedPath2 {
		t.Errorf("expected same path, got %q vs %q", clonedPath, clonedPath2)
	}
}

func TestCloneConcurrentCallsShareCompletedClone(t *testing.T) {
	dir := t.TempDir()
	bare := filepath.Join(dir, "origin.git")
	run(t, dir, "git", "init", "--bare", bare)
	seed := filepath.Join(dir, "seed")
	run(t, dir, "git", "clone", bare, seed)
	run(t, seed, "git", "config", "user.email", "test@test.com")
	run(t, seed, "git", "config", "user.name", "Test")
	os.WriteFile(filepath.Join(seed, "README.md"), []byte("test"), 0o644)
	run(t, seed, "git", "add", ".")
	run(t, seed, "git", "commit", "-m", "initial")
	run(t, seed, "git", "push", "origin", "HEAD")
	destDir := filepath.Join(dir, "repos")
	os.MkdirAll(destDir, 0o755)

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	paths := make([]string, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			paths[i], _, errs[i] = Clone(bare, destDir)
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Clone[%d]: %v", i, err)
		}
	}
	if paths[0] != paths[1] || !IsGitRepo(paths[0]) {
		t.Fatalf("paths = %v, want one valid clone", paths)
	}
	matches, err := filepath.Glob(filepath.Join(destDir, ".grove-clone-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary clones remained: %v, err=%v", matches, err)
	}
}

func TestCloneExistingRepoWithoutOrigin(t *testing.T) {
	dir := t.TempDir()
	destDir := filepath.Join(dir, "repos")
	os.MkdirAll(destDir, 0o755)
	existing := filepath.Join(destDir, "example")
	run(t, destDir, "git", "init", existing)

	if _, _, err := Clone("https://github.com/acme/example.git", destDir); err == nil || !strings.Contains(err.Error(), "no origin") {
		t.Fatalf("error = %v, want missing origin rejection", err)
	}
}

func TestCloneExistingNonRepo(t *testing.T) {
	dir := t.TempDir()
	destDir := filepath.Join(dir, "repos")
	os.MkdirAll(destDir, 0o755)

	// Create a non-repo directory that would conflict
	os.MkdirAll(filepath.Join(destDir, "origin.git"), 0o755)

	_, _, err := Clone(filepath.Join(dir, "origin.git"), destDir)
	if err == nil {
		t.Error("expected error when destination exists but is not a git repo")
	}
}

func TestClonePathTraversal(t *testing.T) {
	dir := t.TempDir()
	_, _, err := Clone("file:///evil/..", dir)
	if err == nil {
		t.Error("expected error for path traversal URL")
	}
	if !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("expected 'unsafe' in error, got: %v", err)
	}
}

func TestCloneRetryCleanup(t *testing.T) {
	// Speed up retries for testing
	origBackoff := cloneBackoff
	cloneBackoff = 1 * time.Millisecond
	t.Cleanup(func() { cloneBackoff = origBackoff })

	destDir := t.TempDir()

	_, _, err := Clone("file:///nonexistent/repo.git", destDir)
	if err == nil {
		t.Fatal("expected error cloning nonexistent repo")
	}

	// Verify no partial directory remains after exhausted retries
	partial := filepath.Join(destDir, "repo")
	if _, statErr := os.Stat(partial); !os.IsNotExist(statErr) {
		t.Error("partial clone directory should be cleaned up after retries")
	}

	// Verify the error message is propagated
	if !strings.Contains(err.Error(), "nonexistent") {
		t.Errorf("error should reference the URL, got: %v", err)
	}
}

// helper
func currentBranch(t *testing.T, repo string) string {
	t.Helper()
	return run(t, repo, "git", "branch", "--show-current")
}

// ClearGroveConfigCache resets the ReadGroveConfig cache between test cases.
func ClearGroveConfigCache() {
	groveConfigMu.Lock()
	groveConfigCache = make(map[string]*groveConfigEntry)
	groveConfigMu.Unlock()
}

func TestCheckBranchName(t *testing.T) {
	for _, ok := range []string{"feat-x", "erebe/feat-x", "a/b/c"} {
		if err := CheckBranchName(ok); err != nil {
			t.Errorf("CheckBranchName(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"bad..name", "has space", "trailing/", "x.lock", "-dash"} {
		want := fmt.Sprintf("invalid branch name %q", bad)
		if err := CheckBranchName(bad); err == nil || err.Error() != want {
			t.Errorf("CheckBranchName(%q) = %v, want %s", bad, err, want)
		}
	}
}

func TestCheckBranchNameReportsGitFailure(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	err := CheckBranchName("feat-x")
	var gitErr *GitError
	if !errors.As(err, &gitErr) || strings.Contains(err.Error(), "invalid branch name") {
		t.Fatalf("CheckBranchName without git = %v, want the git error", err)
	}
}

func TestCheckBranchNameIgnoresWorkingDirectory(t *testing.T) {
	repo := initTestRepo(t)
	run(t, repo, "git", "checkout", "-q", "-b", "previous")
	run(t, repo, "git", "checkout", "-q", "-")
	t.Chdir(repo)
	if err := CheckBranchName("@{-1}"); err == nil {
		t.Error("CheckBranchName(@{-1}) inside a repository = nil, want error")
	}

	if runtime.GOOS == "windows" {
		return // Windows cannot remove the working directory.
	}
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if err := CheckBranchName("feat-x"); err != nil {
		t.Errorf("CheckBranchName from a deleted directory = %v, want nil", err)
	}
}

func TestDeleteBranchKeepsOriginDefaultBranch(t *testing.T) {
	repo := initTestRepo(t)
	base := currentBranch(t, repo)
	run(t, repo, "git", "checkout", "-q", "--detach")

	err := DeleteBranch(repo, base, true)
	if !errors.Is(err, ErrProtectedBranch) {
		t.Fatalf("expected ErrProtectedBranch, got %v", err)
	}
	if !BranchExists(repo, base) {
		t.Fatalf("base branch %s was deleted", base)
	}
}

func TestDeleteBranchKeepsConfiguredBaseBranch(t *testing.T) {
	repo := initTestRepo(t)
	t.Cleanup(ClearGroveConfigCache)
	ClearGroveConfigCache()
	os.WriteFile(filepath.Join(repo, ".grove.toml"), []byte("base_branch = \"stage\"\n"), 0o644)
	CreateBranch(repo, "stage", "")

	err := DeleteBranch(repo, "stage", true)
	if !errors.Is(err, ErrProtectedBranch) {
		t.Fatalf("expected ErrProtectedBranch, got %v", err)
	}
	if !BranchExists(repo, "stage") {
		t.Fatal("configured base branch stage was deleted")
	}
}

// initLocalRepo creates a repository without a remote on the given branch.
func initLocalRepo(t *testing.T, branch string) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	run(t, filepath.Dir(repo), "git", "init", "-q", "-b", branch, repo)
	run(t, repo, "git", "-c", "user.email=test@test.com", "-c", "user.name=Test", "commit", "-q", "--allow-empty", "-m", "initial")
	return repo
}

func TestDeleteBranchKeepsLocalBaseBranchWithoutRemote(t *testing.T) {
	repo := initLocalRepo(t, "main")
	run(t, repo, "git", "checkout", "-q", "--detach")
	CreateBranch(repo, "feat/x", "")

	if err := DeleteBranch(repo, "main", true); !errors.Is(err, ErrProtectedBranch) {
		t.Fatalf("expected ErrProtectedBranch, got %v", err)
	}
	if !BranchExists(repo, "main") {
		t.Fatal("local base branch main was deleted")
	}
	if err := DeleteBranch(repo, "feat/x", true); err != nil {
		t.Fatalf("deleting a workspace branch: %v", err)
	}
}

func TestDeleteBranchKeepsBranchWhenBaseUnresolved(t *testing.T) {
	repo := initLocalRepo(t, "trunk")
	CreateBranch(repo, "feat/x", "")

	err := DeleteBranch(repo, "feat/x", true)
	if !errors.Is(err, ErrProtectedBranch) {
		t.Fatalf("expected ErrProtectedBranch, got %v", err)
	}
	if !BranchExists(repo, "feat/x") {
		t.Fatal("branch was deleted although the base branch could not be resolved")
	}
}
