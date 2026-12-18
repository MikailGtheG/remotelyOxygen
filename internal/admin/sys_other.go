//go:build !windows && !linux

package admin

func New() System { return noSys{} }
