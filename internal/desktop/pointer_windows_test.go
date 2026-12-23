//go:build windows && (amd64 || arm64)

package desktop

import "testing"

// Pfeil (deckend) und Textcursor (kehrt den Hintergrund um) sind die beiden Arten, die Windows ständig zeigt.
func TestReadShapeSystemCursors(t *testing.T) {
	load := user32.NewProc("LoadCursorW")
	for name, id := range map[string]uintptr{"Pfeil": 32512, "Textcursor": 32513, "Hand": 32649} {
		h, _, err := load.Call(0, id)
		if h == 0 {
			t.Fatalf("%s: %v", name, err)
		}
		s := readShape(h)
		if s == nil {
			t.Fatalf("%s: keine Form", name)
		}
		solid, clear := 0, 0
		for i := 3; i < len(s.Img.Pix); i += 4 {
			switch s.Img.Pix[i] {
			case 0:
				clear++
			case 255:
				solid++
			}
		}
		if solid == 0 || clear == 0 {
			t.Errorf("%s: %d deckende, %d durchsichtige Bildpunkte", name, solid, clear)
		}
		if again := readShape(h); again == nil || again.ID != s.ID {
			t.Errorf("%s: gleiche Form, andere ID", name)
		}
	}
}
