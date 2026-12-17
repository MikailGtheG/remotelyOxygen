//go:build !windows

package files

// Roots: unter Linux gibt es genau eine Wurzel.
func Roots() []Entry { return []Entry{{Name: "/", Path: "/", Dir: true}} }
