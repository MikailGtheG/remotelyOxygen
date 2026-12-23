// Package remote: Fernsteuerung – Bildschirm als MJPEG-Strom, Maus/Tastatur über WebSocket.
// Berechtigung, Origin und Audit prüft die Web-Schicht vor dem Aufruf.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"hash/crc32"
	"image"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

type Remote struct {
	d     desktop.Desktop
	cap   *desktop.Capturer
	board board
	inMu  sync.Mutex // Eingaben mehrerer Viewer nacheinander ausführen

	modeMu  sync.Mutex
	inputs  int             // offene Eingabe-Verbindungen
	changed map[string]bool // temporär umgestellte Anzeigegeräte

	virt virtualState // virtueller Monitor
	act  activity     // letzte Eingaben, siehe pointer.go
	mons monitorCache

	phase atomic.Value // string, siehe SetPhase
}

func New(d desktop.Desktop) *Remote { return &Remote{d: d, cap: desktop.NewCapturer(d)} }

func intParam(s string, def, lo, hi int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return max(lo, min(hi, n))
}

// Available wird erneut abgefragt, wenn Windows nach dem Start eine Anzeige erkennt.
func (rm *Remote) Available() bool {
	if rm == nil {
		return false
	}
	w, h, _, _ := rm.d.Screens()
	return w > 0 && h > 0
}

// Info: Bildschirmgrößen für den Viewer.
func (rm *Remote) Info() map[string]int {
	vw, vh, pw, ph := rm.d.Screens()
	return map[string]int{"w": vw, "h": vh, "pw": pw, "ph": ph}
}

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// Stream liefert multipart/x-mixed-replace mit JPEG-Bildern, mit tiles=1 nur die geänderten Bereiche (tiles.go).
// Bei ruhigem Bild folgt höchstens alle 2 s ein Lebenszeichen.
func (rm *Remote) Stream(w http.ResponseWriter, r *http.Request, viewer string, v Viewer) {
	q := r.URL.Query()
	fps := intParam(q.Get("fps"), 15, 1, 60)
	quality := intParam(q.Get("q"), 70, 20, 95)
	pct := intParam(q.Get("scale"), 100, 25, 100)
	mon := intParam(q.Get("mon"), -1, -1, 63)
	tiles := q.Get("tiles") == "1"
	full := q.Get("full") == "1" // vom Bediener gewählt: immer ganze Bilder
	width, height := 0, 0
	if q.Has("width") || q.Has("height") {
		width = intParam(q.Get("width"), 0, 0, 4096)
		height = intParam(q.Get("height"), 0, 0, 4096)
		if min(width, height) < 64 || width*height > 3840*2160 {
			http.Error(w, "Ungültige Bildgröße", http.StatusBadRequest)
			return
		}
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming nicht unterstützt", http.StatusInternalServerError)
		return
	}
	rc := http.NewResponseController(w)
	const boundary = "oxyframe"
	// Chromium zeigt ein Teilbild erst an, wenn die Kopfzeilen des nächsten Teils da sind. Sie gehen deshalb
	// sofort mit dem Bild hinaus; sonst erschiene jede Änderung erst mit dem nächsten Bild.
	const part = "--" + boundary + "\r\nContent-Type: image/jpeg\r\n\r\n"
	const next = "\r\n" + part
	w.Header().Set("Cache-Control", "no-store")
	if tiles {
		w.Header().Set("Content-Type", "application/octet-stream")
	} else {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
		_, _ = w.Write([]byte(part))
	}
	fl.Flush()
	defer rm.board.join(viewer, v, false)()

	// cursor=0: Der Browser zeigt den Mauszeiger selbst (siehe pointer.go), Bewegungen kosten dann kein Bild
	pointer, _ := rm.d.(desktop.Pointer)
	if q.Get("cursor") == "0" {
		pointer = nil
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var lastImg, lastOut *image.RGBA
	var lastMarks []mark
	var lastCursor desktop.Cursor
	var lastView view
	var lastSum uint32
	var lastSent time.Time
	var buf bytes.Buffer
	for img := range rm.frames(ctx, time.Second/time.Duration(fps)) {
		var cursor desktop.Cursor
		if pointer != nil {
			cursor, _ = pointer.Cursor()
		}
		var sum uint32
		if img != lastImg { // DXGI liefert bei ruhigem Bild dasselbe Bild noch einmal
			sum = crc32.Checksum(img.Pix, crcTable)
		} else {
			sum = lastSum
		}
		lastImg = img
		marks, _ := rm.board.snapshot(viewer, time.Now())
		vw := rm.viewOf(mon) // jedes Mal neu: Monitore können wegfallen oder hinzukommen
		changed := lastOut == nil || sum != lastSum || cursor != lastCursor || vw != lastView || !slices.EqualFunc(marks, lastMarks, sameMark)
		idle := time.Since(lastSent) >= 2*time.Second
		if !changed && !idle {
			continue
		}
		var rects []image.Rectangle
		if changed {
			lastMarks, lastCursor, lastView, lastSum = marks, cursor, vw, sum
			out := vw.crop(withPointer(img, cursor))
			if width > 0 {
				out = desktop.Resize(out, width, height)
			} else {
				out = desktop.Scale(out, pct)
			}
			out = overlay(out, vw.marks(marks))
			if tiles {
				if rects = changedRects(lastOut, out); len(rects) == 0 && !idle {
					continue
				}
				if full && len(rects) > 0 {
					rects = changedRects(nil, out)
				}
			}
			lastOut = out
		}
		var err error
		switch {
		case tiles:
			err = encodeTiles(&buf, lastOut, rects, quality)
		case changed:
			buf.Reset()
			if err = encodeJPEG(&buf, lastOut, quality); err == nil {
				buf.WriteString(next)
			}
		}
		if err != nil {
			return
		}
		_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if _, err := w.Write(buf.Bytes()); err != nil {
			return
		}
		fl.Flush()
		lastSent = time.Now()
	}
}

type inputMsg struct {
	T    string   `json:"t"`
	Tool string   `json:"tool"`
	Pts  [][2]int `json:"pts"`
	X    int      `json:"x"`
	Y    int      `json:"y"`
	Iw   int      `json:"iw"`
	Ih   int      `json:"ih"`
	I    int      `json:"i"`
	B    int      `json:"b"`
	Dx   int      `json:"dx"`
	Dy   int      `json:"dy"`
	C    string   `json:"c"`
	S    string   `json:"s"`
}

// Input verarbeitet Eingaben über eine bereits geprüfte WebSocket-Verbindung.
// viewOnly: nur Bild, keine Eingaben (Rolle "view").
// details: Legende mit IP, Rechner und Browser (nur für Admins).
func (rm *Remote) Input(ws *wsock.Conn, viewOnly bool, viewer string, v Viewer, details bool) {
	info, _ := json.Marshal(map[string]any{"t": "hi", "screens": rm.Info(), "viewOnly": viewOnly, "modes": rm.CanChangeMode(), "monitors": rm.monitorInfo()})
	_ = ws.WriteText(string(info))
	defer rm.board.join(viewer, v, !viewOnly)()
	if !viewOnly {
		rm.inputStart()
		rm.virtualSessionStart()
		defer rm.virtualSessionEnd() // läuft nach inputEnd: dann ist die Zahl der Fernsteuerungen schon aktuell
		defer rm.inputEnd()
	}

	done := make(chan struct{})
	defer close(done)
	go rm.watchSecure(ws, details, done)
	if v.Account != "" && !viewOnly {
		go rm.watchPrompt(ws, v.Account, done)
	}
	go rm.watchPeers(ws, viewer, details, done)
	var own atomic.Pointer[ownMove]
	go rm.watchPointer(ws, &own, done)

	mon := -1 // betrachteter Monitor (Nachricht "mon"), Eingaben werden darauf umgerechnet
	heldBtn := map[int]bool{}
	heldKey := map[string]bool{}
	release := func() {
		rm.inMu.Lock()
		defer rm.inMu.Unlock()
		for b := range heldBtn {
			rm.d.MouseButton(b, false)
		}
		for c := range heldKey {
			if k, ok := desktop.CodeToScan[c]; ok {
				rm.d.KeyScan(k.SC, k.Ext, false)
			}
		}
		clear(heldBtn)
		clear(heldKey)
	}
	defer release() // Verbindung weg → nichts bleibt gedrückt hängen

	msgs := readInput(ws, done)
	var held *inputMsg // beim Zusammenfassen schon gelesene nächste Nachricht
	for {
		var m inputMsg
		if held != nil {
			m, held = *held, nil
		} else if next, ok := <-msgs; ok {
			m = next
		} else {
			return
		}
		// Staut sich etwas, zählt nur die neueste Position. Beim Ziehen bleibt jeder Punkt erhalten (Zeichnen).
		for m.T == "m" && held == nil && len(heldBtn) == 0 && len(msgs) > 0 {
			next, ok := <-msgs
			if !ok {
				break
			}
			if next.T == "m" {
				m = next
			} else {
				held = &next
			}
		}
		if m.T == "mons" { // Monitorliste abfragen – auch nur zum Zusehen
			b, _ := json.Marshal(map[string]any{"t": "mons", "list": rm.monitorInfo()})
			_ = ws.WriteText(string(b))
			continue
		}
		if m.T == "mon" {
			mon = max(-1, min(m.I, 63))
			continue
		}
		if viewOnly {
			continue
		}
		if !rm.Available() {
			return
		}
		if !details && m.T != "rel" && rm.secureActive() { // Gäste bestätigen keine UAC-Abfragen
			continue
		}
		if m.T == "rel" {
			release()
			continue
		}
		if m.T == "an" { // Whiteboard, Laser, Rückgängig, Löschen: ändert nur das Bild, nie die Eingabe
			rm.Annotate(viewer, rm.viewOf(mon).annotation(Annotation{Tool: m.Tool, X: m.X, Y: m.Y, Pts: m.Pts}))
			continue
		}
		rm.inMu.Lock()
		switch m.T {
		case "m":
			vw := rm.viewOf(mon)
			if x, y, ok := rm.move(m, vw); ok {
				own.Store(&ownMove{x, y, time.Now()})
			}
			if m.Iw > 0 && m.Ih > 0 && m.Iw <= 1<<20 && m.Ih <= 1<<20 {
				x := min(max(0, m.X), m.Iw-1) * 10000 / max(1, m.Iw-1)
				y := min(max(0, m.Y), m.Ih-1) * 10000 / max(1, m.Ih-1)
				x, y = vw.toFull(x, y)
				rm.board.put(viewer, Annotation{Tool: "cursor", X: x, Y: y}, time.Now())
			}
		case "d", "u":
			if m.B >= 0 && m.B <= 2 {
				down := m.T == "d"
				rm.d.MouseButton(m.B, down)
				if down {
					heldBtn[m.B] = true
				} else {
					delete(heldBtn, m.B)
				}
			}
		case "w":
			rm.d.Wheel(max(-1200, min(m.Dx, 1200)), max(-1200, min(m.Dy, 1200)))
		case "kd", "ku":
			if k, ok := desktop.CodeToScan[m.C]; ok {
				down := m.T == "kd"
				rm.d.KeyScan(k.SC, k.Ext, down)
				if down {
					heldKey[m.C] = true
				} else {
					delete(heldKey, m.C)
				}
			}
		case "txt":
			if len(m.S) <= 10000 {
				acts, _ := desktop.ParseKeys(m.S, false)
				_ = desktop.RunKeys(rm.d, acts)
			}
		case "sk":
			acts, err := desktop.ParseKeys(m.S, true)
			if err == nil {
				if d, ok := rm.d.(interface {
					Shortcut([]desktop.KeyAction) error
				}); ok {
					err = d.Shortcut(acts)
				} else {
					err = desktop.RunKeys(rm.d, acts)
				}
			}
			if err != nil {
				b, _ := json.Marshal(map[string]string{"t": "err", "s": err.Error()})
				rm.inMu.Unlock()
				_ = ws.WriteText(string(b))
				continue
			}
		}
		rm.inMu.Unlock()
		rm.act.note(m.T != "m" || len(heldBtn) > 0)
	}
}

// readInput liest Nachrichten in einem eigenen Ablauf, damit sich gestaute Mausbewegungen zusammenfassen lassen.
// Endet mit der Verbindung oder mit done.
func readInput(ws *wsock.Conn, done <-chan struct{}) <-chan inputMsg {
	msgs := make(chan inputMsg, 256)
	go func() {
		defer close(msgs)
		for {
			_, raw, err := ws.ReadMessage()
			if err != nil {
				return
			}
			var m inputMsg
			if json.Unmarshal(raw, &m) != nil {
				continue
			}
			select {
			case msgs <- m:
			case <-done:
				return
			}
		}
	}()
	return msgs
}

// watchPeers schickt die Teilnehmerliste mit Farben, sobald sich etwas ändert.
func (rm *Remote) watchPeers(ws *wsock.Conn, viewer string, details bool, done <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	last := ""
	for {
		list, _ := json.Marshal(map[string]any{"t": "peers", "list": rm.Peers(viewer, details)})
		if s := string(list); s != last {
			if ws.WriteText(s) != nil {
				return
			}
			last = s
		}
		select {
		case <-done:
			return
		case <-t.C:
		}
	}
}

// SetPhase: "logon", während Windows nach der Anmeldung den Desktop lädt und der nächste Agent übernimmt.
func (rm *Remote) SetPhase(p string) { rm.phase.Store(p) }

// status beschreibt für den Viewer, was der Rechner gerade zeigt.
type status struct {
	T     string `json:"t"`
	On    bool   `json:"on"`              // Eingaben sind gerade nicht möglich
	Why   string `json:"why,omitempty"`   // Grund, siehe desktop.Router; "guest" = nur Administratoren
	Away  bool   `json:"away,omitempty"`  // die Sitzung des Benutzers ist nicht am Gerät (z. B. Remotedesktop)
	Phase string `json:"phase,omitempty"` // siehe SetPhase
}

func (rm *Remote) status(admin bool) status {
	st := status{T: "secure", On: rm.d.InputDesktopSecure()}
	st.Phase, _ = rm.phase.Load().(string)
	if r, ok := rm.d.(desktop.Router); ok {
		st.Away = r.Away()
		if st.On {
			st.Why = r.Blocked()
		}
	}
	if !st.On && !admin && rm.secureActive() {
		st.On, st.Why = true, "guest"
	}
	return st
}

// watchSecure meldet dem Viewer Sperrbildschirm, UAC, Wechsel zu Remotedesktop und die Windows-Anmeldung.
func (rm *Remote) watchSecure(ws *wsock.Conn, admin bool, done <-chan struct{}) {
	send := func(v any) bool {
		b, _ := json.Marshal(v)
		return ws.WriteText(string(b)) == nil
	}
	last := rm.status(admin)
	screens := rm.Info()
	if !send(last) {
		return
	}
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			now := rm.status(admin)
			if now != last && !send(now) {
				return
			}
			last = now
			// Anderer Bildschirm, andere Größe: ohne neue Maße träfe die Maus daneben
			if s := rm.Info(); s["w"] > 0 && !maps.Equal(s, screens) {
				screens = s
				if !send(map[string]any{"t": "screens", "screens": s, "monitors": rm.monitorInfo()}) {
					return
				}
			}
		}
	}
}

// move bildet Viewer-Koordinaten (gemessen im Bild der Größe iw×ih) auf den Desktop ab und liefert die
// gesetzte Position im virtuellen Desktop.
func (rm *Remote) move(m inputMsg, v view) (px, py int, ok bool) {
	vw, vh, pw, ph := rm.d.Screens()
	if vw <= 0 || vh <= 0 {
		return 0, 0, false
	}
	if !v.whole() { // einzelner Monitor: Bildkoordinaten auf dessen Fläche im virtuellen Desktop
		iw, ih := max(1, m.Iw), max(1, m.Ih)
		if m.Iw <= 0 || m.Ih <= 0 {
			iw, ih = v.r.Dx(), v.r.Dy()
		}
		x, y := max(0, min(m.X, iw-1)), max(0, min(m.Y, ih-1))
		px, py = v.r.Min.X+x*v.r.Dx()/iw, v.r.Min.Y+y*v.r.Dy()/ih
		rm.d.MouseMove(px, py)
		return px, py, true
	}
	iw, ih := m.Iw, m.Ih
	if iw <= 0 || ih <= 0 {
		iw, ih = vw, vh
	}
	x, y := max(0, min(m.X, iw-1)), max(0, min(m.Y, ih-1))
	switch {
	case iw == vw && ih == vh:
		px, py = x, y
	case iw == pw && ih == ph:
		rm.d.MouseMovePrimary(x, y)
		for _, m := range rm.monitorsCached() {
			if m.Primary {
				return m.X + x, m.Y + y, true
			}
		}
		return x, y, true
	default:
		px, py = x*vw/iw, y*vh/ih
	}
	rm.d.MouseMove(px, py)
	return px, py, true
}
