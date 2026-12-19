package trayicon

import "testing"

func TestSymbols(t *testing.T) {
	for _, s := range []Symbol{Agent, Helper} {
		for i, row := range s {
			if len(row) != 16 {
				t.Fatalf("Zeile %d hat %d Pixel", i, len(row))
			}
		}
		for _, size := range []int{16, 20, 24, 32} {
			img := s.raster(size)
			if img.NRGBAAt(0, 0).A != 0 || img.NRGBAAt(size/2, size/2).A != 255 {
				t.Errorf("Unerwartete Transparenz bei %d Pixeln", size)
			}
		}
	}
}
