package main

// Fernsteuerung: Bild als MJPEG-Strom, Eingaben per WebSocket – dasselbe Protokoll wie der Agent, damit
// die Weboberfläche und der XP-Viewer unverändert funktionieren.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"oxylegacy/xp"
)

var isUpgrade = xp.IsUpgrade

type monitor struct {
	Name    string `json:"name"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Primary bool   `json:"primary,omitempty"`
}

type peer struct {
	id      string // Sitzung: Bild und Eingabe derselben Anmeldung sind ein Teilnehmer
	conns   int
	ctl     int
	Name    string    `json:"name"`
	Color   string    `json:"color"`
	Me      bool      `json:"me,omitempty"`
	Control bool      `json:"control"`
	IP      string    `json:"ip,omitempty"`
	Agent   string    `json:"agent,omitempty"`
	Since   time.Time `json:"since"`
}

var palette = []string{"#00a0f5", "#f5b400", "#e5484d", "#30a46c", "#8e4ec6", "#f76b15"}

type remote struct {
	capMu   sync.Mutex
	last    *image.RGBA
	lastAt  time.Time
	inMu    sync.Mutex
	peerMu  sync.Mutex
	peers   map[string]*peer // je Verbindung
	streams int
	version int
}

func newRemote() *remote { return &remote{peers: map[string]*peer{}} }

// grab teilt sich Aufnahmen zwischen allen Betrachtern.
func (rm *remote) grab(maxAge time.Duration) (*image.RGBA, error) {
	rm.capMu.Lock()
	defer rm.capMu.Unlock()
	if rm.last != nil && time.Since(rm.lastAt) < maxAge {
		return rm.last, nil
	}
	img, err := capture()
	if err != nil {
		return rm.last, err
	}
	rm.last, rm.lastAt = img, time.Now()
	return img, nil
}

func intParam(s string, def, lo, hi int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// area: ganzer Desktop (mon < 0) oder ein Monitor
func area(mon int) image.Rectangle {
	vw, vh, _, _ := screens()
	full := image.Rect(0, 0, vw, vh)
	if mon < 0 {
		return full
	}
	ms := monitors()
	if mon >= len(ms) || len(ms) < 2 {
		return full
	}
	m := ms[mon]
	r := image.Rect(m.X, m.Y, m.X+m.W, m.Y+m.H).Intersect(full)
	if r.Empty() {
		return full
	}
	return r
}

func (rm *remote) join(id, name, ip, agent string, control bool) func() {
	rm.peerMu.Lock()
	p := rm.peers[id]
	if p == nil {
		used := map[string]bool{}
		for _, q := range rm.peers {
			used[q.Color] = true
		}
		color := palette[0]
		for _, c := range palette {
			if !used[c] {
				color = c
				break
			}
		}
		p = &peer{id: id, Name: name, Color: color, IP: ip, Agent: agent, Since: time.Now()}
		rm.peers[id] = p
	}
	p.conns++
	if control {
		p.ctl++
	}
	p.Control = p.ctl > 0
	rm.version++
	rm.peerMu.Unlock()
	updateNotice(rm)
	return func() {
		rm.peerMu.Lock()
		if p.conns--; p.conns <= 0 {
			delete(rm.peers, id)
		}
		if control {
			p.ctl--
		}
		p.Control = p.ctl > 0
		rm.version++
		rm.peerMu.Unlock()
		updateNotice(rm)
	}
}

// noticeText: Hinweis am Bildschirm, solange jemand verbunden ist (wie RA).
func (rm *remote) noticeText() string {
	rm.peerMu.Lock()
	defer rm.peerMu.Unlock()
	seen := map[string]bool{}
	var names []string
	for _, p := range rm.peers {
		k := p.Name + " (" + p.IP + ")"
		if !seen[k] {
			seen[k] = true
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "Fernzugriff aktiv: " + strings.Join(names, ", ")
}

func (rm *remote) peerList(me string) ([]peer, int) {
	rm.peerMu.Lock()
	defer rm.peerMu.Unlock()
	var out []peer
	for _, p := range rm.peers {
		q := *p
		q.Me = p.id == me
		out = append(out, q)
	}
	return out, rm.version
}

func (rm *remote) stream(w http.ResponseWriter, r *http.Request, x *session) {
	q := r.URL.Query()
	fps := intParam(q.Get("fps"), 10, 1, 15) // ältere Rechner: höchstens 15 Bilder/s
	quality := intParam(q.Get("q"), 70, 20, 95)
	pct := intParam(q.Get("scale"), 100, 25, 100)
	mon := intParam(q.Get("mon"), -1, -1, 63)
	width, height := 0, 0
	if q.Get("width") != "" || q.Get("height") != "" {
		width = intParam(q.Get("width"), 0, 0, 4096)
		height = intParam(q.Get("height"), 0, 0, 4096)
		if width < 64 || height < 64 || width*height > 3840*2160 {
			http.Error(w, "Ungültige Bildgröße", http.StatusBadRequest)
			return
		}
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming nicht unterstützt", http.StatusInternalServerError)
		return
	}
	defer rm.join(x.id, x.name, clientIP(r), r.UserAgent(), false)()
	const boundary = "oxyframe"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("--" + boundary + "\r\n"))
	fl.Flush()
	interval := time.Second / time.Duration(fps)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	var lastSum uint32
	var lastSent time.Time
	var buf bytes.Buffer
	repeat := false
	done := r.Context().Done()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
		}
		img, err := rm.grab(interval / 2)
		if err != nil || img == nil {
			continue
		}
		sum := crc32.ChecksumIEEE(img.Pix)
		changed := sum != lastSum
		if !changed && !repeat && time.Since(lastSent) < 2*time.Second {
			continue
		}
		repeat = changed
		view := img.SubImage(area(mon).Add(img.Bounds().Min)).(*image.RGBA)
		if width > 0 {
			view = resize(view, width, height)
		} else if pct < 100 {
			b := view.Bounds()
			view = resize(view, b.Dx()*pct/100, b.Dy()*pct/100)
		}
		buf.Reset()
		if err := jpeg.Encode(&buf, view, &jpeg.Options{Quality: quality}); err != nil {
			continue
		}
		if _, err := fmt.Fprintf(w, "Content-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", buf.Len()); err != nil {
			return
		}
		if _, err := w.Write(buf.Bytes()); err != nil {
			return
		}
		if _, err := w.Write([]byte("\r\n--" + boundary + "\r\n")); err != nil {
			return
		}
		fl.Flush()
		lastSum, lastSent = sum, time.Now()
	}
}

// resize: Box-Filter mit höchstens 2×2 Stichproben (wie im Agenten).
func resize(src *image.RGBA, w, h int) *image.RGBA {
	sb := src.Bounds()
	if sb.Dx() == w && sb.Dy() == h {
		return src
	}
	if w < 1 || h < 1 {
		w, h = 1, 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy0 := y * sb.Dy() / h
		sy1 := (y + 1) * sb.Dy() / h
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < w; x++ {
			sx0 := x * sb.Dx() / w
			sx1 := (x + 1) * sb.Dx() / w
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var r, g, b, n uint32
			for _, sy := range [2]int{sy0, (sy0 + sy1 - 1) / 2} {
				for _, sx := range [2]int{sx0, (sx0 + sx1 - 1) / 2} {
					i := src.PixOffset(sx+sb.Min.X, sy+sb.Min.Y)
					r += uint32(src.Pix[i])
					g += uint32(src.Pix[i+1])
					b += uint32(src.Pix[i+2])
					n++
				}
			}
			j := dst.PixOffset(x, y)
			dst.Pix[j], dst.Pix[j+1], dst.Pix[j+2], dst.Pix[j+3] = uint8(r/n), uint8(g/n), uint8(b/n), 255
		}
	}
	return dst
}

type inputMsg struct {
	T  string `json:"t"`
	X  int    `json:"x"`
	Y  int    `json:"y"`
	Iw int    `json:"iw"`
	Ih int    `json:"ih"`
	B  int    `json:"b"`
	Dy int    `json:"dy"`
	C  string `json:"c"`
	S  string `json:"s"`
	I  int    `json:"i"`
}

func (rm *remote) input(w http.ResponseWriter, r *http.Request, x *session) {
	viewOnly := r.URL.Query().Get("view") == "1"
	ws, err := xp.Upgrade(w, r)
	if err != nil {
		return
	}
	defer ws.Close()
	vw, vh, pw, ph := screens()
	hi, _ := json.Marshal(map[string]interface{}{"t": "hi", "screens": map[string]int{"w": vw, "h": vh, "pw": pw, "ph": ph},
		"viewOnly": viewOnly, "modes": false, "monitors": monitors()})
	if ws.WriteText(string(hi)) != nil {
		return
	}
	defer rm.join(x.id, x.name, clientIP(r), r.UserAgent(), !viewOnly)()
	stop := make(chan struct{})
	defer close(stop)
	go rm.watch(ws, x.id, stop)

	mon := -1
	held := map[int]bool{}
	heldKey := map[string]bool{}
	release := func() {
		rm.inMu.Lock()
		defer rm.inMu.Unlock()
		for b := range held {
			mouseButton(b, false)
		}
		for c := range heldKey {
			if k, ok := xp.CodeToScan[c]; ok {
				keyScan(k.SC, k.Ext, false)
			}
		}
		held = map[int]bool{}
		heldKey = map[string]bool{}
	}
	defer release()
	for {
		raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var m inputMsg
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		switch m.T {
		case "mons":
			b, _ := json.Marshal(map[string]interface{}{"t": "mons", "list": monitors()})
			ws.WriteText(string(b))
			continue
		case "mon":
			mon = m.I
			if mon < -1 || mon > 63 {
				mon = -1
			}
			continue
		}
		if viewOnly {
			continue
		}
		if m.T == "rel" {
			release()
			continue
		}
		rm.inMu.Lock()
		switch m.T {
		case "m":
			a := area(mon)
			iw, ih := m.Iw, m.Ih
			if iw <= 0 || ih <= 0 || iw > 1<<20 || ih > 1<<20 {
				iw, ih = a.Dx(), a.Dy()
			}
			px, py := clamp(m.X, 0, iw-1), clamp(m.Y, 0, ih-1)
			mouseMove(a.Min.X+px*a.Dx()/iw, a.Min.Y+py*a.Dy()/ih)
		case "d", "u":
			if m.B >= 0 && m.B <= 2 {
				mouseButton(m.B, m.T == "d")
				if m.T == "d" {
					held[m.B] = true
				} else {
					delete(held, m.B)
				}
			}
		case "w":
			wheel(clamp(m.Dy, -1200, 1200))
		case "kd", "ku":
			if k, ok := xp.CodeToScan[m.C]; ok {
				keyScan(k.SC, k.Ext, m.T == "kd")
				if m.T == "kd" {
					heldKey[m.C] = true
				} else {
					delete(heldKey, m.C)
				}
			}
		case "txt", "sk":
			if len(m.S) <= 10000 {
				acts, perr := xp.ParseKeys(m.S, m.T == "sk")
				if perr == nil {
					perr = runKeys(acts)
				}
				if perr != nil {
					b, _ := json.Marshal(map[string]string{"t": "err", "s": perr.Error()})
					ws.WriteText(string(b))
				}
			}
		}
		rm.inMu.Unlock()
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// watch meldet Teilnehmer und den gesicherten Desktop (Sperrbildschirm) und hält die Verbindung offen.
func (rm *remote) watch(ws *xp.WS, me string, stop chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	lastV, lastSecure, n := -1, false, 0
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		if list, v := rm.peerList(me); v != lastV {
			lastV = v
			b, _ := json.Marshal(map[string]interface{}{"t": "peers", "list": list})
			if ws.WriteText(string(b)) != nil {
				return
			}
		}
		if sec := secureDesktop(); sec != lastSecure {
			lastSecure = sec
			b, _ := json.Marshal(map[string]interface{}{"t": "secure", "on": sec})
			ws.WriteText(string(b))
		}
		if n++; n%30 == 0 && ws.Ping() != nil {
			return
		}
	}
}

func runKeys(acts []xp.KeyAction) error {
	if xp.IsLock(acts) {
		return lockStation()
	}
	for _, a := range acts {
		switch {
		case a.CAD:
			return fmt.Errorf("Strg+Alt+Entf kann remotelyOxygen Legacy unter Windows XP nicht senden – bitte am Rechner drücken")
		case a.Rune != 0:
			typeRune(a.Rune)
		default:
			key(a.VK, a.Down)
		}
	}
	return nil
}
