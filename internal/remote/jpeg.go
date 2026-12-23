package remote

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"sync"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
)

// encodeJPEG kodiert das Bild in waagerechten Streifen auf mehreren Kernen und fügt sie zu einem gewöhnlichen
// JPEG zusammen. Das Format sieht dafür Neustartmarken (RST) vor: Danach beginnt die Kodierung von vorn, genau
// wie in einem eigenen Bild. Die Bildpunkte sind dieselben wie bei jpeg.Encode am Stück.
func encodeJPEG(out *bytes.Buffer, img *image.RGBA, quality int) error {
	opt := &jpeg.Options{Quality: quality}
	b := img.Bounds()
	mcuRows := (b.Dy() + 15) / 16
	parts := min(desktop.Workers, mcuRows/4)
	if parts < 2 {
		return jpeg.Encode(out, img, opt)
	}
	per := (mcuRows + parts - 1) / parts // Blockzeilen je Streifen; nur der letzte darf kürzer sein
	interval := per * ((b.Dx() + 15) / 16)
	if interval > 0xFFFF || b.Dy() > 0xFFFF {
		return jpeg.Encode(out, img, opt)
	}
	parts = (mcuRows + per - 1) / per
	bufs, errs := make([]bytes.Buffer, parts), make([]error, parts)
	var wg sync.WaitGroup
	for i := range parts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := image.Rect(b.Min.X, b.Min.Y+i*per*16, b.Max.X, min(b.Max.Y, b.Min.Y+(i+1)*per*16))
			errs[i] = jpeg.Encode(&bufs[i], img.SubImage(r), opt)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	for i := range bufs {
		p := bufs[i].Bytes()
		sof, sos, data := jpegParts(p)
		if data == 0 || sof == 0 || len(p) < data+2 {
			return errors.New("unerwarteter JPEG-Aufbau")
		}
		if i == 0 {
			p[sof+5], p[sof+6] = byte(b.Dy()>>8), byte(b.Dy()) // Gesamthöhe statt Streifenhöhe
			out.Write(p[:sos])
			out.Write([]byte{0xFF, 0xDD, 0, 4, byte(interval >> 8), byte(interval)}) // DRI
			out.Write(p[sos:data])
		} else {
			out.Write([]byte{0xFF, 0xD0 + byte((i-1)&7)}) // RSTn
		}
		out.Write(p[data : len(p)-2]) // ohne EOI
	}
	out.Write([]byte{0xFF, 0xD9})
	return nil
}

// jpegParts sucht SOF0, SOS und den Beginn der Bilddaten.
func jpegParts(p []byte) (sof, sos, data int) {
	for i := 2; i+4 <= len(p) && p[i] == 0xFF; {
		n := i + 2 + int(p[i+2])<<8 + int(p[i+3])
		switch p[i+1] {
		case 0xC0:
			sof = i
		case 0xDA:
			return sof, i, n
		}
		i = n
	}
	return 0, 0, 0
}
