package remote

import (
	"image"
	"image/color"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

type testLayout struct {
	desktop.Desktop
	rects []image.Rectangle
}

func (d testLayout) Displays() []image.Rectangle   { return d.rects }
func (d testLayout) Screens() (int, int, int, int) { return 12, 6, 8, 6 }

func TestDisplays(t *testing.T) {
	d := testLayout{rects: []image.Rectangle{image.Rect(-4, 1, 0, 5), image.Rect(0, 0, 8, 6)}}
	rm := New(d)
	ms := rm.Monitors()
	if len(ms) != 2 || !ms[0].Primary || ms[0].X != 4 || ms[1].Y != 1 {
		t.Fatalf("Anordnung: %+v", ms)
	}
	if _, ok := rm.Select("unbekannt"); ok {
		t.Fatal("Unbekannter Bildschirm akzeptiert")
	}
	if x, y := ms[0].point(3, 2, 4, 3); x != 11 || y != 5 {
		t.Fatalf("Skalierung: %d,%d", x, y)
	}
	if x, y := ms[1].point(-1, 99, 2, 2); x != 0 || y != 4 {
		t.Fatalf("Begrenzung: %d,%d", x, y)
	}
	img := image.NewRGBA(image.Rect(0, 0, 12, 6))
	img.SetRGBA(4, 0, color.RGBA{R: 10, A: 255})
	crop := ms[0].crop(img)
	if crop.Bounds().Dx() != 8 || crop.RGBAAt(0, 0).R != 10 || len(crop.Pix) != 8*6*4 {
		t.Fatal("Falscher Bildausschnitt")
	}
	if ms[0].crop(image.NewRGBA(image.Rect(0, 0, 2, 2))) != nil {
		t.Fatal("Geänderte Geometrie nicht erkannt")
	}
}
