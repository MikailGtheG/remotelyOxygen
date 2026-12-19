// Package xp: gemeinsame Bausteine für den Legacy-Agenten und den XP-Viewer. Muss mit Go 1.10 bauen
// (letzte Go-Version für Windows XP): keine Generics, kein min/max, kein os.ReadDir, kein embed.
package xp

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// MaxMessage begrenzt eine WebSocket-Nachricht.
const MaxMessage = 1 << 20

// WS ist eine WebSocket-Verbindung (RFC 6455), als Server (client=false) oder Client.
type WS struct {
	c      net.Conn
	br     *bufio.Reader
	wmu    sync.Mutex
	client bool
	closed bool
}

func headerHas(h http.Header, key, token string) bool {
	for _, v := range h[http.CanonicalHeaderKey(key)] {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

// IsUpgrade: WebSocket-Handshake?
func IsUpgrade(r *http.Request) bool {
	return r.Method == "GET" && headerHas(r.Header, "Connection", "upgrade") && headerHas(r.Header, "Upgrade", "websocket")
}

// Upgrade führt den Server-Handshake aus (Herkunft und Anmeldung prüft der Aufrufer).
func Upgrade(w http.ResponseWriter, r *http.Request) (*WS, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if dec, err := base64.StdEncoding.DecodeString(key); !IsUpgrade(r) || r.Header.Get("Sec-WebSocket-Version") != "13" || err != nil || len(dec) != 16 {
		http.Error(w, "WebSocket erwartet", http.StatusBadRequest)
		return nil, errors.New("kein WebSocket-Handshake")
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Hijack nicht möglich", http.StatusInternalServerError)
		return nil, errors.New("kein Hijacker")
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum([]byte(key + wsGUID))
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
		base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n"
	conn.SetDeadline(time.Time{})
	if _, err := conn.Write([]byte(resp)); err != nil {
		conn.Close()
		return nil, err
	}
	return &WS{c: conn, br: brw.Reader}, nil
}

// DialWS öffnet eine WebSocket-Verbindung über eine bestehende (TLS-)Verbindung. path inkl. Query,
// header z. B. Origin und Cookie.
func DialWS(conn net.Conn, host, path string, header http.Header) (*WS, error) {
	var k [16]byte
	if _, err := rand.Read(k[:]); err != nil {
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(k[:])
	req := "GET " + path + " HTTP/1.1\r\nHost: " + host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\n"
	for name, vs := range header {
		for _, v := range vs {
			if strings.ContainsAny(name+v, "\r\n") {
				return nil, errors.New("ungültiger Header")
			}
			req += name + ": " + v + "\r\n"
		}
	}
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := conn.Write([]byte(req + "\r\n")); err != nil {
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: "GET"})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		b := make([]byte, 512)
		n, _ := io.ReadFull(resp.Body, b)
		return nil, errors.New(strings.TrimSpace(resp.Status + ": " + string(b[:n])))
	}
	sum := sha1.Sum([]byte(key + wsGUID))
	if resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		return nil, errors.New("ungültige WebSocket-Antwort")
	}
	conn.SetDeadline(time.Time{})
	return &WS{c: conn, br: br, client: true}, nil
}

func (ws *WS) Close() error { return ws.c.Close() }

func (ws *WS) writeFrame(op byte, payload []byte) error {
	ws.wmu.Lock()
	defer ws.wmu.Unlock()
	if ws.closed {
		return errors.New("ws: geschlossen")
	}
	if op == 0x8 {
		ws.closed = true
	}
	hdr := make([]byte, 0, 14)
	hdr = append(hdr, 0x80|op)
	mbit := byte(0)
	if ws.client {
		mbit = 0x80 // Client-Frames sind immer maskiert
	}
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, mbit|byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, mbit|126, byte(n>>8), byte(n))
	default:
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		hdr = append(hdr, mbit|127)
		hdr = append(hdr, b[:]...)
	}
	data := payload
	if ws.client {
		var mask [4]byte
		if _, err := rand.Read(mask[:]); err != nil {
			return err
		}
		hdr = append(hdr, mask[:]...)
		data = make([]byte, n)
		for i := range payload {
			data[i] = payload[i] ^ mask[i%4]
		}
	}
	ws.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err := ws.c.Write(append(hdr, data...))
	return err
}

func (ws *WS) WriteText(s string) error { return ws.writeFrame(0x1, []byte(s)) }

// ReadMessage liest die nächste vollständige Text- oder Binärnachricht.
func (ws *WS) ReadMessage() ([]byte, error) {
	var msg []byte
	started := false
	for {
		var h [2]byte
		if _, err := io.ReadFull(ws.br, h[:]); err != nil {
			return nil, err
		}
		fin := h[0]&0x80 != 0
		op := h[0] & 0x0F
		if h[0]&0x70 != 0 {
			return nil, errors.New("ws: RSV-Bits gesetzt")
		}
		masked := h[1]&0x80 != 0
		if masked == ws.client { // Server erwartet maskiert, Client unmaskiert
			return nil, errors.New("ws: falsche Maskierung")
		}
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(ws.br, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(ws.br, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > MaxMessage || uint64(len(msg))+n > MaxMessage {
			return nil, errors.New("ws: Nachricht zu groß")
		}
		if op >= 0x8 && (n > 125 || !fin) {
			return nil, errors.New("ws: ungültiger Steuer-Frame")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(ws.br, mask[:]); err != nil {
				return nil, err
			}
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(ws.br, payload); err != nil {
			return nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}
		switch op {
		case 0x8:
			ws.writeFrame(0x8, nil)
			return nil, io.EOF
		case 0x9:
			if err := ws.writeFrame(0xA, payload); err != nil {
				return nil, err
			}
			continue
		case 0xA:
			continue
		case 0x1, 0x2:
			if started {
				return nil, errors.New("ws: neue Nachricht während Fragmentierung")
			}
			started = true
			msg = append(msg, payload...)
		case 0x0:
			if !started {
				return nil, errors.New("ws: Fortsetzung ohne Anfang")
			}
			msg = append(msg, payload...)
		default:
			return nil, errors.New("ws: unbekannter Opcode")
		}
		if fin {
			return msg, nil
		}
	}
}

// Ping hält die Verbindung offen.
func (ws *WS) Ping() error { return ws.writeFrame(0x9, nil) }
