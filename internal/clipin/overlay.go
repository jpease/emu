package clipin

import (
	"io/fs"
	"path"
	"slices"
	"testing/fstest"

	shipped "github.com/jpease/emu"
)

// ImageFS is the binary's image/ tree with a's image/clis files in place of the embedded ones: the one tree the
// container build's context, the build VM's context and the macOS golden's inputs all come from, and the one the
// image's asset digest is taken over.
func (a Active) ImageFS() (fs.FS, error) {
	sub, err := fs.Sub(shipped.Assets, "image")
	if err != nil {
		return nil, err
	}
	if !a.Overridden() {
		return sub, nil
	}
	return layerFS{base: sub, files: fstest.MapFS{
		"clis/package.json":      &fstest.MapFile{Data: a.Package, Mode: 0o644},
		"clis/package-lock.json": &fstest.MapFile{Data: a.Lock, Mode: 0o644},
	}}, nil
}

// layerFS layers files over base: a path files holds is read from it, every other path from base. files only replace
// files of base. Its directory listings report the replaced files' own sizes, so a walk that sizes tar headers from
// them (tarFS, os.CopyFS) writes a replacement whole.
type layerFS struct {
	base  fs.FS
	files fstest.MapFS
}

func (o layerFS) Open(name string) (fs.File, error) {
	if _, ok := o.files[name]; ok {
		return o.files.Open(name)
	}
	return o.base.Open(name)
}

func (o layerFS) ReadDir(name string) ([]fs.DirEntry, error) {
	des, err := fs.ReadDir(o.base, name)
	if err != nil {
		return nil, err
	}
	des = slices.Clone(des)
	for i, de := range des {
		p := path.Join(name, de.Name())
		if _, ok := o.files[p]; !ok {
			continue
		}
		fi, err := fs.Stat(o.files, p)
		if err != nil {
			return nil, err
		}
		des[i] = fs.FileInfoToDirEntry(fi)
	}
	return des, nil
}
