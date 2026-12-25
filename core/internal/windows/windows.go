// Package windows reaches the app's windows, each a process of its own with a socket of its own.
package windows

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/Conava/dux-pdf/core/internal/appname"
)

const AnswerLimit = 2 * time.Second

// The window used last comes first.
func Sockets() []string {
	found, _ := filepath.Glob(filepath.Join(paths.New(appname.Name).SocketDir(), appname.Name+"-*.sock"))
	used := map[string]time.Time{}
	for _, socket := range found {
		if info, err := os.Stat(socket); err == nil {
			used[socket] = info.ModTime()
		}
	}
	slices.SortFunc(found, func(a, b string) int { return cmp.Or(used[b].Compare(used[a]), cmp.Compare(b, a)) })
	return found
}

// An error means that no answer came. A refusal is in the answer.
func Call(socket, method string, params map[string]any) (*ipc.Response[any], error) {
	client, err := ipc.Dial(socket)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return client.Call(ipc.Request{ID: 1, Method: method, Params: params})
}

// Reveal brings files to the front in the windows that have them, and returns those that none has. silent are the
// windows that didn't answer in time.
func Reveal(paths []string, sockets []string) (left, silent []string) {
	type answer struct {
		socket   string
		revealed []any
	}
	answers := make(chan answer, len(sockets))
	for _, socket := range sockets {
		go func() {
			a := answer{socket: socket}
			if response, err := Call(socket, "ui.reveal", map[string]any{"paths": paths}); err == nil && response.Result != nil {
				result, _ := (*response.Result).(map[string]any)
				a.revealed, _ = result["revealed"].([]any)
			}
			answers <- a
		}()
	}
	left, silent = slices.Clone(paths), slices.Clone(sockets)
	for late := time.After(AnswerLimit); len(silent) > 0; {
		select {
		case a := <-answers:
			silent = slices.DeleteFunc(silent, func(socket string) bool { return socket == a.socket })
			left = slices.DeleteFunc(left, func(path string) bool { return slices.Contains(a.revealed, any(path)) })
		case <-late:
			return left, silent
		}
	}
	return left, nil
}
