package desktop

import (
	"context"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/godbus/dbus/v5"

	"github.com/Conava/dux-pdf/core/internal/pathname"
)

const (
	managerName  = "org.freedesktop.FileManager1"
	managerPath  = "/org/freedesktop/FileManager1"
	managerShows = managerName + ".ShowItems"
)

// showLimit has room for a file manager that has to start first. It is a variable for the tests.
var showLimit = 10 * time.Second

var errNoFileManager = &codedError{"NOAPP", "no file manager answers"}

// ShowFile opens the folder of a file with the file selected, or only the folder where no file manager is on the bus.
func ShowFile(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, showLimit)
	defer cancel()
	err := selectFile(ctx, path)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		// It may still get to it, and the folder would open twice.
		return errNoFileManager
	}
	log.Infof("no file manager selects a file: %v", err)
	return openFolder(ctx, filepath.Dir(path))
}

func selectFile(ctx context.Context, path string) error {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Object(managerName, managerPath).CallWithContext(ctx, managerShows, 0, []string{pathname.Address(path)}, "").Err
}

// Some desktops have xdg-open wait until the file manager is closed, which counts as success. It goes on after the app
// has ended.
func openFolder(ctx context.Context, folder string) error {
	cmd := exec.Command("xdg-open", folder)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		log.Warnf("open a folder: %v", err)
		return errNoFileManager
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			log.Warnf("xdg-open: %v", err)
			return errNoFileManager
		}
	case <-ctx.Done():
	}
	return nil
}
