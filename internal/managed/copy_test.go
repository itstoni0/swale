package managed_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/itstoni0/swale/internal/managed"
)

// writeFile writes data to rel under root and makes the parent directories.
func writeFile(t *testing.T, root, rel, data string, perm fs.FileMode) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
}

// treeDigest returns one line for each entry under root.
// A line holds the path, the type, the permission bits, the modification time, and the content digest or the link target.
func treeDigest(t *testing.T, root string) []string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := path + " " + info.Mode().String() + " " + info.ModTime().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			line += " -> " + target
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			line += " " + hex.EncodeToString(sum[:])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

// privateTemp points TMPDIR at a new directory and returns the directory.
func privateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

// assertEmptyDir fails when dir has an entry.
func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("%s holds %v, want no entry", dir, names)
	}
}

func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s exists or cannot be read: %v", path, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sampleTree makes a repository tree with a .git directory.
// The tree has a unit, its lock file, its local state, a module, local Terraform data, and symbolic links.
// sampleTree returns the repository root, which has its symbolic links resolved.
func sampleTree(t *testing.T) string {
	t.Helper()
	top := resolvePath(t, t.TempDir())
	writeFile(t, top, ".git/HEAD", "ref: refs/heads/main\n", 0o644)
	writeFile(t, top, ".git/objects/pack/large", "git object", 0o444)
	writeFile(t, top, "root.hcl", "# root\n", 0o644)
	writeFile(t, top, "modules/empty/main.tf", "# module\n", 0o644)
	writeFile(t, top, "live/vpc/terragrunt.hcl", "# unit\n", 0o644)
	writeFile(t, top, "live/vpc/.terraform.lock.hcl", "# lock\n", 0o644)
	writeFile(t, top, "live/vpc/terraform.tfstate", "{}\n", 0o600)
	writeFile(t, top, "live/vpc/hook.sh", "#!/bin/sh\n", 0o755)
	writeFile(t, top, "live/vpc/.terragrunt-cache/hash/provider", "provider binary", 0o755)
	writeFile(t, top, "live/vpc/.terraform/providers/provider", "provider binary", 0o755)
	writeFile(t, top, "live/vpc/sub/.git", "gitdir: ../../../.git/modules/sub\n", 0o644)
	writeFile(t, top, "live/vpc/sub/file.hcl", "# submodule file\n", 0o644)
	for link, target := range map[string]string{
		"live/modules":  "../modules",
		"live/absolute": filepath.Join(top, "modules"),
		"live/outside":  "/dev/null",
		"live/loop":     "loop",
	} {
		if err := os.Symlink(target, filepath.Join(top, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(top, "live", "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	return top
}

func TestCopyRepoCopiesTheTreeThatHoldsTheRepository(t *testing.T) {
	temp := privateTemp(t)
	top := sampleTree(t)
	root := filepath.Join(top, "live")
	before := treeDigest(t, top)

	repo, err := managed.CopyRepo(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Remove() })

	if !strings.HasPrefix(repo.Root, temp+string(filepath.Separator)) {
		t.Fatalf("copy root %s is not under TMPDIR %s", repo.Root, temp)
	}
	if filepath.Base(repo.Root) != "live" {
		t.Fatalf("copy root %s does not keep the path under the repository top", repo.Root)
	}
	tree := filepath.Dir(repo.Root)

	// The copy holds the files of the tree above root, so that find_in_parent_folders and relative sources work.
	for rel, want := range map[string]string{
		"root.hcl":                     "# root\n",
		"modules/empty/main.tf":        "# module\n",
		"live/vpc/terragrunt.hcl":      "# unit\n",
		"live/vpc/.terraform.lock.hcl": "# lock\n",
		"live/vpc/terraform.tfstate":   "{}\n",
		"live/vpc/sub/file.hcl":        "# submodule file\n",
		"live/modules/empty/main.tf":   "# module\n",
		"live/absolute/empty/main.tf":  "# module\n",
	} {
		if got := readFile(t, filepath.Join(tree, rel)); got != want {
			t.Fatalf("%s = %q, want %q", rel, got, want)
		}
	}

	// The copy keeps the owner permission bits, so that a hook script can run.
	info, err := os.Stat(filepath.Join(tree, "live", "vpc", "hook.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("hook.sh mode = %s, want the owner execute bit", info.Mode())
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("hook.sh mode = %s, want no group or other bits", info.Mode())
	}

	// A relative link stays relative.
	// An absolute link into the tree points at the copy.
	// A link out of the tree stays the same.
	for rel, want := range map[string]string{
		"live/modules":  "../modules",
		"live/absolute": filepath.Join(tree, "modules"),
		"live/outside":  "/dev/null",
		"live/loop":     "loop",
	} {
		got, err := os.Readlink(filepath.Join(tree, rel))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("link %s -> %s, want %s", rel, got, want)
		}
	}

	// The copy has no git data, no local Terraform data, and no special file.
	for _, rel := range []string{
		".git/objects/pack",
		"live/vpc/.terragrunt-cache",
		"live/vpc/.terraform",
		"live/vpc/sub/.git",
		"live/fifo",
	} {
		assertAbsent(t, filepath.Join(tree, rel))
	}

	// The copy has an empty git repository at the top, so that get_repo_root finds the top of the copy.
	if got := readFile(t, filepath.Join(tree, ".git", "HEAD")); got != "ref: refs/heads/main\n" {
		t.Fatalf(".git/HEAD = %q", got)
	}
	for _, dir := range []string{"objects", "refs"} {
		assertEmptyDir(t, filepath.Join(tree, ".git", dir))
	}

	// The plugin cache is an empty directory out of the copied tree.
	assertEmptyDir(t, repo.PluginCacheDir)
	if strings.HasPrefix(repo.PluginCacheDir, tree+string(filepath.Separator)) {
		t.Fatalf("plugin cache %s is in the copied tree %s", repo.PluginCacheDir, tree)
	}

	// A write into the copy, as the automatic terraform init does, does not change the repository.
	writeFile(t, repo.Root, "vpc/.terraform.lock.hcl", "# changed lock\n", 0o644)
	writeFile(t, repo.Root, "vpc/.terragrunt-cache/new/main.tf", "# cache\n", 0o644)
	writeFile(t, repo.Root, "absolute/empty/new.tf", "# through the link\n", 0o644)
	writeFile(t, repo.PluginCacheDir, "provider", "provider binary", 0o755)
	if after := treeDigest(t, top); !reflect.DeepEqual(after, before) {
		t.Fatalf("the repository changed\nbefore: %v\nafter:  %v", before, after)
	}

	// Remove deletes the copy and the plugin cache.
	if err := repo.Remove(); err != nil {
		t.Fatal(err)
	}
	assertEmptyDir(t, temp)
	if err := repo.Remove(); err != nil {
		t.Fatalf("a second Remove: %v", err)
	}
	if after := treeDigest(t, top); !reflect.DeepEqual(after, before) {
		t.Fatalf("Remove changed the repository\nbefore: %v\nafter:  %v", before, after)
	}
}

func TestCopyRepoWithoutGitCopiesOnlyTheRepository(t *testing.T) {
	temp := privateTemp(t)
	parent := resolvePath(t, t.TempDir())
	writeFile(t, parent, "root.hcl", "# root\n", 0o644)
	root := filepath.Join(parent, "live")
	writeFile(t, root, "vpc/terragrunt.hcl", "# unit\n", 0o644)

	repo, err := managed.CopyRepo(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(repo.Root, "vpc", "terragrunt.hcl")); got != "# unit\n" {
		t.Fatalf("terragrunt.hcl = %q", got)
	}
	tree := filepath.Dir(repo.Root)
	assertAbsent(t, filepath.Join(tree, "root.hcl"))
	assertAbsent(t, filepath.Join(repo.Root, ".git"))
	if err := repo.Remove(); err != nil {
		t.Fatal(err)
	}
	assertEmptyDir(t, temp)
}

func TestCopyRepoFindsAGitFile(t *testing.T) {
	privateTemp(t)
	top := resolvePath(t, t.TempDir())
	writeFile(t, top, ".git", "gitdir: /elsewhere/.git/worktrees/top\n", 0o644)
	writeFile(t, top, "root.hcl", "# root\n", 0o644)
	writeFile(t, top, "live/vpc/terragrunt.hcl", "# unit\n", 0o644)

	repo, err := managed.CopyRepo(context.Background(), filepath.Join(top, "live"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Remove() })
	tree := filepath.Dir(repo.Root)
	if got := readFile(t, filepath.Join(tree, "root.hcl")); got != "# root\n" {
		t.Fatalf("root.hcl = %q", got)
	}
	if got := readFile(t, filepath.Join(tree, ".git", "HEAD")); got != "ref: refs/heads/main\n" {
		t.Fatalf(".git/HEAD = %q", got)
	}
}

func TestCopyRepoAtTheGitTop(t *testing.T) {
	privateTemp(t)
	top := resolvePath(t, t.TempDir())
	writeFile(t, top, ".git/HEAD", "ref: refs/heads/main\n", 0o644)
	writeFile(t, top, "vpc/terragrunt.hcl", "# unit\n", 0o644)

	repo, err := managed.CopyRepo(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Remove() })
	if got := readFile(t, filepath.Join(repo.Root, "vpc", "terragrunt.hcl")); got != "# unit\n" {
		t.Fatalf("terragrunt.hcl = %q", got)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
}

func TestCopyRepoResolvesALinkedRoot(t *testing.T) {
	temp := privateTemp(t)
	top := resolvePath(t, t.TempDir())
	writeFile(t, top, ".git/HEAD", "ref: refs/heads/main\n", 0o644)
	writeFile(t, top, "vpc/terragrunt.hcl", "# unit\n", 0o644)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(top, link); err != nil {
		t.Fatal(err)
	}
	before := treeDigest(t, top)

	repo, err := managed.CopyRepo(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Remove() })
	info, err := os.Lstat(repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatalf("copy root mode = %s, want a directory", info.Mode())
	}
	if !strings.HasPrefix(repo.Root, temp+string(filepath.Separator)) {
		t.Fatalf("copy root %s is not under TMPDIR %s", repo.Root, temp)
	}
	writeFile(t, repo.Root, "vpc/.terraform.lock.hcl", "# lock\n", 0o644)
	if after := treeDigest(t, top); !reflect.DeepEqual(after, before) {
		t.Fatalf("the repository changed\nbefore: %v\nafter:  %v", before, after)
	}
}

func TestCopyRepoRelativeRoot(t *testing.T) {
	privateTemp(t)
	top := resolvePath(t, t.TempDir())
	writeFile(t, top, "live/vpc/terragrunt.hcl", "# unit\n", 0o644)
	t.Chdir(top)

	repo, err := managed.CopyRepo(context.Background(), "live")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Remove() })
	if !filepath.IsAbs(repo.Root) {
		t.Fatalf("copy root %s is not absolute", repo.Root)
	}
	if got := readFile(t, filepath.Join(repo.Root, "vpc", "terragrunt.hcl")); got != "# unit\n" {
		t.Fatalf("terragrunt.hcl = %q", got)
	}
}

func TestCopyRepoRejectsBadInput(t *testing.T) {
	temp := privateTemp(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		root string
		want error
	}{
		{name: "nil context", root: t.TempDir(), want: managed.ErrNilContext},
		{name: "empty root", ctx: context.Background(), root: " \n", want: managed.ErrEmptyRoot},
		{name: "missing root", ctx: context.Background(), root: filepath.Join(t.TempDir(), "missing"), want: os.ErrNotExist},
		{name: "file root", ctx: context.Background(), root: file, want: managed.ErrNotDirectory},
		{name: "canceled context", ctx: canceled, root: t.TempDir(), want: context.Canceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, err := managed.CopyRepo(tc.ctx, tc.root)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error %v, want %v", err, tc.want)
			}
			if !strings.HasPrefix(err.Error(), "copy repository:") {
				t.Fatalf("error %q does not start with %q", err, "copy repository:")
			}
			if repo != nil {
				t.Fatalf("copy = %#v, want nil", repo)
			}
			assertEmptyDir(t, temp)
		})
	}
}

func TestCopyRepoReportsAMissingWorkingDirectory(t *testing.T) {
	privateTemp(t)
	gone := t.TempDir()
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	repo, err := managed.CopyRepo(context.Background(), "live")
	if err == nil {
		t.Fatalf("copy = %#v, want an error", repo)
	}
	if !strings.HasPrefix(err.Error(), "copy repository:") {
		t.Fatalf("error %q does not start with %q", err, "copy repository:")
	}
}

func TestCopyRepoReportsAMissingTempDirectory(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	root := t.TempDir()
	repo, err := managed.CopyRepo(context.Background(), root)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("copy = %#v, error %v, want %v", repo, err, os.ErrNotExist)
	}
}

func TestCopyRepoRemovesThePartialCopyWhenAFileCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a file with no permission bits")
	}
	temp := privateTemp(t)
	root := t.TempDir()
	writeFile(t, root, "a/terragrunt.hcl", "# unit\n", 0o644)
	writeFile(t, root, "b/secret.tfstate", "{}\n", 0o000)
	repo, err := managed.CopyRepo(context.Background(), root)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("copy = %#v, error %v, want %v", repo, err, fs.ErrPermission)
	}
	if !strings.Contains(err.Error(), "secret.tfstate") {
		t.Fatalf("error %q does not name the file", err)
	}
	assertEmptyDir(t, temp)
}

func TestCopyRepoRemovesThePartialCopyWhenADirectoryCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a directory with no permission bits")
	}
	temp := privateTemp(t)
	root := t.TempDir()
	writeFile(t, root, "a/terragrunt.hcl", "# unit\n", 0o644)
	locked := filepath.Join(root, "b")
	writeFile(t, locked, "terragrunt.hcl", "# unit\n", 0o644)
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	repo, err := managed.CopyRepo(context.Background(), root)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("copy = %#v, error %v, want %v", repo, err, fs.ErrPermission)
	}
	assertEmptyDir(t, temp)
}

func TestCopyRepoReportsARemoveFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove a file from a directory with no write permission")
	}
	temp := privateTemp(t)
	root := t.TempDir()
	writeFile(t, root, "vpc/terragrunt.hcl", "# unit\n", 0o644)
	repo, err := managed.CopyRepo(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	// The temporary directory cannot lose an entry while it has no write permission.
	if err := os.Chmod(temp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(temp, 0o700)
		_ = repo.Remove()
	})
	err = repo.Remove()
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("error %v, want %v", err, fs.ErrPermission)
	}
	if !strings.HasPrefix(err.Error(), "remove repository copy:") {
		t.Fatalf("error %q does not start with %q", err, "remove repository copy:")
	}
}
