package desktop

import (
	"image"
	"image/color"
	"math/rand"
	"testing"
)

func TestAbsCoordTrifftJedenBildpunkt(t *testing.T) {
	for _, size := range []int{640, 1080, 1366, 1920, 2560, 3840, 5760} {
		for px := range size {
			n := int(absCoord(px, size))
			if n > 65535 || n*size/65536 != px {
				t.Fatalf("%d von %d → %d → %d", px, size, n, n*size/65536)
			}
		}
	}
}

func TestCursorImage(t *testing.T) {
	// 4 Bildpunkte: durchsichtig, rot deckend, blau halb, umkehrend
	black := []byte{0, 0, 0, 0, 0, 0, 255, 0, 128, 0, 0, 0, 255, 255, 255, 0}
	white := []byte{255, 255, 255, 0, 0, 0, 255, 0, 255, 127, 127, 0, 0, 0, 0, 0}
	img := cursorImage(black, white, 4, 1)
	want := []color.NRGBA{{0, 0, 0, 0}, {255, 0, 0, 255}, {0, 0, 255, 128}, {0, 0, 0, 255}}
	for x, c := range want {
		if got := img.NRGBAAt(x, 0); got != c {
			t.Errorf("Bildpunkt %d: %v, erwartet %v", x, got, c)
		}
	}
	// umkehrender Strich bekommt einen weißen Rand
	b, w := make([]byte, 12), make([]byte, 12)
	copy(b[4:], []byte{255, 255, 255})
	copy(w, []byte{255, 255, 255})
	copy(w[8:], []byte{255, 255, 255})
	img = cursorImage(b, w, 3, 1)
	if img.NRGBAAt(0, 0) != (color.NRGBA{255, 255, 255, 255}) || img.NRGBAAt(1, 0) != (color.NRGBA{0, 0, 0, 255}) {
		t.Errorf("Rand fehlt: %v", img.Pix)
	}
}

func TestShapeID(t *testing.T) {
	a, b := image.NewNRGBA(image.Rect(0, 0, 8, 8)), image.NewNRGBA(image.Rect(0, 0, 8, 8))
	if newShape(a, 1, 1).ID != newShape(b, 1, 1).ID || newShape(a, 1, 1).ID == newShape(a, 2, 1).ID {
		t.Fatal("ID muss von Bild und Klickpunkt abhängen")
	}
	b.Pix[5] = 9
	if newShape(a, 1, 1).ID == newShape(b, 1, 1).ID {
		t.Fatal("anderes Bild, gleiche ID")
	}
}

func TestSwizzle(t *testing.T) {
	src, dst := make([]byte, 4*1001), make([]byte, 4*1001)
	rand.New(rand.NewSource(1)).Read(src)
	bgraToRGBA(dst, src)
	for i := 0; i < len(src); i += 4 {
		if dst[i] != src[i+2] || dst[i+1] != src[i+1] || dst[i+2] != src[i] || dst[i+3] != 255 {
			t.Fatal("falsch bei", i)
		}
	}
}

// Die beschleunigte Verkleinerung muss dasselbe Bild liefern wie die einfache Fassung.
func TestResizeUnveraendert(t *testing.T) {
	full := image.NewRGBA(image.Rect(0, 0, 317, 211))
	rand.New(rand.NewSource(2)).Read(full.Pix)
	src := full.SubImage(image.Rect(13, 7, 310, 200)).(*image.RGBA)
	sb := src.Bounds()
	for _, sz := range [][2]int{{100, 90}, {296, 192}, {400, 250}, {1, 1}} {
		w, h := sz[0], sz[1]
		got := Resize(src, w, h)
		for y := range h {
			for x := range w {
				sx0, sy0 := x*sb.Dx()/w, y*sb.Dy()/h
				sx1, sy1 := max((x+1)*sb.Dx()/w, sx0+1), max((y+1)*sb.Dy()/h, sy0+1)
				var r uint32
				for _, sy := range [2]int{sy0, (sy0 + sy1 - 1) / 2} {
					for _, sx := range [2]int{sx0, (sx0 + sx1 - 1) / 2} {
						r += uint32(src.RGBAAt(sx+sb.Min.X, sy+sb.Min.Y).R)
					}
				}
				if got.RGBAAt(x, y).R != uint8(r/4) {
					t.Fatalf("%dx%d bei %d,%d", w, h, x, y)
				}
			}
		}
	}
}
