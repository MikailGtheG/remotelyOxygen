package remote

import (
	"image"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// zwei Monitore: 1920×1080 links, 1280×1024 rechts (versetzt nach unten)
type dualDesk struct {
	modeDesk
	moves [][2]int
}

func (d *dualDesk) Screens() (int, int, int, int) { return 3200, 1080, 1920, 1080 }
func (d *dualDesk) MouseMove(x, y int)            { d.moves = append(d.moves, [2]int{x, y}) }
func (d *dualDesk) Monitors() []desktop.Monitor {
	return []desktop.Monitor{{Name: "A", W: 1920, H: 1080, Primary: true}, {Name: "B", X: 1920, Y: 56, W: 1280, H: 1024, Virtual: true}}
}

func TestViewCropAndInput(t *testing.T) {
	d := &dualDesk{}
	rm := New(d)
	if v := rm.viewOf(-1); !v.whole() {
		t.Fatal("-1 muss den ganzen Desktop zeigen")
	}
	if v := rm.viewOf(7); !v.whole() {
		t.Fatal("unbekannter Monitor muss auf den ganzen Desktop zurückfallen")
	}
	v := rm.viewOf(1)
	if v.r != image.Rect(1920, 56, 3200, 1080) {
		t.Fatalf("Ausschnitt %v", v.r)
	}
	img := image.NewRGBA(image.Rect(0, 0, 3200, 1080))
	if c := v.crop(img); c.Bounds() != v.r {
		t.Fatalf("crop %v", c.Bounds())
	}
	// Mausbewegung im halb so großen Bild auf Monitor B
	rm.move(inputMsg{X: 320, Y: 256, Iw: 640, Ih: 512}, v)
	if got := d.moves[len(d.moves)-1]; got != [2]int{1920 + 640, 56 + 512} {
		t.Fatalf("Maus %v", got)
	}
	// Markierung: Hin- und Rückweg bleibt (bis auf Rundung) gleich, Monitor-Mitte liegt rechts im Gesamtbild
	fx, fy := v.toFull(5000, 5000)
	if fx < 7900 || fx > 8100 || fy < 5100 || fy > 5400 {
		t.Fatalf("toFull %d,%d", fx, fy)
	}
	bx, by := v.toView(fx, fy)
	if bx < 4980 || bx > 5020 || by < 4980 || by > 5020 {
		t.Fatalf("toView %d,%d", bx, by)
	}
	a := v.annotation(Annotation{Tool: "pen", Pts: [][2]int{{0, 0}, {10000, 10000}}})
	if a.Pts[0][0] < 5990 || a.Pts[1][0] != 9999 && a.Pts[1][0] != 10000 {
		t.Fatalf("Strich %v", a.Pts)
	}
}
