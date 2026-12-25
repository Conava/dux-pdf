package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/backend"
	"github.com/Conava/dux-pdf/core/internal/filelock"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

const (
	startLimit = 15 * time.Second
	endLimit   = 15 * time.Second
	pollPeriod = 20 * time.Millisecond
)

// A launch before this one may be starting a window.
var launchPatience = startLimit + 2*windows.AnswerLimit

var start = func() error {
	if err := shellApp.ResolveConfig(nil, nil); err != nil {
		return err
	}
	return shellApp.RunDaemon(false)
}

func refusal(answer *ipc.Response[any]) error {
	if answer.Error != "" {
		return errors.New(answer.Error)
	}
	if answer.Result == nil {
		return nil
	}
	if result, _ := (*answer.Result).(map[string]any); result["ok"] == false {
		return fmt.Errorf("%v", result["message"])
	}
	return nil
}

func accepts(socket, method string, params map[string]any) bool {
	taken := make(chan bool, 1)
	go func() {
		answer, err := windows.Call(socket, method, params)
		taken <- err == nil && refusal(answer) == nil
	}()
	select {
	case ok := <-taken:
		return ok
	case <-time.After(windows.AnswerLimit):
		return false
	}
}

func deliver(method string, params map[string]any, silent []string) bool {
	return slices.ContainsFunc(windows.Sockets(), func(socket string) bool {
		return !slices.Contains(silent, socket) && accepts(socket, method, params)
	})
}

// One launch waits for the other, because a file manager may start a process for each file. When that takes too long,
// a window too many is better than a file that never opens.
func reach(method string, params map[string]any, silent []string) error {
	launch := func() error {
		if deliver(method, params, silent) {
			return nil
		}
		if err := start(); err != nil {
			return err
		}
		for deadline := time.Now().Add(startLimit); time.Now().Before(deadline); time.Sleep(pollPeriod) {
			if deliver(method, params, silent) {
				return nil
			}
		}
		return errors.New("timed out waiting for " + appID + " to start, `" + appID + " run` shows why")
	}
	err := filelock.Do("launch", launchPatience, launch)
	if errors.Is(err, filelock.ErrUnavailable) {
		log.Warnf("%v", err)
		return launch()
	}
	return err
}

func startWith(params map[string]any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if err := os.Setenv(backend.OpenEnv, string(raw)); err != nil {
		return err
	}
	return start()
}

func closeWindows() error {
	closing := shellApp.PIDs()
	for _, socket := range windows.Sockets() {
		log.Infof("waiting for a window of %s to close, `%s kill --force` ends it at once", appID, appID)
		answer, err := windows.Call(socket, "ui.quit", nil)
		if err != nil {
			continue
		}
		if err := refusal(answer); err != nil {
			return err
		}
	}
	runs := func(pid int) bool { return slices.Contains(shellApp.PIDs(), pid) }
	for deadline := time.Now().Add(endLimit); slices.ContainsFunc(closing, runs); time.Sleep(pollPeriod) {
		if time.Now().After(deadline) {
			return fmt.Errorf("a process of %s is still running, `%s kill --force` ends it", appID, appID)
		}
	}
	return nil
}
