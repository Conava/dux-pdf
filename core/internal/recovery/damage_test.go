package recovery

import (
	"bytes"
	"encoding/binary"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// leaveBehind is what a crash leaves of a document with these changes.
func leaveBehind(t *testing.T, root, password string, entries ...Entry) string {
	t.Helper()
	known, _ := os.ReadDir(root)
	// With this clock Close waits as long as it takes, also on a slow machine.
	synctest.Test(t, func(t *testing.T) {
		j := Open(root).Begin(testStart(), inMemory(basePDF), password, unexpected(t))
		source := inMemory(secretPDF)
		for _, entry := range entries {
			j.Append(entry, &source)
		}
		j.Clean(false)
		j.Close()
	})
	all, err := os.ReadDir(root)
	require.NoError(t, err)
	for _, entry := range all {
		if !slices.ContainsFunc(known, func(k os.DirEntry) bool { return k.Name() == entry.Name() }) {
			return filepath.Join(root, entry.Name())
		}
	}
	require.Fail(t, "no new folder")
	return ""
}

func framesOf(t *testing.T, folder string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, logFile))
	require.NoError(t, err)
	var frames [][]byte
	for len(data) > 0 {
		size := frameSize(data)
		require.NotZero(t, size)
		frames, data = append(frames, data[:size:size]), data[size:]
	}
	return frames
}

func writeLog(t *testing.T, folder string, data []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(folder, logFile), data, 0o600))
}

func readAgain(t *testing.T, root, password string) (Content, error) {
	t.Helper()
	claimed := Open(root).Claim(50)
	require.Len(t, claimed, 1)
	defer claimed[0].Release()
	return claimed[0].Read(password)
}

func TestAWriteThatNeverFinishedCostsOnlyItself(t *testing.T) {
	root := t.TempDir()
	changes := []Entry{title("a"), title("b"), title("the last one, which is a little longer than those before")}
	folder := leaveBehind(t, root, "", changes...)
	frames := framesOf(t, folder)
	require.Len(t, frames, 4)
	last := frames[3]
	whole := slices.Concat(frames[:3]...)

	tails := map[string][]byte{"zeros": make([]byte, 5000), "a full frame of zeros": slices.Concat(last[:4], make([]byte, len(last)-4))}
	for cut := range last {
		tails[fmt.Sprintf("cut at %d", cut)] = last[:cut]
	}
	for _, cut := range []int{1, 4, 20, len(last) - 8} {
		tails[fmt.Sprintf("cut at %d, then zeros", cut)] = slices.Concat(last[:cut], make([]byte, 4096))
	}
	for name, tail := range tails {
		writeLog(t, folder, slices.Concat(whole, tail))
		got, err := readAgain(t, root, "")
		require.NoError(t, err, name)
		require.Equal(t, changes[:2], got.Entries, name)
	}

	for _, tail := range [][]byte{last[:len(last)-1], make([]byte, 5000)} {
		writeLog(t, folder, slices.Concat(whole, tail))
		claimed := claimOne(t, root)
		_, err := claimed.Read("")
		require.NoError(t, err)
		synctest.Test(t, func(t *testing.T) {
			j := goOn(t, claimed, "")
			j.Append(title("c"), nil)
			j.Close()
		})
		require.Len(t, framesOf(t, folder), 4, "nothing of the tail is left")
		got, err := readAgain(t, root, "")
		require.NoError(t, err)
		require.Equal(t, []Entry{changes[0], changes[1], title("c")}, got.Entries)
	}
}

func TestDamageInTheMiddleOfTheLogIsNoticed(t *testing.T) {
	root := t.TempDir()
	changes := []Entry{title("a"), title("b"), title("c")}
	folder := leaveBehind(t, root, "", changes...)
	frames := framesOf(t, folder)
	foreign := framesOf(t, leaveBehind(t, t.TempDir(), "", changes...))

	logs := map[string][]byte{
		"nothing left":         {},
		"swapped":              slices.Concat(frames[0], frames[2], frames[1], frames[3]),
		"last two swapped":     slices.Concat(frames[0], frames[1], frames[3], frames[2]),
		"one missing":          slices.Concat(frames[0], frames[1], frames[3]),
		"two missing":          slices.Concat(frames[0], frames[3]),
		"start missing":        slices.Concat(frames[1:]...),
		"one twice":            slices.Concat(frames[0], frames[1], frames[1]),
		"from another folder":  slices.Concat(frames[0], foreign[1], frames[2], frames[3]),
		"everything foreign":   slices.Concat(foreign...),
		"a hole in the middle": slices.Concat(frames[0], frames[1], make([]byte, len(frames[2])), frames[3]),
	}
	whole := slices.Concat(frames...)
	for at := range len(whole) - len(frames[3]) {
		flipped := slices.Clone(whole)
		flipped[at] ^= 0x10
		logs[fmt.Sprintf("byte %d flipped", at)] = flipped
	}
	for name, data := range logs {
		writeLog(t, folder, data)
		_, err := readAgain(t, root, "")
		require.ErrorIs(t, err, ErrDamaged, name)
	}

	t.Run("in a log of version 1", func(t *testing.T) {
		start, err := json.Marshal(testStart())
		require.NoError(t, err)
		payloads := [][]byte{start}
		for _, change := range changes {
			payload, err := json.Marshal(change)
			require.NoError(t, err)
			payloads = append(payloads, bytes.Replace(payload, []byte(`{"record":{"v":5`), []byte(`{"record":{"v":1`), 1))
		}
		root := t.TempDir()
		folder := leaveBehind(t, root, "", changes...)
		sealLog(t, folder, payloads)
		got, err := readAgain(t, root, "")
		require.NoError(t, err)
		require.Equal(t, changes, got.Entries)
		frames := framesOf(t, folder)
		for at := range frameHeader {
			whole := slices.Concat(frames...)
			whole[len(frames[0])+len(frames[1])+at] ^= 0x10
			writeLog(t, folder, whole)
			_, err := readAgain(t, root, "")
			require.ErrorIs(t, err, ErrDamaged, "byte %d of a length flipped", at)
		}
	})
	t.Run("with a password", func(t *testing.T) {
		root := t.TempDir()
		folder := leaveBehind(t, root, "secret", changes...)
		data := slices.Concat(framesOf(t, folder)...)
		data[30] ^= 1
		writeLog(t, folder, data)
		_, err := readAgain(t, root, "secret")
		require.ErrorIs(t, err, ErrDamaged, "the password is right")
		_, err = readAgain(t, root, "wrong")
		require.ErrorIs(t, err, ErrPassword)
		writeLog(t, folder, nil)
		_, err = readAgain(t, root, "secret")
		require.ErrorIs(t, err, ErrDamaged)
		require.NotErrorIs(t, err, ErrPassword)
	})
}

// Without a password anybody can seal a frame, so its content can't be trusted either.
func TestHostileFolders(t *testing.T) {
	valid := func(content any) []byte {
		payload, err := json.Marshal(content)
		require.NoError(t, err)
		return payload
	}
	begin := testStart()
	badStart := func(change func(s *Start)) []byte {
		s := begin
		change(&s)
		return valid(s)
	}
	for name, payloads := range map[string][][]byte{
		"start of another kind":       {[]byte(`[]`)},
		"start with an unknown field": {[]byte(`{"path":"","pages":["p1"],"x":1}`)},
		"start without pages":         {badStart(func(s *Start) { s.Pages = nil })},
		"start with a relative path":  {badStart(func(s *Start) { s.Path = "../a.pdf" })},
		"page id of a wrong kind":     {badStart(func(s *Start) { s.Pages = []string{"a1"} })},
		"page id too large":           {badStart(func(s *Start) { s.Pages = []string{"p9223372036854775808"} })},
		"page id overflows":           {badStart(func(s *Start) { s.Pages = []string{"p9999999999999999999"} })},
		"page id twice":               {badStart(func(s *Start) { s.Pages = []string{"p1", "p1"} })},
		"entry cut off":               {valid(begin), []byte(`{"record":{"v":1`)},
		"entry with unknown field":    {valid(begin), []byte(`{"record":{"v":1,"action":"undo"},"x":1}`)},
		"record with unknown field":   {valid(begin), []byte(`{"record":{"v":1,"action":"undo","x":1}}`)},
		"operation unknown":           {valid(begin), []byte(`{"record":{"v":1,"action":"apply","type":"rm","op":{}}}`)},
		"saved without a file":        {valid(begin), []byte(`{"record":{"v":1,"action":"saved"}}`)},
		"saved to a relative path":    {valid(begin), []byte(`{"record":{"v":1,"action":"saved"},"saved":{"path":"a","identity":""}}`)},
		"source outside":              {valid(begin), valid(insertion("../x", "p9"))},
		"source is the base":          {valid(begin), valid(insertion("s1", "p9"))},
		"source twice":                {valid(begin), valid(insertion("s2", "p9")), valid(insertion("s2", "p10"))},
		"inserted page known already": {valid(begin), valid(insertion("s2", "p7"))},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			sealLog(t, leaveBehind(t, root, ""), payloads)
			_, err := readAgain(t, root, "")
			require.ErrorIs(t, err, ErrDamaged)
			require.NotContains(t, err.Error(), secretFile)
		})
	}

	t.Run("too many frames", func(t *testing.T) {
		root := t.TempDir()
		payloads := [][]byte{valid(begin)}
		for range maxFrames {
			payloads = append(payloads, valid(undo()))
		}
		sealLog(t, leaveBehind(t, root, ""), payloads)
		_, err := readAgain(t, root, "")
		require.ErrorIs(t, err, ErrDamaged)
	})

	for name, damage := range map[string]func(t *testing.T, folder string){
		"huge length": func(t *testing.T, folder string) {
			length := binary.BigEndian.AppendUint32(nil, 1<<32-1)
			writeLog(t, folder, slices.Concat(length, slices.Concat(framesOf(t, folder)...)))
		},
		"huge log": func(t *testing.T, folder string) {
			require.NoError(t, os.Truncate(filepath.Join(folder, logFile), maxLog+1))
		},
		"log is a link": func(t *testing.T, folder string) {
			require.NoError(t, os.Rename(filepath.Join(folder, logFile), filepath.Join(folder, "x")))
			require.NoError(t, os.Symlink("x", filepath.Join(folder, logFile)))
		},
		"log is a pipe": func(t *testing.T, folder string) {
			require.NoError(t, os.Remove(filepath.Join(folder, logFile)))
			require.NoError(t, unix.Mkfifo(filepath.Join(folder, logFile), 0o600))
		},
		"no log":       func(t *testing.T, folder string) { require.NoError(t, os.Remove(filepath.Join(folder, logFile))) },
		"no about":     func(t *testing.T, folder string) { require.NoError(t, os.Remove(filepath.Join(folder, aboutFile))) },
		"about broken": func(t *testing.T, folder string) { writeAbout(t, folder, `{"format":1,"path":`) },
		"about huge":   func(t *testing.T, folder string) { writeAbout(t, folder, strings.Repeat(" ", maxAbout+1)) },
		"short salt":   func(t *testing.T, folder string) { writeAbout(t, folder, `{"format":1,"path":"/a","salt":"AAAA"}`) },
		"about with a relative path": func(t *testing.T, folder string) {
			writeAbout(t, folder, `{"format":1,"path":"../a","salt":""}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			damage(t, leaveBehind(t, root, "", title("a")))
			// What is huge is refused unread, and a pipe isn't waited for: that would never end.
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := readAgain(t, root, "")
			runtime.ReadMemStats(&after)
			require.ErrorIs(t, err, ErrDamaged)
			require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(maxLog/4))
		})
	}

	t.Run("format of a newer version", func(t *testing.T) {
		root := t.TempDir()
		writeAbout(t, leaveBehind(t, root, ""), `{"format":2,"path":"/home/me/a.pdf","cipher":"new"}`)
		folder := claimOne(t, root)
		require.Equal(t, "/home/me/a.pdf", folder.Path)
		_, err := folder.Read("")
		require.ErrorIs(t, err, ErrFormat)
	})
}

func sealLog(t *testing.T, folder string, payloads [][]byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(folder, aboutFile))
	require.NoError(t, err)
	var a about
	require.NoError(t, json.Unmarshal(raw, &a))
	k, err := newKey("", a.Salt)
	require.NoError(t, err)
	var data []byte
	for i, payload := range payloads {
		data = append(data, k.seal(payload, place(logFile, i))...)
	}
	writeLog(t, folder, data)
}

func writeAbout(t *testing.T, folder, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(folder, aboutFile), []byte(content), 0o600))
}

func TestSourcesAreCheckedBeforeTheyAreRead(t *testing.T) {
	root := t.TempDir()
	folder := leaveBehind(t, root, "secret", insertion("s2", "p9"), insertion("s3", "p10"))
	two, three := filepath.Join(folder, "s2.pdf"), filepath.Join(folder, "s3.pdf")
	require.NoError(t, os.WriteFile(filepath.Join(root, "x.pdf"), nil, 0o600))

	claimed := claimOne(t, root)
	_, err := claimed.Source("s2")
	require.ErrorIs(t, err, ErrPassword)
	_, err = claimed.Read("secret")
	require.NoError(t, err)
	for _, id := range []string{"../x", "", "s", "s0", "s2.pdf", "log", "s4", "s1/../s2"} {
		_, err := claimed.Source(id)
		require.ErrorIs(t, err, ErrDamaged, id)
	}
	sealed, err := os.ReadFile(three)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(two, sealed, 0o600))
	_, err = claimed.Source("s2")
	require.ErrorIs(t, err, ErrDamaged, "the file of another source")
	require.NoError(t, os.Truncate(three, int64(len(sealed)-1)))
	_, err = claimed.Source("s3")
	require.ErrorIs(t, err, ErrDamaged)
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(`{"path":"","identity":"","pages":["p1"],"meta":{"Title":"a"},"source":{"size":1,"sha256":""}}`), []byte(`{"record":{"v":1,"action":"undo"}}`), []byte{0, 0, 0, 40})
	f.Add([]byte(`{"pages":["p1"]}`), []byte(`{"record":{"v":1,"action":"saved","rev":1},"saved":{"path":"/a","identity":""}}`), []byte{})
	k, err := newKey("", make([]byte, saltSize))
	require.NoError(f, err)
	f.Fuzz(func(t *testing.T, start, entry, tail []byte) {
		data := slices.Concat(k.seal(start, place(logFile, 0)), k.seal(entry, place(logFile, 1)), tail)
		content, log, err := k.readLog(data)
		if err != nil {
			require.ErrorIs(t, err, ErrDamaged)
			return
		}
		require.Len(t, content.Entries, log.frames-1)
		require.LessOrEqual(t, log.end, int64(len(data)))
		records := make([]doc.Record, len(content.Entries))
		for i := range content.Entries {
			records[i] = content.Entries[i].Record
		}
		state, err := doc.NewState(baseSource, make([]doc.Box, len(content.Start.Pages)), content.Start.Meta, content.Start.Pages)
		require.NoError(t, err)
		_, _ = doc.Replay(t.Context(), state, records)
	})
}
