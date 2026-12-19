// Package trayicon zeichnet die beiden Symbole für den Windows-Infobereich.
package trayicon

import (
	"image"
	"image/color"
)

// Ein Designpunkt entspricht bei 100 % Skalierung einem Pixel.
type Symbol [16]string

var Agent = Symbol{
	"................",
	".BBBBBBBBBBBBBB.",
	"BbbbbbbbbbbbbbbB",
	"BbccccccccccccbB",
	"BbccccccccccccbB",
	"BbccccccccccccbB",
	"BbccccccKcccccbB",
	"BbccccccKWKcccbB",
	"BbccccccKWWWKcbB",
	"BbbbbbbbKWWWWWKB",
	".BBBBBBBKWWWWWWK",
	"......BBKWWWKKK.",
	"......BbKWKKWK..",
	"....BBBBKK.KWWK.",
	"....bbbb....KK..",
	"................",
}

var Helper = Symbol{
	"................",
	"................",
	".YYYYY..........",
	"YyyyyyYYYYYYYYY.",
	"YyyyyyyyyyyyyyyY",
	"YWWWWWWWWWWWWWWY",
	"YWWWWWWWWWWWWWWY",
	"YYYYYYYYYYYYYYYY",
	"YyyyyyyyyyyyyyyY",
	"YyyyyyyyyByyyyyY",
	"YyyyyyyyyBByyyyY",
	"YyyyBBBBBBBByyyY",
	"YyyyyyyyyBByyyyY",
	"YyyyyyyyyByyyyyY",
	".YYYYYYYYYYYYYY.",
	"................",
}

func (s Symbol) raster(size int) *image.NRGBA {
	palette := map[byte]color.NRGBA{
		'B': {0, 88, 153, 255},
		'b': {0, 160, 245, 255},
		'c': {76, 194, 255, 255},
		'Y': {179, 116, 0, 255},
		'y': {255, 200, 61, 255},
		'K': {27, 31, 36, 255},
		'W': {255, 255, 255, 255},
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetNRGBA(x, y, palette[s[y*16/size][x*16/size]])
		}
	}
	return img
}
