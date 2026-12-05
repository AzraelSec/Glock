package git

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// VerifyCheckout checks that the destination is a worktree root with the
// expected origin, a checked-out commit, and a readable index.
func (gc GitCLI) VerifyCheckout(ops CloneOps) error {
	// Verify the checkout selected by -C, including its own index.
	env := make([]string, 0)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OPTIONAL_LOCKS":
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "GIT_OPTIONAL_LOCKS=0")
	gitOutput := func(args ...string) (string, error) {
		full := append([]string{"-C", ops.Path}, args...)
		cmd := exec.Command("git", full...)
		cmd.Env = env
		output, err := cmd.Output()
		return strings.TrimSuffix(string(output), "\n"), err
	}
	top, err := gitOutput("rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("destination %s exists but is not a usable Git checkout", ops.Path)
	}
	expected, err := filepath.EvalSymlinks(ops.Path)
	if err != nil {
		return err
	}
	actual, err := filepath.EvalSymlinks(top)
	if err != nil {
		return err
	}
	expected, err = filepath.Abs(expected)
	if err != nil {
		return err
	}
	actual, err = filepath.Abs(actual)
	if err != nil {
		return err
	}
	if expected != actual {
		return fmt.Errorf("destination %s is inside a different Git checkout (%s)", ops.Path, top)
	}
	origin, err := gitOutput("config", "--local", "--get-all", "remote.origin.url")
	if err != nil || origin != string(ops.Remote) {
		return fmt.Errorf("destination %s does not have a single matching origin for %s", ops.Path, ops.Remote)
	}
	if _, err = gitOutput("rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return fmt.Errorf("destination %s has no checked-out commit; inspect the partial checkout", ops.Path)
	}
	// Git treats a missing index as empty, even when HEAD exists (for example,
	// after clone --no-checkout). Check the worktree-specific index explicitly;
	// then ask Git to read it without refreshing or writing it. Do not compare
	// files to HEAD: staged and unstaged user changes must remain untouched.
	indexPath, err := gitOutput("rev-parse", "--git-path", "index")
	if err != nil || indexPath == "" {
		return fmt.Errorf("destination %s: cannot locate checkout index; inspect the partial checkout", ops.Path)
	}
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(ops.Path, indexPath)
	}
	info, err := os.Stat(indexPath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("destination %s has no usable checkout index; inspect the partial checkout", ops.Path)
	}
	check := exec.Command("git", "-C", ops.Path, "-c", "core.fsmonitor=false", "ls-files", "--stage", "-z")
	check.Env = env
	check.Stdout = io.Discard
	if err := check.Run(); err != nil {
		return fmt.Errorf("destination %s has an unreadable checkout index; inspect the partial checkout", ops.Path)
	}
	return nil
}
