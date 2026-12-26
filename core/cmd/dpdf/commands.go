package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   appID + " [file...]",
	Short: "PDF viewer and editor",
	Long: `Without arguments ` + appID + ` shows the window used last and starts the app first when it is not running.
Files open as tabs in the window used last, or each in a window of its own, as chosen in the settings. A file URI is
accepted in place of a path.

A file named like a command (completion, help, ipc, kill, qs, restart, run, version) needs a path: ` + appID + ` ./run`,
	Args:          cobra.ArbitraryArgs,
	SilenceErrors: true,
	SilenceUsage:  true,
	RunE: func(_ *cobra.Command, args []string) error {
		return openFiles(args)
	},
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Show version information",
	Run: func(*cobra.Command, []string) {
		fmt.Printf("%s %s (commit %s, built %s)\n", appID, Version, Commit, BuildTime)
	},
}

var killForce bool

// dux-go's own kill, restart and restart-detached end every window without a question.
var killCmd = &cobra.Command{
	Use:   "kill",
	Short: "Close every window, each asks about unsaved changes",
	Args:  cobra.NoArgs,
	RunE: func(*cobra.Command, []string) error {
		if killForce {
			shellApp.Kill()
			return nil
		}
		return closeWindows()
	},
}

var restartCmd = &cobra.Command{
	Use:     "restart",
	Short:   "Close every window, each asks about unsaved changes, and start again",
	Args:    cobra.NoArgs,
	PreRunE: shellApp.ResolveConfig,
	RunE: func(*cobra.Command, []string) error {
		if err := closeWindows(); err != nil {
			return err
		}
		return start()
	},
}

func init() {
	rootCmd.PersistentFlags().StringVarP(shellApp.CustomConfigVar(), "config", "c", "", "Path to a UI config dir (containing shell.qml) to use instead of the embedded UI (env: "+envPrefix+"_SHELL_DIR)")

	rootCmd.Flags().BoolVar(&openFlags.newDocument, "new", false, "Start a new document")

	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(ipcCmd)
	for _, cmd := range shellApp.Commands() {
		switch cmd.Name() {
		case "kill":
			cmd = killCmd
		case "restart":
			cmd = restartCmd
		case "restart-detached": // dux-go runs it on SIGUSR1
			cmd.RunE = restartCmd.RunE
		}
		rootCmd.AddCommand(cmd)
	}
	killCmd.Flags().BoolVar(&killForce, "force", false, "End every process at once, unsaved changes come back at the next start")
}
