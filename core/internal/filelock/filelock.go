package filelock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/duxlabs-dev/dux-go/paths"
)

// Patience is how long the usual caller waits for another. Only tests change it.
var Patience = 5 * time.Second

const retryPeriod = 5 * time.Millisecond

// ErrUnavailable means that nothing was done.
var ErrUnavailable = errors.New("no lock")

// ErrBusy comes joined with ErrUnavailable.
var ErrBusy = errors.New("another process keeps it")

// The lock also holds within this process.
func Do(name string, patience time.Duration, do func() error) error {
	lock, err := take(name, patience)
	if err != nil {
		return fmt.Errorf("%w %s: %w", ErrUnavailable, name, err)
	}
	// The system drops it with the file, also when the process dies.
	defer lock.Close()
	return do()
}

// Without a runtime folder the sockets are in the temporary folder, which all users share, so the name has the user
// in it.
func Path(name string) string {
	return filepath.Join(paths.New(appname.Name).SocketDir(), fmt.Sprintf("%s.%d.%s.lock", appname.Name, os.Getuid(), name))
}

// Hold doesn't wait: another holder gives ErrBusy. The lock lasts until the file is closed or the process ends.
func Hold(path string) (*os.File, error) { return hold(path, 0) }

func take(name string, patience time.Duration) (*os.File, error) {
	path := Path(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return hold(path, patience)
}

func hold(path string, patience time.Duration) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(patience); ; time.Sleep(retryPeriod) {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return file, nil
		case !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR):
			file.Close()
			return nil, err
		case !time.Now().Before(deadline):
			file.Close()
			return nil, ErrBusy
		}
	}
}
