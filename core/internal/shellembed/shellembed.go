package shellembed

import "github.com/duxlabs-dev/dux-go/shellapp/shellfs"

var UI = shellfs.Embedded{FS: distFS, Root: "dist", Entry: "shell.qml"}
