package remote

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"reflect"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

func testImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(1))
	for y := range h {
		for x := range w {
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(x), byte(y), byte(x*y/64), 255
			if x/40%2 == 0 {
				img.Pix[i] = byte(r.Int())
			}
		}
	}
	return img
}

func TestStreifenJPEGIstGleich(t *testing.T) {
	defer func(n int) { desktop.Workers = n }(desktop.Workers)
	for _, workers := range []int{1, 2, 3, 8} {
		desktop.Workers = workers
		for _, s := range [][2]int{{1920, 1080}, {1283, 797}, {64, 64}, {100, 129}, {17, 2000}} {
			full := testImage(s[0]+9, s[1]+5)
			img := full.SubImage(image.Rect(9, 5, s[0]+9, s[1]+5)).(*image.RGBA)
			var one, many bytes.Buffer
			if err := jpeg.Encode(&one, img, &jpeg.Options{Quality: 80}); err != nil {
				t.Fatal(err)
			}
			if err := encodeJPEG(&many, img, 80); err != nil {
				t.Fatal(err)
			}
			a, err := jpeg.Decode(&one)
			if err != nil {
				t.Fatal(err)
			}
			b, err := jpeg.Decode(&many)
			if err != nil {
				t.Fatalf("%v mit %d: %v", s, workers, err)
			}
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("%v mit %d Streifen: anderes Bild", s, workers)
			}
		}
	}
}

func BenchmarkJPEGEinfach(b *testing.B) {
	img := testImage(1920, 1080)
	for b.Loop() {
		var buf bytes.Buffer
		_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
	}
}

func BenchmarkJPEGStreifen(b *testing.B) {
	defer func(n int) { desktop.Workers = n }(desktop.Workers)
	desktop.Workers = 2
	img := testImage(1920, 1080)
	for b.Loop() {
		var buf bytes.Buffer
		_ = encodeJPEG(&buf, img, 80)
	}
}
