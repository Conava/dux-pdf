//go:build patient

package windows

import "time"

// Tests build the app with this tag, so that a slow machine is never taken for a window that hangs.
func init() { Patience = func(string) time.Duration { return time.Hour } }
