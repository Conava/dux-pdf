package e2e

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

// A file name can have bytes that aren't valid UTF-8. The app then writes the path as a file:// address. Each of these
// names is what another one turns into when that goes wrong:
//
//	a lost byte                caf\xe9.pdf -> caf<U+FFFD>.pdf
//	decoded once too often     caf%E9.pdf -> caf\xe9.pdf, caf%25E9.pdf -> caf%E9.pdf
//	escaped once too often     caf%E9.pdf -> caf%25E9.pdf
//	compared as it is shown    caf\xe9.pdf = caf\xe8.pdf
var lookAlikes = []struct{ name, escaped string }{
	{"caf\xe9.pdf", "caf%E9.pdf"},
	{"caf\xe8.pdf", "caf%E8.pdf"},
	{"caf%E9.pdf", "caf%25E9.pdf"},
	{"caf%25E9.pdf", "caf%2525E9.pdf"},
	{"caf\ufffd.pdf", "caf%EF%BF%BD.pdf"},
}

// folder has the look-alikes, each with one page more than the one before.
type folder struct {
	t       *testing.T
	root    string // of everything that is watched
	path    string
	address string // of path
	hashes  map[string][sha256.Size]byte
}

func lookAlikesIn(t *testing.T, root, name, escaped string) *folder {
	t.Helper()
	f := &folder{t: t, root: filepath.Join(root, "files")}
	f.path, f.address = filepath.Join(f.root, name), "file://"+f.root+"/"+escaped
	require.NoError(t, os.MkdirAll(f.path, 0o700))
	for i, file := range lookAlikes {
		write(t, filepath.Join(f.path, file.name), pdftest.Text(i+1))
	}
	f.hashes = f.look()
	return f
}

// text is the path of a file as the app has to write it.
func (f *folder) text(prefix string, i int) string {
	if name := lookAlikes[i].name; utf8.ValidString(f.path + name) {
		return f.path + "/" + prefix + name
	}
	return f.address + "/" + prefix + lookAlikes[i].escaped
}

func (f *folder) look() map[string][sha256.Size]byte {
	f.t.Helper()
	hashes := map[string][sha256.Size]byte{}
	require.NoError(f.t, filepath.WalkDir(f.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		hashes[strings.TrimPrefix(path, f.root+"/")] = sha256.Sum256(data)
		return err
	}))
	return hashes
}

// touched fails unless exactly these files are new or different since the last look.
func (f *folder) touched(step string, want ...string) {
	f.t.Helper()
	now, changed := f.look(), []string{}
	for name, hash := range now {
		if before, known := f.hashes[name]; !known || before != hash {
			changed = append(changed, name)
		}
	}
	for name := range f.hashes {
		if _, there := now[name]; !there {
			changed = append(changed, name+" is gone")
		}
	}
	f.hashes = now
	require.ElementsMatch(f.t, want, changed, step)
}

func TestNoLookAlikeIsEverTouched(t *testing.T) {
	for name, linked := range map[string]bool{"files": false, "hard links in a folder with an invalid byte": true} {
		t.Run(name, func(t *testing.T) {
			a := startApp(t)
			var f *folder
			if !linked {
				f = lookAlikesIn(t, a.root, "d", "d")
			} else {
				lookAlikesIn(t, a.root, "b\ufffd", "")
				f = lookAlikesIn(t, a.root, "b\xff", "b%FF")
				// A file with a second name is written in place, so both change.
				require.NoError(t, os.Mkdir(filepath.Join(f.root, "second"), 0o700))
				for _, file := range lookAlikes {
					require.NoError(t, os.Link(filepath.Join(f.path, file.name), filepath.Join(f.root, "second", file.name)))
				}
				f.hashes = f.look()
			}
			inFolder := func(name string) string { return filepath.Join(filepath.Base(f.path), name) }
			target := opened(a.must("doc.new", nil))
			for i, file := range lookAlikes {
				step := func(what string) string { return fmt.Sprintf("%s %q", what, file.name) }
				path, own := f.text("", i), []string{inFolder(file.name)}
				if linked {
					own = append(own, filepath.Join("second", file.name))
				}

				answer := a.must("doc.open", map[string]any{"path": path})
				d := opened(answer)
				require.Equal(t, path, answer["path"], step("open"))
				require.Len(t, d.pages, i+1, step("open"))
				a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
				a.edit(d, title("changed"))
				f.touched(step("change"))

				require.Equal(t, path, a.must("doc.save", map[string]any{"docId": d.id})["path"], step("save"))
				f.touched(step("save"), own...)

				copied := f.text("new-", i)
				require.Equal(t, copied, a.must("doc.save", map[string]any{"docId": d.id, "path": copied})["path"], step("save as"))
				f.touched(step("save as"), inFolder("new-"+file.name))

				inserted := a.edit(target, insertFile(target.pages[0], path, ""))["created"]
				assert.Len(t, inserted, i+1, step("insert"))
				f.touched(step("insert"))
			}
			a.quit()
			f.touched("quit")
		})
	}
}

func TestAfterAKillOnlyTheFileThatWasChangedIsSaved(t *testing.T) {
	a := startApp(t)
	f := lookAlikesIn(t, a.root, "d", "d")
	d := a.open(f.text("", 0))
	a.must("doc.setMode", map[string]any{"docId": d.id, "mode": "edit"})
	a.edit(d, insertFile(d.pages[0], f.text("", 1), ""))
	a.kept(filepath.Join(f.path, lookAlikes[0].name), "", onDisk{changes: 1})
	a.kill()

	b := startWindow(t, a.root)
	list := b.listed()
	require.Len(t, list, 1)
	assert.Equal(t, f.text("", 0), list[0]["path"])
	assert.Equal(t, "caf\ufffd.pdf", list[0]["title"])
	back := b.recover("")
	assert.Equal(t, f.text("", 0), back["path"])
	assert.Len(t, back["pages"], 3, "with the two inserted ones")
	f.touched("recover")
	b.must("doc.save", map[string]any{"docId": back["docId"]})
	f.touched("save", filepath.Join("d", lookAlikes[0].name))
	b.quit()
	f.touched("quit")
}

func TestAFileOpensInTheWindowThatHasItAndNotInOneWithALookAlike(t *testing.T) {
	command := filepath.Join(t.TempDir(), "dpdf")
	build := exec.Command("go", "build", "-tags=patient", "-o", command, "../../cmd/dpdf")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := build.CombinedOutput()
	require.NoError(t, err, "%s", out)

	one := startApp(t)
	two := startWindow(t, one.root)
	f := lookAlikesIn(t, one.root, "d", "d")
	inOne, inTwo := one.subscribe("ui"), two.subscribe("ui")
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), limit) //nolint:forbidigo // only a program that hangs takes this long
		defer cancel()
		cmd := exec.CommandContext(ctx, command, args...)
		cmd.Dir, cmd.Env = f.path, append(two.cmd.Env, "PATH=", appEnv+"=") // without PATH it can't start an interface
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%q: %s", args, out)
		return string(out)
	}
	opens := func(i int, n float64) map[string]any {
		return map[string]any{"action": "open", "paths": []any{f.text("", i)}, "new": false, "n": n}
	}
	revealed := func(i int) any {
		return two.must("ui.reveal", map[string]any{"paths": []string{f.text("", i)}, "others": true})["revealed"]
	}

	one.must("doc.open", map[string]any{"path": f.text("", 1)})
	assert.Empty(t, revealed(0), "the other window has only a look-alike")
	assert.Equal(t, []any{f.text("", 1)}, revealed(1))
	assert.Equal(t, opens(1, 1), next(t, inOne))

	told := 0.0
	for i, file := range lookAlikes {
		two.must("ui.focused", nil)
		run(file.name)
		if i == 1 {
			assert.Equal(t, opens(i, 2), next(t, inOne), "%q is open there", file.name)
			continue
		}
		told++
		assert.Equal(t, opens(i, told), next(t, inTwo), "%q is open nowhere", file.name)
		assert.Contains(t, run("ipc", "source.inspect", "path="+filepath.Join(f.path, file.name)), fmt.Sprintf(`"pages": %d,`, i+1))
	}
	assert.Empty(t, inOne)
	f.touched("open")
}
