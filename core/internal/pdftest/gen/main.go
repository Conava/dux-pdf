// Command gen writes the test PDFs into a directory.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Conava/dux-pdf/core/internal/pdftest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gen DIR")
		os.Exit(2)
	}
	if err := write(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, build := range pdftest.Fixtures() {
		if err := os.WriteFile(filepath.Join(dir, name), build(), 0o644); err != nil {
			return err
		}
	}
	return nil
}
