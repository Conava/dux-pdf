package recovery

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// Read gives ErrPassword, ErrDamaged or ErrFormat, or an error of the disk. Its errors name nothing from the sealed
// part, so they can be logged. A folder that isn't locked needs no password and ignores one.
func (f *Folder) Read(password string) (Content, error) {
	if f.broken != nil {
		return Content{}, f.broken
	}
	if !f.Locked {
		password = ""
	} else if password == "" {
		return Content{}, ErrPassword
	}
	k, err := newKey(password, f.about.Salt)
	if err != nil {
		return Content{}, err
	}
	data, err := f.read(logFile, maxLog)
	if err != nil {
		return Content{}, missing(err)
	}
	content, log, err := k.readLog(data)
	if err != nil {
		if f.Locked && errors.Is(err, errNothing) && frameSize(data) > 0 {
			err = ErrPassword
		}
		return Content{}, err
	}
	f.key, f.log = k, log
	content.Draft, content.DraftLost, err = f.readDraft()
	return content, err
}

// missing is for files that every folder has.
func missing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrDamaged
	}
	return err
}

// errNothing says that the key opens nothing in the log.
var errNothing = fmt.Errorf("%w: no entry can be read", ErrDamaged)

func (k *key) readLog(data []byte) (content Content, log extent, err error) {
	check := checker{}
	for ; len(data) > 0; log.frames++ {
		if log.frames == maxFrames {
			return content, log, fmt.Errorf("%w: too many entries", ErrDamaged)
		}
		payload, size, ok := k.open(data, place(logFile, log.frames))
		if !ok {
			if !k.torn(data, log.frames) {
				return content, log, fmt.Errorf("%w: entry %d", ErrDamaged, log.frames)
			}
			break
		}
		if !log.count(payload) {
			return content, log, fmt.Errorf("%w: entry %d holds too much", ErrDamaged, log.frames)
		}
		if log.frames == 0 {
			ok = decode(payload, &content.Start) && check.start(content.Start)
		} else {
			var entry Entry
			ok = decode(payload, &entry) && check.entry(entry)
			content.Entries = append(content.Entries, entry)
		}
		if !ok {
			return content, log, fmt.Errorf("%w: content of entry %d", ErrDamaged, log.frames)
		}
		data = data[size:]
		log.end += int64(size)
	}
	if log.frames == 0 {
		return content, log, errNothing
	}
	return content, log, nil
}

func decode(payload []byte, into any) bool {
	return json.Unmarshal(payload, into, json.RejectUnknownMembers(true)) == nil
}

// checker finds ids that are malformed or used twice.
type checker map[string]bool

func (c checker) start(s Start) bool {
	c[baseSource] = true
	return (s.Path == "" || filepath.IsAbs(string(s.Path))) && len(s.Pages) > 0 && c.pages(s.Pages)
}

func (c checker) entry(e Entry) bool {
	if (e.Record.Action == doc.ActionSaved) != (e.Saved != nil) || e.Saved != nil && !filepath.IsAbs(string(e.Saved.Path)) {
		return false
	}
	insert, ok := e.Record.Op.(*doc.PagesInsert)
	if !ok {
		return true
	}
	pages := make([]string, len(insert.Pages))
	for i, page := range insert.Pages {
		pages[i] = page.ID
	}
	if insert.Origin.Kind == doc.KindPages {
		// Copies take files that came with earlier entries.
		known := func(page doc.InsertedPage) bool { return sourceID.MatchString(page.Source) && c[page.Source] }
		return insert.Source == "" && !slices.ContainsFunc(insert.Pages, func(p doc.InsertedPage) bool { return !known(p) }) &&
			c.copies(pages)
	}
	return sourceID.MatchString(insert.Source) && c.isNew(insert.Source) && c.pages(pages)
}

func (c checker) pages(ids []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool { return !isPageID(id) || !c.isNew(id) })
}

// A page that was cut comes back with its id.
func (c checker) copies(ids []string) bool {
	for _, id := range ids {
		if !isPageID(id) {
			return false
		}
		c[id] = true
	}
	return true
}

func (c checker) isNew(id string) bool {
	known := c[id]
	c[id] = true
	return !known
}

func (f *Folder) readDraft() (draft *Draft, lost bool, err error) {
	data, err := f.read(draftFile, maxDraft)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case errors.Is(err, ErrDamaged):
		return nil, true, nil
	case err != nil:
		return nil, false, err
	}
	payload, size, ok := f.key.open(data, draftFile)
	draft = &Draft{}
	if !ok || size != len(data) || !new(extent).count(payload) || !decode(payload, draft) || len(draft.Ops) == 0 || len(draft.Ops) > maxDraftOps {
		return nil, true, nil
	}
	return draft, false, nil
}

// Source needs Read first, except for s1, the opened file. The caller compares size and hash with those in Content and
// closes the reader if it is an *os.File.
func (f *Folder) Source(id string) (Source, error) {
	if !sourceID.MatchString(id) {
		return Source{}, ErrDamaged
	}
	sealed := f.Locked && id != baseSource
	if sealed && f.key == nil {
		return Source{}, ErrPassword
	}
	file, size, err := f.open(id+".pdf", maxSource)
	if err != nil {
		return Source{}, missing(err)
	}
	switch {
	case !sealed && size > maxInMemory:
		return Source{file, size}, nil
	case sealed && size > maxInMemory+maxInMemory/chunk*frameOverhead:
		file.Close()
		return Source{}, ErrDamaged
	}
	defer file.Close()
	data := make([]byte, size)
	if _, err := io.ReadFull(file, data); err != nil {
		return Source{}, err
	}
	if sealed {
		if data, err = f.key.unseal(data, id); err != nil {
			return Source{}, err
		}
	}
	return Source{bytes.NewReader(data), int64(len(data))}, nil
}

func (k *key) unseal(data []byte, id string) ([]byte, error) {
	plain := make([]byte, 0, len(data))
	for number := 0; len(data) > 0; number++ {
		payload, size, ok := k.open(data, place(id, number))
		if !ok {
			return nil, fmt.Errorf("%w: a file that was inserted", ErrDamaged)
		}
		plain, data = append(plain, payload...), data[size:]
	}
	return plain, nil
}
