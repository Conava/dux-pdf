package qtruntimeembed

import (
	"github.com/duxlabs-dev/dux-go/qtruntime"

	"github.com/Conava/dux-pdf/core/internal/appname"
)

var Locator = qtruntime.Embedded(libFS, "lib", appname.Name)
