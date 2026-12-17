// Package remotelyoxygen bettet die Weboberfläche in das Binary ein.
package remotelyoxygen

import "embed"

//go:embed web
var WebFS embed.FS
