//go:build !windows

package parser

// Drive letters and mapped Windows shares do not exist on other hosts.
func checkDrive(string) error { return nil }
