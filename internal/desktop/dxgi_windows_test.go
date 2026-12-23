package desktop

import (
	"fmt"
	"image"
	"testing"
	"time"
)

// Läuft nur dort, wo Windows eine Anzeige mit Duplizierung bereitstellt. Die Zeiten erscheinen als Hinweis
// im CI-Lauf.
func TestDXGICapture(t *testing.T) {
	d, err := New()
	if err != nil {
		t.Skip(err)
	}
	wd := d.(*winDesktop)
	wd.geometry()
	screen := image.Rect(wd.vx, wd.vy, wd.vx+wd.vw, wd.vy+wd.vh)
	if screen.Empty() {
		t.Skip("keine Anzeige")
	}
	c, err := newDXGI(screen)
	if err != nil {
		fmt.Printf("::notice title=DXGI::nicht verfügbar: %v\n", err)
		t.Skip(err)
	}
	defer c.close()
	var img *image.RGBA
	for range 20 {
		if img, err = c.capture(nil); err != errNoFrame {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		fmt.Printf("::notice title=DXGI::kein Bild: %v\n", err)
		t.Skip(err)
	}
	if img.Rect.Dx() != screen.Dx() || img.Rect.Dy() != screen.Dy() {
		t.Fatalf("Größe %v statt %v", img.Rect, screen)
	}
	for range 30 {
		if _, err := c.capture(nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	for range 20 {
		c.last = nil
		for _, o := range c.outputs {
			if err := o.copyTo(image.NewRGBA(image.Rect(0, 0, screen.Dx(), screen.Dy())), o.rect.Min.Sub(screen.Min)); err != nil {
				t.Fatal(err)
			}
		}
	}
	fmt.Printf("::notice title=DXGI::%v, %d Anzeige(n), Bild auslesen %v\n", screen.Size(), len(c.outputs), time.Since(start)/20)
}
