package chat

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// workspaceInfo is the indexed grouping of one working directory: Directory is
// the top-level folder row, Worktree the checkout inside it, Branch the
// checkout's branch when it is known.
type workspaceInfo struct {
	Directory string
	Worktree  string
	Branch    string
}

func directoryMissing(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err != nil || !info.IsDir()
}

// BranchAt reports the branch checked out in dir, or "" when dir is not a git
// working tree. A missing git binary is treated the same as a non-repo:
// branch display is optional metadata and should not fail its caller.
func BranchAt(ctx context.Context, dir string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "symbolic-ref", "--short", "-q", "HEAD").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) || errors.Is(err, exec.ErrNotFound) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// resolveWorkspaces inspects each distinct cwd once. Git sessions group under
// their repository's main checkout root and keep their own checkout as the
// worktree layer; sessions outside git remain grouped by their cwd.
func resolveWorkspaces(ctx context.Context, cwds []string) map[string]workspaceInfo {
	infos := make([]workspaceInfo, len(cwds))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, cwd := range cwds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			infos[i] = inspectWorkspace(ctx, cwd)
		}()
	}
	wg.Wait()

	// Removed Codex worktrees have no git metadata left; match their repository
	// name to a main checkout in this batch when that name is unambiguous.
	mainRoots := map[string][]string{}
	for _, info := range infos {
		if info.Directory != "" && info.Worktree == info.Directory {
			name := filepath.Base(info.Directory)
			mainRoots[name] = append(mainRoots[name], info.Directory)
		}
	}
	out := make(map[string]workspaceInfo, len(cwds))
	for i, cwd := range cwds {
		info := infos[i]
		if info.Directory == "" {
			if roots := mainRoots[filepath.Base(cwd)]; len(roots) == 1 {
				info.Directory = roots[0]
			} else {
				info.Directory = cwd
			}
		}
		out[cwd] = info
	}
	return out
}

func inspectWorkspace(ctx context.Context, cwd string) workspaceInfo {
	path := filepath.Clean(cwd)
	out, err := exec.CommandContext(ctx, "git", "-C", path,
		"rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir", "--show-toplevel").Output()
	if err != nil {
		// A removed worktree still owns its past conversations; its path is
		// the only record of where it came from.
		if mainRoot, ok := claudeWorktreeMain(path); ok {
			return workspaceInfo{Directory: mainRoot, Worktree: path}
		}
		if isCodexWorktree(path) {
			return workspaceInfo{Worktree: path}
		}
		return workspaceInfo{Directory: path}
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 3 {
		return workspaceInfo{Directory: path}
	}
	gitDir, commonDir, topLevel := filepath.Clean(lines[0]), filepath.Clean(lines[1]), filepath.Clean(lines[2])
	branch, _ := BranchAt(ctx, path)
	if gitDir == commonDir || !strings.HasPrefix(gitDir, filepath.Join(commonDir, "worktrees")+string(filepath.Separator)) {
		return workspaceInfo{Directory: topLevel, Worktree: topLevel, Branch: branch}
	}
	return workspaceInfo{Directory: filepath.Dir(commonDir), Worktree: topLevel, Branch: branch}
}

// claudeWorktreeMain handles a removed worktree that lived inside the
// repository at <repo>/.claude/worktrees/<name>.
func claudeWorktreeMain(path string) (string, bool) {
	marker := string(filepath.Separator) + filepath.Join(".claude", "worktrees") + string(filepath.Separator)
	index := strings.Index(path, marker)
	if index <= 0 {
		return "", false
	}
	return path[:index], true
}

// isCodexWorktree recognizes Codex's removed worktree directories, laid out as
// <config>/.codex/worktrees/<worktree id>/<repository name>.
func isCodexWorktree(path string) bool {
	marker := string(filepath.Separator) + filepath.Join(".codex", "worktrees") + string(filepath.Separator)
	index := strings.Index(path, marker)
	if index < 0 {
		return false
	}
	rest := strings.Trim(path[index+len(marker):], string(filepath.Separator))
	return strings.Contains(rest, string(filepath.Separator))
}
