package main

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/Conava/dux-pdf/core/internal/backend"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/windows"
)

var ipcCmd = &cobra.Command{
	Use:   "ipc <method> [key=value...]",
	Short: "Send an IPC request to the running " + appID,
	Long: `Send an IPC request to the running ` + appID + ` and print the result as JSON. Of several windows it is the one
used last, or the one whose socket is in ` + envPrefix + `_SOCKET.

  ` + appID + ` ipc ui.open paths=/home/me/a.pdf paths=/home/me/b.pdf
  ` + appID + ` ipc describe

Params are key=value. Values that parse as JSON are sent typed, anything else as a string.
A key given twice is sent as a list, and so is a list param such as paths, even when given once.
A path that isn't valid UTF-8 is printed as a file:// address, and every path param takes one.

Method names and param keys complete with the shell (see '` + appID + ` completion').`,
	Args:                  cobra.MinimumNArgs(1),
	ValidArgsFunction:     backend.Methods.Complete,
	DisableFlagsInUseLine: true,
	RunE: func(_ *cobra.Command, args []string) error {
		method, _ := backend.Methods.Find(args[0])
		texts, err := paramTexts(args[1:])
		if err != nil {
			return err
		}
		params, err := method.ParseJSONParams(texts)
		if err != nil {
			return err
		}
		socket, err := runningSocket()
		if err != nil {
			return err
		}
		answer, err := windows.Call(socket, args[0], params)
		if err != nil {
			return err
		}
		if answer.Error != "" {
			return fmt.Errorf("ipc error: %s", answer.Error)
		}
		out, err := json.MarshalIndent(answer.Result, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	},
}

// Anything else with an invalid byte is refused: a password that starts with a slash is no path.
var pathParams = []string{"path", "paths", "folder"}

// JSON would replace an invalid byte, and the path could then name another file.
func paramTexts(args []string) ([]string, error) {
	texts := make([]string, 0, len(args))
	for _, arg := range args {
		key, value, _ := strings.Cut(arg, "=")
		if !utf8.ValidString(value) && slices.Contains(pathParams, key) && filepath.IsAbs(value) {
			arg = key + "=" + pathname.Text(value)
		} else if !utf8.ValidString(value) || hasHalfPair(value) {
			return nil, fmt.Errorf("%q isn't valid UTF-8, a path can be written as file:///home/me/caf%%E9.pdf", key)
		}
		texts = append(texts, arg)
	}
	return texts, nil
}

// hasHalfPair finds a \udce9 without its other half, which is how Python writes an invalid byte. encoding/json would
// replace it.
func hasHalfPair(value string) bool {
	return json.Valid([]byte(value)) && !jsontext.Value(value).IsValid(jsontext.AllowDuplicateNames(true))
}

func runningSocket() (string, error) {
	if socket := os.Getenv(envPrefix + "_SOCKET"); socket != "" {
		return socket, nil
	}
	for _, socket := range windows.Sockets() {
		if accepts(socket, "ping", nil) {
			return socket, nil
		}
	}
	return "", errors.New(appID + " is not running")
}
