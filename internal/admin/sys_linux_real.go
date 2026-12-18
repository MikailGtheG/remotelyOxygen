//go:build linux && !oxyfake

package admin

func New() System { return linuxSys{} }
