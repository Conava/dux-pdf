package pdftest

import (
	"os"
	"path/filepath"
)

// compileCacheVariable names a folder in which the tests of all packages keep the compiled PDFium, so that it is
// compiled once, not once per package.
const compileCacheVariable = "DPDF_TEST_COMPILED"

// CompileCache is that folder, or else own.
func CompileCache(own string) string {
	if shared, err := filepath.Abs(os.Getenv(compileCacheVariable)); err == nil && os.Getenv(compileCacheVariable) != "" {
		return shared
	}
	return own
}

// LinkCompiled gives an app whose XDG_CACHE_HOME is cacheHome the engine folder shared, unless the variable names
// another.
func LinkCompiled(cacheHome, shared string) error {
	shared = CompileCache(shared)
	app := filepath.Join(cacheHome, "dpdf")
	if err := os.MkdirAll(shared, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(app, 0o700); err != nil {
		return err
	}
	return os.Symlink(shared, filepath.Join(app, "engine"))
}
