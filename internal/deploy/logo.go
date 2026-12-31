package deploy

import _ "embed"

//go:embed mediaflow.png
var trayLogo []byte

// LogoPNG returns the shared, read-only tray and browser icon.
func LogoPNG() []byte { return trayLogo }
