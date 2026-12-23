package desktop

import (
	"hash/crc64"
	"image"
)

// Cursor ist der Mauszeiger des Rechners: Position des Klickpunkts im virtuellen Desktop.
type Cursor struct {
	X, Y   int
	Hidden bool         // ein Programm hat den Zeiger bewusst ausgeblendet
	Shape  *CursorShape // nil = Form nicht lesbar, der Browser zeigt seinen Standardpfeil
}

// CursorShape: Form mit Klickpunkt. Wird nach dem Erzeugen nicht mehr verändert.
type CursorShape struct {
	ID         uint64 // ändert sich genau dann, wenn sich die Form ändert
	HotX, HotY int
	Img        *image.NRGBA
}

// Pointer ist optional: Desktops, die den Zeiger getrennt vom Bild liefern. Capture enthält ihn dann nicht.
// So zeichnet ihn der Browser selbst und er folgt der Hand ohne Umweg über den Bildstrom (wie RDP).
type Pointer interface {
	Cursor() (Cursor, error)
}

var crc64Table = crc64.MakeTable(crc64.ECMA)

func newShape(img *image.NRGBA, hotX, hotY int) *CursorShape {
	b := img.Rect
	hotX, hotY = max(0, min(hotX, b.Dx()-1)), max(0, min(hotY, b.Dy()-1))
	id := crc64.Update(0, crc64Table, []byte{byte(hotX), byte(hotY), byte(b.Dx()), byte(b.Dy())})
	id = crc64.Update(id, crc64Table, img.Pix)
	return &CursorShape{ID: id, HotX: hotX, HotY: hotY, Img: img}
}

// cursorImage gewinnt Farbe und Deckkraft aus zwei Zeichnungen desselben Zeigers auf schwarzem und weißem Grund
// (je w*h BGRA). Das klappt für jede Zeigerart. Bildpunkte, die den Hintergrund umkehren (Textcursor), kennt ein
// Browser nicht: Sie werden schwarz mit weißem Rand und sind damit auf jedem Hintergrund sichtbar.
func cursorImage(black, white []byte, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	inverted := make([]bool, w*h)
	found := false
	for i := range w * h {
		b, wh, d := black[i*4:i*4+3], white[i*4:i*4+3], img.Pix[i*4:i*4+4]
		diff := (int(wh[0]) - int(b[0]) + int(wh[1]) - int(b[1]) + int(wh[2]) - int(b[2])) / 3
		if diff < -64 {
			inverted[i], found = true, true
			d[3] = 255
			continue
		}
		a := max(0, min(255, 255-diff))
		if a == 0 {
			continue
		}
		for c := range 3 { // BGR → RGB, Vormultiplikation aufheben
			d[2-c] = uint8(min(255, int(b[c])*255/a))
		}
		d[3] = uint8(a)
	}
	if !found {
		return img
	}
	for y := range h {
		for x := range w {
			if img.Pix[(y*w+x)*4+3] != 0 {
				continue
			}
			for _, n := range [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}} {
				if n[0] >= 0 && n[0] < w && n[1] >= 0 && n[1] < h && inverted[n[1]*w+n[0]] {
					copy(img.Pix[(y*w+x)*4:], []byte{255, 255, 255, 255})
					break
				}
			}
		}
	}
	return img
}

// absCoord: Bildpunkt → 0…65535 für SendInput. Windows rechnet mit n*size/65536 zurück und schneidet ab,
// deshalb wird hier aufgerundet; sonst landet der Klick einen Bildpunkt daneben.
func absCoord(px, size int) int32 {
	if size <= 0 {
		return 0
	}
	px = max(0, min(px, size-1))
	return int32((px*65536 + size - 1) / size)
}
