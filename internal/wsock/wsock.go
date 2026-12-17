// Package wsock implementiert einen minimalen WebSocket-Server nach RFC 6455 (nur Standardbibliothek).
// Unterstützt: Text-/Binärnachrichten, Fragmentierung, Ping/Pong, Close. Keine Erweiterungen.
package wsock

import (
	"bufio"
	"context"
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

const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// MaxMessage begrenzt eine Nachricht (Schutz vor Speicherüberlauf).
const MaxMessage = 1 << 20

const (
	OpText   = 0x1
	OpBinary = 0x2
)

type Conn struct {
	ctx    context.Context
	c      net.Conn
	br     *bufio.Reader
	wmu    sync.Mutex
	closed bool // Close-Frame gesendet: danach keine Daten-Frames mehr (RFC 6455, 5.5.1)
}

// ErrClosed: nach dem Close-Frame wird nichts mehr gesendet.
var ErrClosed = errors.New("ws: Verbindung wird geschlossen")

func headerHas(h http.Header, key, token string) bool {
	for _, v := range h.Values(key) {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

// IsUpgrade meldet, ob die Anfrage ein WebSocket-Handshake ist.
func IsUpgrade(r *http.Request) bool {
	return r.Method == http.MethodGet && headerHas(r.Header, "Connection", "upgrade") &&
		headerHas(r.Header, "Upgrade", "websocket")
}

// Upgrade führt den Handshake aus. Ursprung und Berechtigung prüft der Aufrufer vorher.
func Upgrade(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	if !IsUpgrade(r) || r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "WebSocket erwartet", http.StatusBadRequest)
		return nil, errors.New("kein WebSocket-Handshake")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if dec, err := base64.StdEncoding.DecodeString(key); err != nil || len(dec) != 16 {
		http.Error(w, "ungültiger Sec-WebSocket-Key", http.StatusBadRequest)
		return nil, errors.New("ungültiger Key")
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
	sum := sha1.Sum([]byte(key + guid))
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n"
	_ = conn.SetDeadline(time.Time{})
	if _, err := conn.Write([]byte(resp)); err != nil {
		conn.Close()
		return nil, err
	}
	return &Conn{ctx: r.Context(), c: conn, br: brw.Reader}, nil
}

func (ws *Conn) Close() error { return ws.c.Close() }

func (ws *Conn) writeFrame(op byte, payload []byte) error {
	ws.wmu.Lock()
	defer ws.wmu.Unlock()
	if ws.closed || ws.ctx.Err() != nil {
		return ErrClosed
	}
	if op == 0x8 {
		ws.closed = true
	}
	hdr := make([]byte, 0, 10)
	hdr = append(hdr, 0x80|op)
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	_ = ws.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err := ws.c.Write(append(hdr, payload...))
	return err
}

func (ws *Conn) WriteText(s string) error   { return ws.writeFrame(OpText, []byte(s)) }
func (ws *Conn) WriteBinary(b []byte) error { return ws.writeFrame(OpBinary, b) }
func (ws *Conn) WriteClose(code uint16) error {
	return ws.writeFrame(0x8, binary.BigEndian.AppendUint16(nil, code))
}
func (ws *Conn) SetReadDeadline(t time.Time) error { return ws.c.SetReadDeadline(t) }

// ReadMessage liest die nächste vollständige Nachricht und liefert Opcode (OpText/OpBinary) und Inhalt.
func (ws *Conn) ReadMessage() (int, []byte, error) {
	var msg []byte
	msgOp := 0
	for {
		if ws.ctx.Err() != nil {
			return 0, nil, ErrClosed
		}
		var h [2]byte
		if _, err := io.ReadFull(ws.br, h[:]); err != nil {
			return 0, nil, err
		}
		fin := h[0]&0x80 != 0
		op := int(h[0] & 0x0F)
		if h[0]&0x70 != 0 {
			return 0, nil, errors.New("ws: RSV-Bits gesetzt")
		}
		if h[1]&0x80 == 0 {
			return 0, nil, errors.New("ws: Client-Frames müssen maskiert sein")
		}
		n := uint64(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(ws.br, b[:]); err != nil {
				return 0, nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(ws.br, b[:]); err != nil {
				return 0, nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > MaxMessage || uint64(len(msg))+n > MaxMessage {
			return 0, nil, errors.New("ws: Nachricht zu groß")
		}
		if op >= 0x8 && (n > 125 || !fin) {
			return 0, nil, errors.New("ws: ungültiger Steuer-Frame")
		}
		var mask [4]byte
		if _, err := io.ReadFull(ws.br, mask[:]); err != nil {
			return 0, nil, err
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(ws.br, payload); err != nil {
			return 0, nil, err
		}
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
		switch op {
		case 0x8:
			_ = ws.writeFrame(0x8, nil)
			return 0, nil, io.EOF
		case 0x9:
			if err := ws.writeFrame(0xA, payload); err != nil {
				return 0, nil, err
			}
			continue
		case 0xA:
			continue
		case OpText, OpBinary:
			if msgOp != 0 {
				return 0, nil, errors.New("ws: neue Nachricht während Fragmentierung")
			}
			msgOp = op
			msg = append(msg, payload...)
		case 0x0:
			if msgOp == 0 {
				return 0, nil, errors.New("ws: Fortsetzung ohne Anfang")
			}
			msg = append(msg, payload...)
		default:
			return 0, nil, errors.New("ws: unbekannter Opcode")
		}
		if ws.ctx.Err() != nil {
			return 0, nil, ErrClosed
		}
		if fin {
			return msgOp, msg, nil
		}
	}
}
