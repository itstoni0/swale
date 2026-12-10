package managed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Copy is a private copy of a Terragrunt repository for one state read.
// Terragrunt runs an automatic `terraform init` before `show -json` and `state pull`.
// That init writes a .terragrunt-cache directory into each unit directory.
// After the init, Terragrunt also copies the .terraform.lock.hcl file back into the unit directory.
// No flag or environment variable stops that copy.
// When the commands run in the copy, these writes go to the copy and the repository stays unchanged.
type Copy struct {
	// Root is the repository path in the copy.
	Root string

	// PluginCacheDir is an empty directory for Terraform provider plugins.
	// The units of one state read share it, so that each provider is downloaded once.
	// It is not in the copied tree.
	PluginCacheDir string

	// dir is the temporary directory that holds the copy and the plugin cache.
	dir string
}

// skipNames are the entries that CopyRepo does not copy.
// .git holds the git data.
// .terragrunt-cache and .terraform hold local Terraform data that the automatic init makes again.
var skipNames = map[string]bool{
	".git":              true,
	".terragrunt-cache": true,
	".terraform":        true,
}

// CopyRepo copies the tree that holds root into a new temporary directory.
// The tree is the git working tree that holds root, so that a unit can include a file above root.
// When no directory at or above root holds a .git entry, the tree is root.
// CopyRepo does not copy git data, .terragrunt-cache directories, .terraform directories, or special files.
// CopyRepo puts an empty git repository at the top of the copy, so that get_repo_root finds the top of the copy.
// CopyRepo copies a symbolic link as a link.
// An absolute link to a path in the tree points to the same path in the copy.
// CopyRepo makes the temporary directory in the directory that TMPDIR names.
// When the copy fails, CopyRepo removes the temporary directory.
// The caller removes the copy with Remove.
func CopyRepo(ctx context.Context, root string) (*Copy, error) {
	c, err := copyRepo(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("copy repository: %w", err)
	}
	return c, nil
}

func copyRepo(ctx context.Context, root string) (*Copy, error) {
	if ctx == nil {
		return nil, ErrNilContext
	}
	if strings.TrimSpace(root) == "" {
		return nil, ErrEmptyRoot
	}
	resolved, err := filepath.Abs(root)
	if err == nil {
		// Resolve the links, so that the copy holds the directory and not a link back to the repository.
		resolved, err = filepath.EvalSymlinks(resolved)
	}
	var info fs.FileInfo
	if err == nil {
		info, err = os.Stat(resolved)
	}
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("%w: %s", ErrNotDirectory, root)
	}
	if err != nil {
		return nil, err
	}
	top, rel, git := treeTop(resolved)

	dir, err := os.MkdirTemp("", "swale-state-")
	if err != nil {
		return nil, err
	}
	c := &Copy{
		Root:           filepath.Join(dir, "tree", rel),
		PluginCacheDir: filepath.Join(dir, "plugin-cache"),
		dir:            dir,
	}
	tree := filepath.Join(dir, "tree")
	err = copyTree(ctx, top, tree)
	if err == nil && git {
		err = emptyGit(filepath.Join(tree, ".git"))
	}
	if err == nil {
		err = os.Mkdir(c.PluginCacheDir, 0o700)
	}
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(dir))
	}
	return c, nil
}

// Remove deletes the copy and the plugin cache.
// Remove returns no error when the copy is already gone.
func (c *Copy) Remove() error {
	if err := os.RemoveAll(c.dir); err != nil {
		return fmt.Errorf("remove repository copy: %w", err)
	}
	return nil
}

// treeTop returns the nearest directory at or above dir that holds a .git entry.
// A .git file, as in a linked worktree, counts the same as a .git directory.
// treeTop also returns the path of dir under that directory, and true.
// When no such directory exists, treeTop returns dir, ".", and false.
func treeTop(dir string) (top, rel string, git bool) {
	rel = "."
	for current := dir; ; {
		if _, err := os.Lstat(filepath.Join(current, ".git")); err == nil {
			return current, rel, true
		}
		parent := filepath.Dir(current)
		if parent == current {
			return dir, ".", false
		}
		rel = filepath.Join(filepath.Base(current), rel)
		current = parent
	}
}

// copyTree copies the tree at src to dst.
// dst must not exist.
// copyTree gives each directory and each file only the owner permission bits of the source.
// The copy can hold state, so that no other user can read it.
func copyTree(ctx context.Context, src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		target := filepath.Join(dst, strings.TrimPrefix(path, src))
		if path != src && skipNames[d.Name()] {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		switch {
		case d.IsDir():
			return os.Mkdir(target, 0o700)
		case d.Type()&fs.ModeSymlink != 0:
			return copyLink(src, dst, path, target)
		case d.Type().IsRegular():
			return copyFile(path, target)
		}
		// A socket, a named pipe, or a device is not part of a Terragrunt configuration.
		return nil
	})
}

// copyLink makes a link at target with the link target of path.
// An absolute link target in the tree at src points to the same path under dst.
func copyLink(src, dst, path, target string) error {
	link, err := os.Readlink(path)
	if err == nil {
		if filepath.IsAbs(link) && (link == src || strings.HasPrefix(link, src+string(filepath.Separator))) {
			link = filepath.Join(dst, strings.TrimPrefix(link, src))
		}
		err = os.Symlink(link, target)
	}
	return err
}

// copyFile copies the regular file at path to target.
// The copy has the owner permission bits of path.
func copyFile(path, target string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err == nil {
		var out *os.File
		out, err = os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()&0o700)
		if err == nil {
			_, err = io.Copy(out, in)
			err = errors.Join(err, out.Close())
		}
	}
	return err
}

// emptyGit makes an empty git repository at dir.
// git accepts a directory with a HEAD file, an objects directory, and a refs directory as a repository.
func emptyGit(dir string) error {
	err := os.Mkdir(dir, 0o700)
	for _, sub := range []string{"objects", "refs"} {
		if err == nil {
			err = os.Mkdir(filepath.Join(dir, sub), 0o700)
		}
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600)
	}
	return err
}
