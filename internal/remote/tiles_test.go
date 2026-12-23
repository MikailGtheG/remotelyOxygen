package remote

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestChangedRects(t *testing.T) {
	prev, cur := image.NewRGBA(image.Rect(0, 0, 300, 200)), image.NewRGBA(image.Rect(0, 0, 300, 200))
	if r := changedRects(nil, cur); len(r) != 1 || r[0] != cur.Rect {
		t.Fatalf("erstes Bild: %v", r)
	}
	if r := changedRects(prev, cur); len(r) != 0 {
		t.Fatalf("unverändert: %v", r)
	}
	cur.SetRGBA(1, 1, color.RGBA{R: 255, A: 255})
	cur.SetRGBA(299, 199, color.RGBA{G: 255, A: 255})
	want := []image.Rectangle{image.Rect(0, 0, 64, 64), image.Rect(256, 192, 300, 200)}
	if r := changedRects(prev, cur); len(r) != 2 || r[0] != want[0] || r[1] != want[1] {
		t.Fatalf("zwei Punkte: %v", r)
	}
	var buf bytes.Buffer
	if err := encodeTiles(&buf, cur, want, 80); err != nil {
		t.Fatal(err)
	}
	p := buf.Bytes()
	if int(binary.BigEndian.Uint32(p)) != len(p)-4 || binary.BigEndian.Uint16(p[8:]) != 2 {
		t.Fatal("Kopf falsch")
	}
	at := 10
	for _, r := range want {
		n := int(binary.BigEndian.Uint32(p[at+4:]))
		img, err := jpeg.Decode(bytes.NewReader(p[at+8 : at+8+n]))
		if err != nil || img.Bounds().Size() != r.Size() {
			t.Fatalf("Ausschnitt %v: %v", r, err)
		}
		at += 8 + n
	}
	if at != len(p) {
		t.Fatal("Rest am Ende")
	}
}
