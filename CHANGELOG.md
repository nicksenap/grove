# Changelog

## Unreleased

### Fixes

- A failed `gw delete` no longer breaks the workspace it puts back. Before, if one source repo was missing, git had already forgotten the worktrees of the other repos. Creating and deleting another workspace on the same branch then deleted that branch, with any unpushed commits. Now `gw delete`, `gw prune --yes` and `gw doctor --fix` check every source repo before changing anything, and drop worktree registrations only once the workspace is out of the state file.
- Pickers keep the highlighted row on screen when search opens or the terminal shrinks.
- Tables no longer run a few columns past the edge of the terminal.

## v1.1.22

### Features

- New top-level `state_dir` setting in `~/.grove/config.toml` keeps `state.json` and `state.lock` outside the configuration directory, so the config directory can be read-only. It defaults to `~/.grove`, accepts paths beginning with `~/`, and must be absolute. `GROVE_STATE` follows it.

### Fixes

- New workspace branches no longer track the base branch as their upstream. Before, with `push.default=upstream` a plain `git push` from a new workspace pushed to `main`, and `git status` compared against `main` instead of the branch's own remote. `--track` still sets the upstream of an existing remote branch.
- `gw delete` and `gw remove-repo -f` never delete a repository's base branch (`base_branch` from `.grove.toml`, origin's default branch, or a local `main`/`master`). Before, a workspace created on the base branch could delete it from the source repository and lose unpushed commits. `gw prune` no longer offers base branches either.
- Repeated `-r` flags on `gw create`, `gw add-repo` and `gw remove-repo` now add up; before, `-r a -r b` silently dropped `a`. Comma-separated values still work.
- Branch name validation no longer depends on the current directory: it no longer rejects valid `resolve_branch` output when run from a deleted directory, and no longer accepts `@{-1}` inside a repository.
- An unreadable config now stops commands with the config error instead of falling back to `~/.grove/state.json`.

### Maintenance

- Bumped `golang.org/x/sys` (0.50.0 → 0.51.0).

## v1.1.21

### Features

- `gw create` without repo flags now opens one picker with three tabs: **Presets**, **Latest** (up to 10 repos from your most recently created workspaces), and **All repos**. Switch tabs with `←`/`→` or `h`/`l`. Repos checked on Latest stay checked on All repos, and Enter with nothing checked picks the highlighted row.
- `gw ws show` no longer needs a name inside a workspace: it shows the workspace containing the current directory.

### Changed

- All interactive pickers now open search with `/` instead of filtering as you type, so `h`, `j`, `k` and `l` navigate and can also be typed into a search. In single-select pickers Enter confirms the highlighted match; in multi-select pickers Enter keeps the filter so you can check rows. Esc clears a search or filter first, then cancels.

### Deprecated

- `state.json` is a private file and its format may change in any release. Plugins and scripts should read workspaces with `gw list -o json` and `gw ws show -o json`, whose JSON shape is now kept stable separately from the state file (the output itself is unchanged). The `GROVE_STATE` plugin environment variable is deprecated: it is still set for now and will be removed in a later release. See `docs/plugins.md`.

### Fixes

- `gw doctor --fix` now cleans a workspace whose directory is missing the same way `gw delete` and `gw prune` do: it also prunes the git worktree registrations and deletes the workspace branch, instead of only dropping the state entry.

### Maintenance

- Bumped `golang.org/x/sys` (0.49.0 → 0.50.0) and `golang.org/x/term` (0.46.0 → 0.48.0).

## v1.1.20

### Features

- New `resolve_branch` hook: its output becomes the branch for `gw create`, so prefixes and naming rules live in your shell instead of Grove config. For example `resolve_branch = "echo erebe/{branch}"` turns `gw create -b feat-foobar` into workspace `feat-foobar` on branch `erebe/feat-foobar`. stdout must be exactly one valid branch name; any failure aborts the create before anything is made (including before `--replace` deletes the current workspace). Skipped with `--track` and `--no-hooks`. See `docs/hooks.md`.
- New `post_add_repo` hook: runs after `gw add-repo` adds at least one repo, with `{name}`, `{path}`, and `{branch}` and the same `on_failure` policy as `post_create`.
- `--verbose` now does something: each git call writes one DEBUG line to `~/.grove/grove.log` with args, directory, duration, and result, including git's error output on failure (capped at 2 KB). Credentials in URLs are redacted, since `gw bug-report` attaches this log.
- Grove ships an agent skill for Claude Code, Codex, Cursor, pi, and other skill-aware agents: `npx skills add nicksenap/grove --skill grove`. It teaches the agent to set up Grove and run `gw` safely: explicit flags instead of pickers, JSON output, and which commands destroy work.

### Maintenance

- Removed unused internal code.
- CI and releases now run the full `just check` gate (unit and e2e tests, vet, gofmt, gocyclo, staticcheck, deadcode), with lint tools pinned in `go.mod`.

## v1.1.19

### Fixes

- The background update check now reads the latest release from the `github.com/nicksenap/grove/releases/latest` redirect instead of the GitHub REST API, so users behind a shared IP (NAT, VPN, CI) no longer silently miss update notices once the unauthenticated API limit (60 requests/hour) is hit. No token is needed. There is no API fallback; if the lookup fails, gw shows no notice and tries again later.

### Maintenance

- Bumped `golang.org/x/sys` (0.48.0 → 0.49.0).
- More e2e coverage for `gw prune --min-age` units and stale missing-directory records.

## v1.1.18

### Features

- `gw prune` now also lists workspaces whose directory no longer exists on disk (for example removed with `rm -rf` outside gw), regardless of age. They show `directory missing` in the table and `"missing": true` in `--json`. Deleting such a stale record skips the `.trash` quarantine but still prunes the git worktree registrations, removes the state entry, and deletes the branch.
- `gw prune --min-age` accepts a unit: `12h`, `7d`, `2w`. A bare number still means days (`--min-age 14` is `14d`). Default is `7d`.

### Changed

- `gw prune --yes` attempts every candidate instead of stopping at the first failure. Failures are reported per workspace (`FAILED: ...` in the table, `"error"` in `--json`) and the command exits non-zero if any deletion failed.
- The embedded plugin registry now lists only `code` and `dispatch`. `gw-run` and `gw-recipe` still install via `gw plugin install nicksenap/gw-run` / `nicksenap/gw-recipe`.

## v1.1.17

### Features

- `gw prune branches [--gone] [--fetch] [--yes] [--json]` lists (and with `--yes` deletes) local branches in your main clones that no worktree uses and that are merged into the repo's base branch. `--gone` adds branches whose upstream was deleted (force-deleted). Branches checked out anywhere, referenced by a workspace, or equal to the base branch are never touched. `gw prune` itself is unchanged.
- `gw plugin search [term]` lists known plugins from a registry embedded in `gw`, and `gw plugin install <name>` resolves bare names through it (`gw plugin install recipe`). `owner/repo` arguments work as before. Add plugins via PR to `internal/plugin/registry.json`.

### Changed

- `gw status -o json|jsonl|tsv` adds a numeric `changed` field (count of `git status --porcelain` entries). `status` keeps the raw text; the TSV `STATUS` column now shows the summarized form (`clean`, `N changed`).
- Core no longer models `.grove.toml` `run`, `pre_run`, and `post_run`. Unknown keys are ignored, so repos using them with `gw-run` are unaffected.
- Removed the prepared-workspace claim spike doc.

## v1.1.16

### Features

- `gw list`, `gw repos`, `gw status`, and `gw ws show` accept `--output` / `-o` with `table` (default), `json`, `jsonl`, `tsv`, `name`, and `path`. `--json` / `-j` remain as compatibility aliases for `--output json`.
- `gw delete` accepts multiple workspace names and `--stdin --yes` to delete newline-delimited names piped from another command.

### Changed

- `gw ws show` writes its data to stdout instead of stderr.
- ANSI styling is emitted only when the target stream is a terminal, and never when `NO_COLOR` is set. The update notice is suppressed when stderr is redirected.
- Recipes are no longer part of core. `gw recipe validate` and `gw create --recipe` (with `--json`) moved to the [gw-recipe](https://github.com/nicksenap/gw-recipe) plugin: `gw plugin install nicksenap/gw-recipe`, then `gw recipe validate FILE` and `gw recipe create NAME --branch BRANCH --file FILE`. The plugin drives `gw create`/`gw delete` instead of internal APIs; see its README for behavioral differences. Workspaces created by the old core path keep their `preserve_branch` state and are deleted as before.

## v1.1.15

### Features

- `gw prune [--min-age N]` lists workspaces created at least N days ago (default 7). Pass `--yes` to delete them with the same two-phase cleanup as `gw delete`: quarantine, prune git registrations, drop state, then unlink bytes in the background.

### Changed

- `gw run` is no longer a builtin command. Install the first-party plugin with `gw plugin install nicksenap/gw-run`. Without it, `gw run` follows the normal unknown-command path. Core still parses `.grove.toml` `run` / `pre_run` / `post_run` keys (ownership decision tracked separately).

### Improvements

- Workspace deletion now quarantines the workspace with a same-filesystem rename, prunes Git worktree registrations, and unlinks the bytes in the background. `gw go -bd` and `gw delete` return as soon as the original path is free, so large `node_modules` trees no longer block navigation. Spawn failures fall back to a synchronous unlink; leftover trash is reported and removable with `gw doctor --fix`.

### Fixes

- `gw add-repo` and `gw remove-repo` now share workspace resolution: omitted NAME uses the workspace containing cwd, and both fail with "not inside a workspace" otherwise. `--repos` completion is inverse: add lists discovered repos not already in the workspace; remove lists only repos already in it. Both return no candidates outside a workspace.

## v1.1.14

### Features

- `gw reset [NAME]` puts every worktree back on the branch Grove recorded for the workspace, then runs the same rebase as `gw sync`. Repositories with uncommitted changes remain untouched unless `--discard` is supplied.

## v1.1.13

### Improvements

- Repository-selecting commands now use the same bounded recursive discovery, so nested repositories are found consistently without a separate exploration step.
- Workspace lifecycle commands now share one operation path, keeping hook ordering and failure handling consistent across create, delete, and `gw go --delete`.

### Maintenance

- Removed the unfinished built-in MCP server, automatic `.mcp.json` generation, and its SQLite dependency. Agent integrations should use Grove's CLI and plugin interface instead.
- Removed the obsolete interactive `gw explore` and `gw wizard` commands; repository discovery is automatic, while plugins and hooks are configured explicitly.
- Split workspace orchestration and tests into focused files to make safety-sensitive mutation paths easier to review and maintain.

## v1.1.12

### Features

- Added strict, versioned YAML Recipes and `gw recipe validate <file> [--json]` for offline validation with path-aware diagnostics.
- `gw create <name> --branch <branch> --recipe <file> [--json]` can now create multi-repository workspaces from a Recipe, pin repository refs to exact commits, and execute bounded `needs`-based setup jobs with timeouts and prefixed output. Recipes are trusted shell code, and failed preparation rolls back only resources created by the invocation.

### Fixes

- Public plugin installation no longer consumes GitHub's unauthenticated REST API quota. Grove discovers conventional GoReleaser assets through the public `releases/latest` redirect and retains the API fallback for private or nonstandard releases.
- Workspace create, add, remove, and delete operations are now serialized and fail safely. Dirty or unexpected worktrees are rejected unless forced, failed operations preserve user-owned roots and branches, and rollback removes only resources created by the current operation.
- Adding or removing repositories now reports progress while work is running and remains silent for no-op operations.

### Maintenance

- Removed the unfinished built-in MCP server and automatic `.mcp.json` generation. Agent integrations can use Grove's CLI and plugin interface instead.
- Clarified installation, shell integration, and upgrade documentation.
- Removed the SQLite dependency that was used only by the MCP server.

## v1.1.11

### Features

- `gw create <name>` now defaults the interactive branch prompt to the workspace name — just hit Enter to accept it (shown as a Confirm-style bracket default).

### Fixes

- The update notice now suggests the correct Homebrew command: `brew update && brew upgrade grove` (the formula is `grove`, not `gw`).

### Maintenance

- Bumped `modernc.org/sqlite` and `actions/setup-go` (6 → 7).
- README touch-ups.

## v1.1.10

### Fixes

- `gw status` now reports each worktree's **live** current branch instead of the branch recorded when the workspace was created. If you `git switch` to a different branch inside a worktree, `gw status` (and its `--json` output) now reflect where the worktree actually is, and a detached HEAD is shown as `(detached)`. Branch detection falls back to the recorded branch if the live lookup fails, so status stays robust.

Special thanks to [@igor-kupczynski](https://github.com/igor-kupczynski) for spotting and fixing the stale status branch reporting. 🙌

## v1.1.9

### Features

- Global lifecycle hooks (`post_create`, `pre_delete`, `on_close`) can now be written as a **table with metadata**, not just a command string. The new `[hooks.<name>]` form accepts `command`, `description`, `stream`, `timeout`, and `on_failure`:

  ```toml
  [hooks.post_create]
  command     = "npm install && npm run build"
  description = "Install deps and build assets"
  stream      = true        # stream output live to the terminal
  timeout     = "5m"         # abort if the hook runs too long
  on_failure  = "abort"      # "warn" (default) or "abort"
  ```

  The plain string form (`post_create = "..."`) still works unchanged, and config saved by `gw wizard` keeps metadata-free hooks as bare strings.
- `stream = true` streams a hook's output **live** to the terminal as it runs, each line prefixed with the hook name (e.g. `[post_create] added 412 packages`) — so a hook that installs dependencies or builds assets shows progress instead of looking hung.
- When a hook is **not** streaming (the default), its output is captured and **echoed on failure** instead of being discarded — so a failed hook shows the actual command output rather than a bare `exit status 1`. Successful non-streaming hooks stay quiet.
- `timeout` aborts a runaway hook after a [Go duration](https://pkg.go.dev/time#ParseDuration), and `on_failure = "abort"` lets a hook make its failure fatal to the command. Hook output goes to stderr, keeping Grove's stdout clean for shell integration.

### Internal

- Extracted the per-line prefixing writer (previously private to `gw run`) into a shared `internal/streamio` package, now used by both `gw run` and the hook paths. It also fixes a dropped trailing line (output with no final newline) and a mid-line re-prefix bug on very large unbroken output.

Special thanks to [@fabianhuss](https://github.com/fabianhuss) for the metadata-driven hooks work that powers this release. 🙌

## v1.1.8

### Features

- `gw create` can now seed a workspace from an **existing remote branch** with `--track` (e.g. a pull-request head): instead of creating a new branch from the base, it checks out `origin/<branch>` as a tracking worktree. If the remote branch is missing (deleted, force-pushed, or a fork PR whose head lives on another remote), it falls back to creating a new branch from base with a warning.
- `gw create` records where a workspace came from. New `--source-url`, `--source-provider`, `--source-ref`, and `--source-title` flags persist an opaque `source` link on the workspace, which is surfaced in `gw status` (and its `--json`) and exposed to the `post_create` hook via the new `{source_url}`, `{source_ref}`, and `{source_title}` placeholders.
- `gw create --repos` now accepts git URLs and clones them into the first configured repo dir (matching `gw add-repo` behavior).
- New `gw repos` command lists discovered repos with their origin remote and derived `owner/repo` name. `gw repos --json` gives machine-readable output so external tooling can map a remote `owner/repo` back to a local clone.
- New global `--no-hooks` flag (shorthand `-n`) skips all global lifecycle hooks (`post_create`, `pre_delete`, `on_close`) for a single command — useful for scripting or one-off operations. Per-repo `.grove.toml` hooks are unaffected.

These primitives are provider-agnostic building blocks: they let an external plugin (e.g. `gw-grab`) turn a GitHub PR / Notion / Slack URL into a ready-to-work workspace, while Grove core stays a pure git worktree orchestrator.

### Internal

- e2e suite now covers `gw repos`, `gw create --track` (incl. the missing-remote fallback), source-link persistence/surfacing, and the `post_create` `{source_*}` placeholders. The MCP e2e tests now use a portable timeout wrapper (`gtimeout` fallback) so the suite runs green on macOS.

## v1.1.7

### Fixes

- `gw go --delete` now logs a warning to `~/.grove/grove.log` when the detached cleanup subprocess fails to spawn, instead of silently leaving the workspace on disk.
- `gw mcp` now rejects malformed JSON-RPC messages (e.g. `"method": 123`) instead of coercing them to zero values. Previously, bad fields were silently dropped and the server replied with a confusing "Method not found: " error (trailing empty string); now they take the consistent "skip malformed" path.

## v1.1.6

### Fixes

- `.mcp.json` is no longer written into every repo worktree — only the workspace root. The per-repo copies were leaving every worktree dirty with an untracked file, which caused `gw sync` to refuse rebasing. Claude Code picks up the workspace-root `.mcp.json` since the shell integration `cd`s you there after `gw create`.
- Nushell auto-cd after `gw create` is now more robust. The wrapper uses an explicit `mktemp` template path (avoiding ambiguity between nushell's builtin and BSD `mktemp -t`), safer file reads, and prints the workspace path as a fallback if `cd` can't happen.
- Errors during `.mcp.json` cleanup on `gw delete` are now logged instead of silently swallowed.

### Migration note

Existing workspaces created before this release still have stale `.mcp.json` files in each repo worktree. Clean them up with:

```bash
find ~/.grove/workspaces/*/*/.mcp.json -delete
```

This preserves the workspace-root `.mcp.json` files.

## v1.1.5

### Fixes

- Workspace deletion now fully cleans up branches, even when they contain unmerged commits. Previously, `gw delete` would warn "branch has unmerged commits, kept" but still remove the workspace from `gw list` — leaving an orphan branch with no way to find it through Grove.
- Fetch failure warnings during `gw create` and `gw sync` now explain that local state is used, instead of the vague "continuing" message.

## v1.1.4

### New: `gw bug-report`

Collects system info, workspace state, doctor output, and recent logs, then opens a pre-filled GitHub issue in your browser for review before submitting. Use `--print` to output the report to stdout instead.

```bash
gw bug-report          # opens GitHub issue in browser
gw bug-report --print  # prints report to stdout
```

Auto-detects non-TTY environments (CI, piped output) and prints instead of launching a browser.

### `--json` flag for `preset` and `plugin list`

All table-rendering commands now support `--json` / `-j` for machine-readable output:

```bash
gw preset list --json
gw preset show backend --json
gw plugin list --json
```

### Clone retry with exponential backoff

`git clone` operations now retry up to 3 times with exponential backoff (1s, 2s, 4s) on transient network failures. Auth errors (SSH key issues, host key verification) are detected and fail immediately without retrying. Partial clone directories are cleaned up between attempts.

## v1.1.3

### `gw add-repo` now supports remote git URLs

Pass HTTPS, SSH, or `file://` URLs directly to `--repos` and Grove will clone the repo into your first configured `repo_dir` before adding it to the workspace. Works alongside local repo names — mix and match in a single command.

```bash
gw add-repo my-workspace -r https://github.com/owner/new-service.git
gw add-repo my-workspace -r api,https://github.com/owner/lib.git
```

Clones are idempotent: if the repo already exists locally, it's reused. Includes path traversal protection and remote URL verification on re-use.

## v1.1.2

### New: `gw create --replace`

Tear down the current workspace and create a new one in a single step. Detects the current workspace from your cwd, prompts for confirmation (pass `-f` to skip), runs the `pre_delete` hook, deletes it, then creates the new workspace. The old branch is freed so the new workspace can reuse it.

```bash
cd ~/.grove/workspaces/old-feature
gw create new-feature -b feat/new -r api,web --replace
```

### `gw add-repo` auto-detects current workspace

Running `gw add-repo` with no workspace NAME now defaults to the workspace containing your cwd instead of always showing a picker — matching the behavior of `gw status`, `gw run`, and `gw go`. Falls back to the picker when you're not inside a workspace.

## v1.1.0

### Plugin architecture — Grove is now tool-agnostic

Claude Code and Zellij integrations have been extracted from core into standalone plugins. Grove's core is now a pure git worktree orchestrator; tool-specific behavior is composable via lifecycle hooks.

**Install plugins:**

```bash
gw plugin install nicksenap/gw-claude   # Claude Code memory sync + session tracking
gw plugin install nicksenap/gw-zellij   # Zellij close-pane
```

**Or run the new wizard:**

```bash
gw wizard   # detects your tools, installs plugins, configures hooks
```

### New: `pre_delete` lifecycle hook

Fires before workspace teardown. Used by `gw-claude` to harvest memory back to source repos before worktrees are destroyed.

```toml
[hooks]
post_create = "gw claude sync rehydrate {path} && gw claude copy-md {path}"
pre_delete = "gw claude sync harvest {path}"
on_close = "gw zellij close-pane"
```

### New: `gw wizard`

Interactive setup that detects your environment (Claude Code, Zellij) and offers to install the right plugins and configure hooks. Run it after `gw init` or after upgrading.

### Breaking changes

- `gw hook install/uninstall/status` removed — use `gw claude hook install` (from the plugin) instead
- `gw _hook` hidden command removed — the plugin handles this now
- `claude_memory_sync` config field removed — memory sync is now opt-in via hooks
- Legacy Zellij fallback removed — configure `[hooks] on_close` instead
- Legacy `CLAUDE.md` copy fallback removed — use `post_create` hook instead

### Migration from v1.0.x

```bash
gw hook uninstall                        # remove old core hooks (if installed)
gw plugin install nicksenap/gw-claude    # install the plugin
gw wizard                                # configure everything interactively
```

## v1.0.4

### `gw ws delete` — interactive delete under the `ws` subcommand

`gw ws delete` now works the same as `gw delete` — with interactive multi-select when no name is given, `--force` flag, and tab completion. Consistent UX across both entry points.

### Global lifecycle hooks

New `[hooks]` section in `~/.grove/config.toml` lets you integrate Grove with any terminal multiplexer — not just Zellij.

```toml
[hooks]
on_close = "zellij action close-pane"
```

`gw go -c` now fires the `on_close` hook instead of hardcoding Zellij. Placeholders `{name}`, `{path}`, `{branch}` are expanded with shell quoting to prevent injection.

Existing Zellij users: everything keeps working via a fallback. Run `gw doctor` to see the migration hint.

### Doctor checks for missing hooks

`gw doctor` now flags when you're running inside Zellij without an `on_close` hook configured, with a suggested action to add one.
