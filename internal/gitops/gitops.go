package gitops

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"github.com/nicksenap/grove/internal/logging"
	"github.com/nicksenap/grove/internal/models"
)

// GitError represents a git command failure.
type GitError struct {
	Cmd    string
	Stderr string
}

func (e *GitError) Error() string {
	return fmt.Sprintf("git %s: %s", e.Cmd, e.Stderr)
}

// isAuthError checks if git output indicates an authentication failure.
func isAuthError(output string) bool {
	lower := strings.ToLower(output)
	patterns := []string{
		"permission denied (publickey",
		"host key verification failed",
		"terminal prompts disabled",
	}
	for _, p := range patterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// cloneBackoff is the initial retry delay for git clone. Override in tests.
var cloneBackoff = 1 * time.Second

// gitEnv is computed once at init and reused for every runGit call.
// This avoids copying os.Environ() and scanning it on every git invocation.
var gitEnv []string

// devNull is opened once and kept for the process lifetime (read-only, safe to share).
var devNull *os.File

func init() {
	env := os.Environ()
	hasSSHCmd := false
	for _, e := range env {
		if strings.HasPrefix(e, "GIT_SSH_COMMAND=") {
			hasSSHCmd = true
			break
		}
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0")
	if !hasSSHCmd {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	gitEnv = env

	devNull, _ = os.Open(os.DevNull)
}

// runGit executes a git command in the given directory.
func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnv
	cmd.Stdin = devNull

	start := time.Now()
	out, err := cmd.CombinedOutput()
	output := strings.TrimSpace(string(out))
	cmdline := strings.Join(args, " ")
	if logging.Verbose() {
		logGitCall(dir, cmdline, time.Since(start), output, err)
	}
	if err != nil {
		stderr := output
		if isAuthError(output) {
			stderr += "\n\nHint: Check your SSH keys or credentials. " +
				"Run 'ssh -T git@github.com' to test your connection."
		}
		return output, &GitError{Cmd: cmdline, Stderr: stderr}
	}
	return output, nil
}

// maxTraceOutput caps how much of a failed git call's output goes into one
// trace line, so a chatty clone failure can't evict the rest of grove.log
// (1MB, rotated).
const maxTraceOutput = 2048

// logGitCall writes a debug trace line for a git invocation. On failure it
// records git's own output (redacted, truncated), falling back to the exec
// error when git printed nothing.
func logGitCall(dir, cmdline string, elapsed time.Duration, output string, err error) {
	status := "ok"
	if err != nil {
		reason := output
		if reason == "" {
			reason = err.Error()
		}
		// Redact before truncating: a cut inside a URL's userinfo would
		// leave a partial token the redaction pattern can't match.
		reason = truncateUTF8(redactCredentials(reason), maxTraceOutput)
		status = "error: " + strings.ReplaceAll(reason, "\n", " | ")
	}
	logging.Debug("git %s (dir=%s) %s %s",
		redactCredentials(cmdline), dir, elapsed.Round(time.Millisecond), status)
}

// truncateUTF8 caps s at max bytes without splitting a rune, appending a
// marker when it cuts.
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "...[truncated]"
}

// urlCredentials matches the userinfo part of a URL (scheme://user:pass@).
// It deliberately also matches non-secret userinfo such as ssh://git@host;
// we do not try to tell usernames from tokens.
var urlCredentials = regexp.MustCompile(`(://)[^/@\s]+@`)

// redactCredentials masks credentials embedded in URLs, since grove.log is
// attached to bug reports.
func redactCredentials(s string) string {
	return urlCredentials.ReplaceAllString(s, "${1}***@")
}

// IsGitRepo checks if a directory is a git repository.
func IsGitRepo(path string) bool {
	_, err := runGit(path, "rev-parse", "--git-dir")
	return err == nil
}

// Fetch fetches all remotes.
func Fetch(repo string) error {
	_, err := runGit(repo, "fetch", "--all", "--quiet")
	return err
}

// DefaultBranch returns the default branch name for a repo.
// Returns an error if the default branch cannot be determined.
func DefaultBranch(repo string) (string, error) {
	out, err := runGit(repo, "symbolic-ref", "refs/remotes/origin/HEAD", "--short")
	if err == nil {
		// Returns "origin/main" — strip the "origin/" prefix
		parts := strings.SplitN(out, "/", 2)
		if len(parts) == 2 {
			return parts[1], nil
		}
		return out, nil
	}

	// Fallback: probe common branch names
	for _, branch := range []string{"main", "master"} {
		if _, err := runGit(repo, "rev-parse", "--verify", "refs/remotes/origin/"+branch); err == nil {
			return branch, nil
		}
	}
	return "", &GitError{Cmd: "default-branch", Stderr: "could not determine default branch"}
}

// BranchExists checks if a local branch exists.
func BranchExists(repo, branch string) bool {
	_, err := runGit(repo, "rev-parse", "--verify", "refs/heads/"+branch)
	return err == nil
}

// CreateBranch creates a new branch at the given start point, without
// inheriting the start point's upstream: a branch created from origin/main
// that tracked origin/main could push to main.
func CreateBranch(repo, branch, startPoint string) error {
	args := []string{"branch", "--no-track", branch}
	if startPoint != "" {
		args = append(args, startPoint)
	}
	_, err := runGit(repo, args...)
	return err
}

// ErrProtectedBranch marks a branch that DeleteBranch kept instead of deleting.
var ErrProtectedBranch = errors.New("branch kept")

// DeleteBranch deletes a local branch. force uses -D instead of -d.
// It never deletes the repository's base branch, and keeps every branch
// when the base branch cannot be resolved.
func DeleteBranch(repo, branch string, force bool) error {
	bases, err := BaseBranchNames(repo)
	if err != nil {
		return fmt.Errorf("%w: cannot resolve the base branch of %s: %v", ErrProtectedBranch, repo, err)
	}
	if slices.Contains(bases, branch) {
		return fmt.Errorf("%w: %s is the base branch of %s", ErrProtectedBranch, branch, repo)
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, err = runGit(repo, "branch", flag, branch)
	return err
}

// BaseBranchNames returns the local names of every branch that may be the base:
// .grove.toml base_branch and origin's default branch, or, without either,
// a local main or master. DeleteBranch keeps all of them.
func BaseBranchNames(repo string) ([]string, error) {
	cfg, err := ReadGroveConfig(repo)
	if err != nil {
		return nil, err
	}
	var names []string
	if cfg != nil && cfg.BaseBranch != "" {
		names = append(names, cfg.BaseBranch)
	}
	if branch, err := DefaultBranch(repo); err == nil {
		names = append(names, branch)
	}
	if len(names) > 0 {
		return names, nil
	}
	for _, candidate := range []string{"main", "master"} {
		if BranchExists(repo, candidate) {
			names = append(names, candidate)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no base_branch in .grove.toml, no origin default branch and no local main or master")
	}
	return names, nil
}

// WorktreeAdd creates a worktree for the given branch.
func WorktreeAdd(repo, path, branch string) error {
	_, err := runGit(repo, "worktree", "add", path, branch)
	return err
}

// WorktreeAddTracking creates a worktree on a new local branch that tracks
// origin/<branch>. Used to check out an existing remote branch (e.g. a PR head)
// rather than creating a fresh branch from the base. The remote-tracking ref
// (refs/remotes/origin/<branch>) must already exist — fetch first.
func WorktreeAddTracking(repo, path, branch string) error {
	_, err := runGit(repo, "worktree", "add", "--track", "-b", branch, path, "origin/"+branch)
	return err
}

// RemoteBranchExists reports whether refs/remotes/origin/<branch> exists locally.
// Run Fetch first to ensure the remote-tracking ref is up to date.
func RemoteBranchExists(repo, branch string) bool {
	_, err := runGit(repo, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch)
	return err == nil
}

// WorktreeRemove removes a worktree. Force allows removal of a dirty worktree.
func WorktreeRemove(repo, path string, force bool) error {
	args := []string{"worktree", "remove", path}
	if force {
		args = append(args, "--force")
	}
	_, err := runGit(repo, args...)
	return err
}

// WorktreePrune drops registrations for worktrees whose directories are gone.
func WorktreePrune(repo string) error {
	_, err := runGit(repo, "worktree", "prune", "--expire=now")
	return err
}

// WorktreeRepair repairs worktree references.
func WorktreeRepair(repo, path string) error {
	_, err := runGit(repo, "worktree", "repair", path)
	return err
}

// WorktreeEntry represents a parsed worktree list entry.
type WorktreeEntry struct {
	Path   string
	Branch string
}

// WorktreeList returns all worktrees for a repo.
func WorktreeList(repo string) ([]WorktreeEntry, error) {
	out, err := runGit(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}

	var entries []WorktreeEntry
	var current WorktreeEntry

	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			if current.Path != "" {
				entries = append(entries, current)
			}
			current = WorktreeEntry{}
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			current.Path = strings.TrimPrefix(line, "worktree ")
		} else if strings.HasPrefix(line, "branch refs/heads/") {
			current.Branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	if current.Path != "" {
		entries = append(entries, current)
	}
	return entries, nil
}

// WorktreeHasBranch checks if any worktree uses the given branch.
func WorktreeHasBranch(repo, branch string) (bool, error) {
	entries, err := WorktreeList(repo)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.Branch == branch {
			return true, nil
		}
	}
	return false, nil
}

// RepoStatus returns git status --short output.
func RepoStatus(path string) (string, error) {
	return runGit(path, "status", "--short")
}

// CurrentBranch returns the current branch name.
func CurrentBranch(path string) (string, error) {
	return runGit(path, "branch", "--show-current")
}

// Switch checks out branch in the worktree at path.
// discard maps to git switch --discard-changes (tracked files only).
func Switch(path, branch string, discard bool) error {
	args := []string{"switch", "-q"}
	if discard {
		args = append(args, "--discard-changes")
	}
	args = append(args, "--", branch)
	_, err := runGit(path, args...)
	return err
}

// RebaseOnto rebases the current branch onto the given base.
func RebaseOnto(path, base string) error {
	_, err := runGit(path, "rebase", base)
	return err
}

// RebaseAbort aborts an in-progress rebase.
func RebaseAbort(path string) error {
	_, err := runGit(path, "rebase", "--abort")
	return err
}

// CommitsAheadBehind returns (ahead, behind) relative to upstream.
func CommitsAheadBehind(path, upstream string) (int, int, error) {
	out, err := runGit(path, "rev-list", "--left-right", "--count", upstream+"...HEAD")
	if err != nil {
		return 0, 0, err
	}
	parts := strings.Fields(out)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("unexpected rev-list output: %s", out)
	}
	behind, err1 := strconv.Atoi(parts[0])
	ahead, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("parsing rev-list counts: %s", out)
	}
	return ahead, behind, nil
}

// RemoteURL returns the URL for a remote. Returns "" on any error.
func RemoteURL(path, remote string) string {
	out, err := runGit(path, "remote", "get-url", remote)
	if err != nil {
		return ""
	}
	return out
}

// ParseRemoteName extracts "owner/repo" from an SSH or HTTPS git URL.
// Returns "" if the URL cannot be parsed.
func ParseRemoteName(url string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return ""
	}

	// SSH: git@github.com:owner/repo.git
	if strings.Contains(url, ":") && !strings.Contains(url, "://") {
		parts := strings.SplitN(url, ":", 2)
		if len(parts) == 2 {
			path := strings.TrimSuffix(parts[1], ".git")
			path = strings.TrimPrefix(path, "/")
			return path
		}
	}

	// HTTPS: https://github.com/owner/repo.git
	if strings.Contains(url, "://") {
		// Remove scheme + host
		idx := strings.Index(url, "://")
		rest := url[idx+3:]
		slashIdx := strings.Index(rest, "/")
		if slashIdx >= 0 {
			path := rest[slashIdx+1:]
			path = strings.TrimSuffix(path, ".git")
			path = strings.TrimPrefix(path, "/")
			return path
		}
	}

	return ""
}

// IsGitURL returns true if s looks like a remote git URL (HTTPS, SSH, or file://).
func IsGitURL(s string) bool {
	// HTTPS/HTTP: https://github.com/owner/repo.git
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		return true
	}
	// file:// protocol (local bare repos, testing)
	if strings.HasPrefix(s, "file://") {
		return true
	}
	// SSH: git@github.com:owner/repo.git
	if strings.Contains(s, ":") && !strings.Contains(s, "://") && strings.Contains(s, "@") {
		return true
	}
	return false
}

// RepoNameFromURL extracts the repository name from a git URL.
// e.g. "https://github.com/owner/my-repo.git" → "my-repo"
func RepoNameFromURL(url string) string {
	url = strings.TrimSpace(url)
	url = strings.TrimSuffix(url, "/")
	url = strings.TrimSuffix(url, ".git")

	// Take the last path segment
	if i := strings.LastIndex(url, "/"); i >= 0 {
		return url[i+1:]
	}
	// SSH: git@host:owner/repo
	if i := strings.LastIndex(url, ":"); i >= 0 {
		part := url[i+1:]
		if j := strings.LastIndex(part, "/"); j >= 0 {
			return part[j+1:]
		}
		return part
	}
	return ""
}

// Clone clones a remote repository into destDir/<repo-name>.
// Returns the path to the cloned repository and the derived repo name.
func Clone(url, destDir string) (string, string, error) {
	name := RepoNameFromURL(url)
	if name == "" {
		return "", "", fmt.Errorf("cannot determine repo name from URL: %s", url)
	}
	// Guard against path traversal (e.g. "..", ".", or slashes in derived name)
	if name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return "", "", fmt.Errorf("unsafe repo name derived from URL: %q", name)
	}

	dest := filepath.Join(destDir, name)

	if _, err := os.Stat(dest); err == nil {
		if err := validateExistingClone(dest, name, url); err != nil {
			return "", "", err
		}
		return dest, name, nil
	}

	const maxAttempts = 3
	backoff := cloneBackoff
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		tempDir, err := os.MkdirTemp(destDir, ".grove-clone-"+name+"-")
		if err != nil {
			return "", "", fmt.Errorf("creating temporary clone directory: %w", err)
		}
		_, lastErr = runGit(destDir, "clone", url, tempDir)
		if lastErr == nil {
			if err := os.Rename(tempDir, dest); err == nil {
				return dest, name, nil
			}
			_ = os.RemoveAll(tempDir) // uniquely owned by this invocation
			if err := validateExistingClone(dest, name, url); err == nil {
				return dest, name, nil
			} else {
				return "", "", err
			}
		}
		_ = os.RemoveAll(tempDir) // uniquely owned by this invocation

		// Don't retry auth errors — they'll fail every time.
		var gitErr *GitError
		if errors.As(lastErr, &gitErr) && isAuthError(gitErr.Stderr) {
			break
		}
		if attempt < maxAttempts {
			logging.Warn("clone %s failed (attempt %d/%d), retrying in %v: %s",
				url, attempt, maxAttempts, backoff, lastErr)
			time.Sleep(backoff)
			backoff *= 2
		}
	}
	return "", "", fmt.Errorf("cloning %s: %w", url, lastErr)
}

func validateExistingClone(dest, name, expectedRemote string) error {
	if !IsGitRepo(dest) {
		return fmt.Errorf("directory %s already exists but is not a git repo", dest)
	}
	existingRemote := RemoteURL(dest, "origin")
	if existingRemote == "" {
		return fmt.Errorf("directory %s already exists but has no origin remote", name)
	}
	if !sameRemoteIdentity(existingRemote, expectedRemote) {
		return fmt.Errorf("directory %s already exists but points to %s, not %s", name, existingRemote, expectedRemote)
	}
	return nil
}

func sameRemoteIdentity(left, right string) bool {
	if left == right {
		return true
	}
	leftIdentity, leftErr := CanonicalRemoteIdentity(left)
	rightIdentity, rightErr := CanonicalRemoteIdentity(right)
	return leftErr == nil && rightErr == nil && leftIdentity == rightIdentity
}

// RepoBaseBranch returns "origin/<base>" from .grove.toml, or "".
func RepoBaseBranch(repo string) string {
	cfg, err := ReadGroveConfig(repo)
	if err != nil || cfg == nil || cfg.BaseBranch == "" {
		return ""
	}
	return "origin/" + cfg.BaseBranch
}

// ResolveBaseBranch returns the base branch for rebasing:
// .grove.toml base_branch > default branch > error.
func ResolveBaseBranch(repo string) (string, error) {
	if base := RepoBaseBranch(repo); base != "" {
		return base, nil
	}
	branch, err := DefaultBranch(repo)
	if err != nil {
		return "", err
	}
	return "origin/" + branch, nil
}

// PRInfo holds merge/pull request status.
type PRInfo struct {
	Number         int    `json:"number"`
	State          string `json:"state"`          // OPEN, MERGED, CLOSED
	ReviewDecision string `json:"reviewDecision"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED, ""
	Provider       string `json:"-"`              // "github" or "gitlab"
}

// PRStatus returns PR/MR info for the current branch, or nil if unavailable.
// Detects GitHub (gh) or GitLab (glab) based on the remote URL.
func PRStatus(path string) *PRInfo {
	remote := RemoteURL(path, "origin")

	// Try GitLab if remote looks like gitlab
	if strings.Contains(remote, "gitlab") {
		if info := glabMRStatus(path); info != nil {
			return info
		}
	}

	// Try GitHub
	if info := ghPRStatus(path); info != nil {
		return info
	}

	// Fallback: try glab even if remote didn't match
	if !strings.Contains(remote, "gitlab") {
		return glabMRStatus(path)
	}

	return nil
}

func ghPRStatus(path string) *PRInfo {
	ghPath, err := exec.LookPath("gh")
	if err != nil {
		return nil
	}
	cmd := exec.Command(ghPath, "pr", "view", "--json", "number,state,reviewDecision")
	cmd.Dir = path
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var info PRInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return nil
	}
	info.Provider = "github"
	return &info
}

func glabMRStatus(path string) *PRInfo {
	glabPath, err := exec.LookPath("glab")
	if err != nil {
		return nil
	}
	cmd := exec.Command(glabPath, "mr", "view", "--output", "json")
	cmd.Dir = path
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	// glab uses different field names
	var raw struct {
		IID   int    `json:"iid"`
		State string `json:"state"` // "opened", "merged", "closed"
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil
	}

	// Normalize state to match GitHub conventions
	state := strings.ToUpper(raw.State)
	if state == "OPENED" {
		state = "OPEN"
	}

	return &PRInfo{
		Number:   raw.IID,
		State:    state,
		Provider: "gitlab",
	}
}

// groveConfigCache caches .grove.toml reads per-process.
// A map+RWMutex is faster than sync.Map for this low-contention, read-heavy pattern.
var (
	groveConfigMu    sync.RWMutex
	groveConfigCache = make(map[string]*groveConfigEntry)
)

type groveConfigEntry struct {
	cfg *models.GroveConfig
	err error
}

// ReadGroveConfig reads a .grove.toml from a repo directory.
// Results are cached per-process (never re-read within a single command).
func ReadGroveConfig(repoPath string) (*models.GroveConfig, error) {
	groveConfigMu.RLock()
	entry, ok := groveConfigCache[repoPath]
	groveConfigMu.RUnlock()
	if ok {
		return entry.cfg, entry.err
	}

	cfg, err := readGroveConfigFromDisk(repoPath)
	groveConfigMu.Lock()
	groveConfigCache[repoPath] = &groveConfigEntry{cfg: cfg, err: err}
	groveConfigMu.Unlock()
	return cfg, err
}

func readGroveConfigFromDisk(repoPath string) (*models.GroveConfig, error) {
	cfgPath := filepath.Join(repoPath, ".grove.toml")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var cfg models.GroveConfig
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", cfgPath, err)
	}
	return &cfg, nil
}

// LocalBranch describes one refs/heads entry.
type LocalBranch struct {
	Name     string
	Upstream string // "origin/x" or "" when unset
	Gone     bool   // upstream configured but its remote-tracking ref no longer exists
	Head     bool   // checked out in the main working tree
}

// LocalBranches lists local branches with upstream tracking state.
func LocalBranches(repo string) ([]LocalBranch, error) {
	// runGit trims the output, so each line ends in a "." to keep the last
	// branch's trailing fields, which are blank unless it is checked out.
	out, err := runGit(repo, "for-each-ref", "refs/heads",
		"--format=%(refname:short)%09%(upstream:short)%09%(upstream:track)%09%(HEAD)%09.")
	if err != nil {
		return nil, err
	}
	var branches []LocalBranch
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 5 {
			continue
		}
		branches = append(branches, LocalBranch{
			Name:     fields[0],
			Upstream: fields[1],
			Gone:     fields[2] == "[gone]",
			Head:     fields[3] == "*",
		})
	}
	return branches, nil
}

// MergedBranches returns local branch names whose tips are reachable from ref.
func MergedBranches(repo, ref string) (map[string]bool, error) {
	out, err := runGit(repo, "branch", "--format=%(refname:short)", "--merged", ref)
	if err != nil {
		return nil, err
	}
	merged := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			merged[line] = true
		}
	}
	return merged, nil
}

// FetchPrune fetches origin and drops remote-tracking refs deleted upstream.
func FetchPrune(repo string) error {
	_, err := runGit(repo, "fetch", "--prune", "--quiet", "origin")
	return err
}

// CheckBranchName reports whether name is a valid git branch name, using
// `git check-ref-format --branch`. It needs no repository, and runs in /
// because git reads the working directory: a deleted one makes git fail, and
// inside a repository git expands @{-N} to a real branch.
func CheckBranchName(name string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid branch name %q", name)
	}
	out, err := runGit(string(filepath.Separator), "check-ref-format", "--branch", name)
	if err == nil {
		return nil
	}
	// git exits 128 for an invalid name and when it cannot run at all; only its message tells them apart.
	if strings.Contains(out, "is not a valid branch name") {
		return fmt.Errorf("invalid branch name %q", name)
	}
	return fmt.Errorf("checking branch name %q: %w", name, err)
}
