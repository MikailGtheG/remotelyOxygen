package remote

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// Übertragung nur der geänderten Bereiche (tiles=1). Ein Bild besteht aus
//
//	u32 Länge des Rests · u16 Breite · u16 Höhe · u16 Anzahl
//	je Ausschnitt: u16 x · u16 y · u32 Länge · JPEG
//
// (alles Big Endian). Anzahl 0 ist das Lebenszeichen bei ruhigem Bild. Ändert sich die Größe, deckt der einzige
// Ausschnitt das ganze Bild ab.

const (
	tileSize = 64 // Vielfaches der JPEG-Blockgröße 16, damit keine Nähte entstehen
	maxRects = 24
)

// CaptureMethod liefert das benutzte Aufnahmeverfahren; ok: es lässt sich wählen.
func (rm *Remote) CaptureMethod() (string, bool) {
	s, ok := rm.d.(desktop.CaptureSelector)
	if !ok {
		return "", false
	}
	return s.CaptureMethod(), true
}

// SelectCapture gilt für alle Betrachter; der zuletzt geöffnete Bildstrom eines Admins bestimmt.
func (rm *Remote) SelectCapture(choice string) {
	if s, ok := rm.d.(desktop.CaptureSelector); ok && (choice == "gdi" || choice == "auto") {
		s.SetGDI(choice == "gdi")
		rm.cap.Reset()
	}
}

// changedRects liefert die Bereiche von cur, die sich gegenüber prev geändert haben, relativ zu cur.Bounds().Min.
func changedRects(prev, cur *image.RGBA) []image.Rectangle {
	b := cur.Bounds()
	w, h := b.Dx(), b.Dy()
	all := []image.Rectangle{image.Rect(0, 0, w, h)}
	if prev == nil || prev.Bounds().Dx() != w || prev.Bounds().Dy() != h {
		return all
	}
	pm := prev.Bounds().Min
	cols := (w + tileSize - 1) / tileSize
	dirty := make([]bool, cols*((h+tileSize-1)/tileSize))
	desktop.Rows(len(dirty)/cols, func(from, to int) {
		for ty := from; ty < to; ty++ {
			for y := ty * tileSize; y < min(h, (ty+1)*tileSize); y++ {
				p := prev.Pix[prev.PixOffset(pm.X, pm.Y+y):][:w*4]
				c := cur.Pix[cur.PixOffset(b.Min.X, b.Min.Y+y):][:w*4]
				for tx := range cols {
					a, z := tx*tileSize*4, min(w, (tx+1)*tileSize)*4
					if !dirty[ty*cols+tx] && !bytes.Equal(p[a:z], c[a:z]) {
						dirty[ty*cols+tx] = true
					}
				}
			}
		}
	})
	var out []image.Rectangle
	area := 0
	for ty := range len(dirty) / cols {
		for tx := 0; tx < cols; tx++ {
			if !dirty[ty*cols+tx] {
				continue
			}
			start := tx
			for tx+1 < cols && dirty[ty*cols+tx+1] {
				tx++
			}
			r := image.Rect(start*tileSize, ty*tileSize, min(w, (tx+1)*tileSize), min(h, (ty+1)*tileSize))
			area += r.Dx() * r.Dy()
			merged := false
			for i := range out { // gleich breiten Streifen darüber fortsetzen
				if out[i].Min.X == r.Min.X && out[i].Max.X == r.Max.X && out[i].Max.Y == r.Min.Y {
					out[i].Max.Y, merged = r.Max.Y, true
					break
				}
			}
			if !merged {
				out = append(out, r)
			}
		}
	}
	if len(out) > maxRects || area*3 > w*h*2 { // viele oder große Änderungen: ein Bild am Stück ist günstiger
		u := image.Rectangle{}
		for _, r := range out {
			u = u.Union(r)
		}
		return []image.Rectangle{u}
	}
	return out
}

// encodeTiles schreibt ein Bild mit den Ausschnitten rects (leer = Lebenszeichen) nach out.
func encodeTiles(out *bytes.Buffer, img *image.RGBA, rects []image.Rectangle, quality int) error {
	out.Reset()
	var head [10]byte
	b := img.Bounds()
	binary.BigEndian.PutUint16(head[4:], uint16(b.Dx()))
	binary.BigEndian.PutUint16(head[6:], uint16(b.Dy()))
	binary.BigEndian.PutUint16(head[8:], uint16(len(rects)))
	out.Write(head[:])
	var part bytes.Buffer
	for _, r := range rects {
		part.Reset()
		if err := encodeJPEG(&part, img.SubImage(r.Add(b.Min)).(*image.RGBA), quality); err != nil {
			return err
		}
		var h [8]byte
		binary.BigEndian.PutUint16(h[0:], uint16(r.Min.X))
		binary.BigEndian.PutUint16(h[2:], uint16(r.Min.Y))
		binary.BigEndian.PutUint32(h[4:], uint32(part.Len()))
		out.Write(h[:])
		out.Write(part.Bytes())
	}
	binary.BigEndian.PutUint32(out.Bytes(), uint32(out.Len()-4))
	return nil
}

// frames nimmt im eingestellten Takt auf, während das vorige Bild noch kodiert und gesendet wird: So bestimmt der
// langsamste Schritt die Bildrate, nicht die Summe. Der Kanal schließt, wenn es keine Anzeige mehr gibt.
func (rm *Remote) frames(ctx context.Context, interval time.Duration) <-chan *image.RGBA {
	ch := make(chan *image.RGBA)
	go func() {
		defer close(ch)
		timer := time.NewTimer(0)
		defer timer.Stop()
		var started time.Time
		for ctx.Err() == nil {
			gap, wake := rm.act.next(interval)
			if d := gap - time.Since(started); d > 0 {
				timer.Reset(d)
				select {
				case <-ctx.Done():
					return
				case <-wake: // Eingabe: Abstand neu bestimmen, meist sofort aufnehmen
					continue
				case <-timer.C:
				}
			}
			started = time.Now()
			img, _, err := rm.cap.Get(gap / 2)
			if err != nil || img == nil {
				if !rm.Available() {
					return
				}
				continue
			}
			select {
			case ch <- img:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch
}
