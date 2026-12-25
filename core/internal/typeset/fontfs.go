package typeset

import (
	"cmp"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Only the given folders have content, written as io/fs paths without the leading slash. The folders above them exist
// but are empty, everything else is missing, and links that lead out of a folder don't open.
func FontFS(roots ...string) fs.FS { return fontFS(roots) }

type fontFS []string

func (f fontFS) Open(name string) (fs.File, error) {
	refuse := func(err error) (fs.File, error) { return nil, &fs.PathError{Op: "open", Path: name, Err: err} }
	if !fs.ValidPath(name) {
		return refuse(fs.ErrInvalid)
	}
	for _, root := range f {
		rel, ok := strings.CutPrefix(name+"/", root+"/")
		if !ok {
			continue
		}
		dir, err := os.OpenRoot("/" + root)
		if err != nil {
			return refuse(err)
		}
		defer dir.Close()
		rel = path.Clean(rel)
		// Without O_NONBLOCK, opening a pipe would wait for a writer.
		file, err := dir.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return refuse(err)
		}
		if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() && !info.IsDir() {
			file.Close()
			return refuse(cmp.Or(err, fs.ErrPermission))
		}
		return fontFile{file}, nil
	}
	if name == "." || slices.ContainsFunc(f, func(root string) bool { return strings.HasPrefix(root, name+"/") }) {
		return emptyFolder{path.Base(name)}, nil
	}
	return refuse(fs.ErrNotExist)
}

type readOnly interface {
	fs.ReadDirFile
	io.ReaderAt
	io.Seeker
}

// fontFile hides the methods of os.File that write.
type fontFile struct{ readOnly }

type emptyFolder struct{ name string }

func (d emptyFolder) Stat() (fs.FileInfo, error) { return emptyFolderInfo(d), nil }
func (d emptyFolder) Close() error               { return nil }
func (d emptyFolder) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.name, Err: fs.ErrInvalid}
}

func (d emptyFolder) ReadDir(n int) ([]fs.DirEntry, error) {
	if n > 0 {
		return nil, io.EOF
	}
	return nil, nil
}

type emptyFolderInfo struct{ name string }

func (i emptyFolderInfo) Name() string       { return i.name }
func (i emptyFolderInfo) Size() int64        { return 0 }
func (i emptyFolderInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (i emptyFolderInfo) ModTime() time.Time { return time.Time{} }
func (i emptyFolderInfo) IsDir() bool        { return true }
func (i emptyFolderInfo) Sys() any           { return nil }
