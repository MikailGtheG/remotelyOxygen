package desktop

import (
	"encoding/binary"
	"runtime"
	"sync"
)

// Workers: höchstens die Hälfte der Prozessorkerne, damit am Rechner selbst flüssig weitergearbeitet werden kann.
var Workers = max(1, min(8, (runtime.NumCPU()+1)/2))

// Rows verteilt n Zeilen auf mehrere Kerne.
func Rows(n int, f func(from, to int)) {
	parts := min(Workers, max(1, n/64))
	var wg sync.WaitGroup
	for i := 1; i < parts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(n*i/parts, n*(i+1)/parts)
		}()
	}
	f(0, n/parts)
	wg.Wait()
}

// bgraToRGBA wandelt ein Windows-Bild um und setzt es auf deckend.
func bgraToRGBA(dst, src []byte) {
	for len(src) >= 4 && len(dst) >= 4 {
		v := binary.LittleEndian.Uint32(src)
		binary.LittleEndian.PutUint32(dst, v&0x0000FF00|v>>16&0xFF|v&0xFF<<16|0xFF000000)
		src, dst = src[4:], dst[4:]
	}
}
