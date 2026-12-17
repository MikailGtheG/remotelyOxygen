//go:build !linux && !windows

package term

import "errors"

func Shells() []Shell { return nil }

func Start(Shell, int, int) (PTY, error) {
	return nil, errors.New("Terminal auf dieser Plattform nicht verfügbar")
}
