//go:build !windows && !oxyfake

package desktop

import "errors"

// ErrUnavailable: Fernsteuerung gibt es auf dieser Plattform noch nicht (Linux/X11 folgt in Phase 3).
var ErrUnavailable = errors.New("Fernsteuerung auf dieser Plattform noch nicht verfügbar")

func New() (Desktop, error) { return nil, ErrUnavailable }
