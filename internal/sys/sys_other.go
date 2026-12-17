//go:build !linux && !windows

package sys

import "errors"

func platformInfo(in *Info) { in.OS = "unbekannt" }

func List() ([]Proc, error) { return nil, errors.New("nicht unterstützt") }

func kill(int, bool) error { return errors.New("nicht unterstützt") }

func cpuTimes() (uint64, uint64, error)    { return 0, 0, errors.New("nicht unterstützt") }
func netCounters() (uint64, uint64, error) { return 0, 0, errors.New("nicht unterstützt") }
func Drives() ([]Drive, error)             { return nil, errors.New("nicht unterstützt") }
