package remote

import (
	"image"
	"testing"
	"time"
)

func TestSharedBoard(t *testing.T) {
	now := time.Now()
	b := new(board)
	for _, id := range []string{"a", "b"} {
		if !b.put(id, Annotation{Tool: "cursor", X: 5000, Y: 5000}, now) {
			t.Fatal("Zeiger fehlt")
		}
	}
	m, _ := b.snapshot("a", now)
	others, _ := b.snapshot("b", now)
	if len(m) != 1 || len(others) != 1 || m[0].owner != "b" || others[0].owner != "a" || m[0].ink == others[0].ink {
		t.Fatal("Eigener Zeiger oder doppelte Farbe")
	}
	if b.put("a", Annotation{Tool: "pen", X: -1}, now) || !b.put("a", Annotation{Tool: "pen", ToX: 10000, ToY: 10000}, now) || !b.put("a", Annotation{Tool: "laser"}, now) {
		t.Fatal("Markierung ungültig")
	}
	m, _ = b.snapshot("a", now.Add(4*time.Second))
	if len(m) != 1 || m[0].Tool != "pen" {
		t.Fatal("Ablaufzeiten")
	}
	src := image.NewRGBA(image.Rect(0, 0, 100, 100))
	dst := overlay(src, m)
	if dst.RGBAAt(99, 99).A == 0 || src.RGBAAt(99, 99).A != 0 {
		t.Fatal("Gemeinsames Original verändert oder Linie fehlt")
	}
	b.put("b", Annotation{Tool: "clear"}, now)
	if m, _ := b.snapshot("a", now); len(m) != 0 {
		t.Fatal("Zeichenfläche nicht leer")
	}
}
