package init_cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/AzraelSec/glock/internal/git"
)

// cloneOrResume never mutates an existing destination. A matching worktree
// root with a checked-out commit and the configured origin is already cloned.
func cloneOrResume(g git.Git, ops git.CloneOps) (bool, error) {
	info, err := os.Stat(ops.Path)
	if errors.Is(err, os.ErrNotExist) {
		// A dangling symlink is an existing destination, not a free path.
		if _, linkErr := os.Lstat(ops.Path); linkErr == nil {
			return false, fmt.Errorf("destination %s is a dangling symlink", ops.Path)
		} else if !errors.Is(linkErr, os.ErrNotExist) {
			return false, linkErr
		}
		return false, g.Clone(ops)
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("destination %s exists and is not a directory", ops.Path)
	}
	if err := g.VerifyCheckout(ops); err != nil {
		return false, err
	}
	return true, nil
}
