//go:build !windows || !(amd64 || arm64)

package vdisplay

// Ohne Windows gibt es keinen virtuellen Monitor.

func Query() State             { return State{} }
func SetEnabled(on bool) error { return ErrNotInstalled }
func Install(inf string) error { return ErrNotInstalled }
func Remove() error            { return nil }
