package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"sync"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/filelock"
)

// The window ignores a larger file as well.
const maxFile = 4 << 20

// The file is read anew each time, because every window is a process of its own that may write it.
type Store struct {
	AuthorDefault string

	mu sync.Mutex
	// what the file held when it could last be read
	last map[string]json.RawMessage
}

type InvalidError struct {
	Setting string
	reason  string
}

func (e *InvalidError) Error() string { return e.Setting + " " + e.reason }
func (e *InvalidError) Code() string  { return "INVALID" }

func New() *Store {
	name := ""
	if account, err := user.Current(); err == nil {
		name = account.Name
	}
	return &Store{AuthorDefault: clean(name)}
}

func file() string { return filepath.Join(paths.XDGConfigHome(), appname.Name, "config.json") }

// Keys this version doesn't know are kept.
func load() (map[string]json.RawMessage, error) {
	data, err := content()
	var values map[string]json.RawMessage
	if err == nil && data != nil {
		err = json.Unmarshal(data, &values)
	}
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	if values == nil {
		values = map[string]json.RawMessage{}
	}
	return values, nil
}

func content() ([]byte, error) {
	info, err := os.Stat(file())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a file", file())
	case info.Size() > maxFile:
		return nil, fmt.Errorf("%s is too large", file())
	}
	return os.ReadFile(file())
}

func (s *Store) fallback(name string) any {
	if name == "author" {
		return s.AuthorDefault
	}
	return keys[name].fallback
}

// While the file is damaged the last values stay, as in the window. Reading under the lock keeps an older read from
// replacing a newer one.
func (s *Store) current() map[string]json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	values, err := load()
	if err != nil {
		log.Warnf("%v", err)
		return s.last
	}
	s.last = values
	return values
}

// All has every setting, with the default for one that isn't stored or can't be used.
func (s *Store) All() map[string]any {
	values := s.current()
	all := make(map[string]any, len(keys))
	for name, key := range keys {
		all[name] = s.fallback(name)
		var stored any
		if json.Unmarshal(values[name], &stored) != nil {
			continue
		}
		if value, ok := key.read(stored); ok {
			all[name] = value
		}
	}
	return all
}

func (s *Store) Author() string { return s.All()["author"].(string) }

func (s *Store) OpenIn() string { return s.All()["openIn"].(string) }

// Set stores all of the change or nothing. A default is not stored, so the name follows the account.
func (s *Store) Set(change map[string]any) error {
	checked := make(map[string]any, len(change))
	for name, value := range change {
		key, known := keys[name]
		if !known {
			return &InvalidError{name, "is not a setting"}
		}
		read, ok := key.read(value)
		if !ok {
			return &InvalidError{name, "takes " + key.takes}
		}
		checked[name] = read
	}
	return filelock.Do("config", filelock.Patience, func() error {
		// Writing would lose what a damaged file still holds.
		values, err := load()
		if err != nil {
			return err
		}
		for name, value := range checked {
			delete(values, name)
			if value != s.fallback(name) {
				values[name], _ = json.Marshal(value)
			}
		}
		return save(values)
	})
}

func save(values map[string]json.RawMessage) error {
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file()), 0o700); err != nil {
		return err
	}
	_, err = atomicfile.Save(file(), append(data, '\n'), atomicfile.Options{Mode: 0o600})
	return err
}
