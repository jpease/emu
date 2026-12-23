package docker

import (
	"io/fs"
	"os"
	"path/filepath"
)

// shareTree makes the staged tree at dir, the source of a read-only bind mount, readable by the container's user
// (HardenArgs), whose uid need not be the owner's: a strict umask would shut it out. Directories and files get read
// for all, and execute for all where the owner has it. Symlinks are left alone.
func shareTree(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() && !d.Type().IsRegular() {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		have := fi.Mode().Perm()
		want := have | 0o444
		if have&0o100 != 0 {
			want |= 0o111
		}
		if want == have {
			return nil
		}
		return os.Chmod(p, want)
	})
}
