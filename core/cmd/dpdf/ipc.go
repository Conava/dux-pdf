package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/Conava/dux-pdf/core/internal/backend"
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

Method names and param keys complete with the shell (see '` + appID + ` completion').`,
	Args:                  cobra.MinimumNArgs(1),
	ValidArgsFunction:     backend.Methods.Complete,
	DisableFlagsInUseLine: true,
	RunE: func(_ *cobra.Command, args []string) error {
		method, _ := backend.Methods.Find(args[0])
		params, err := method.ParseJSONParams(args[1:])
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
