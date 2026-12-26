// Package web bundles the offline console with the Windows executable.
package web

import "embed"

//go:embed index.html login.html *.css *.js *.LICENSE
var Assets embed.FS
