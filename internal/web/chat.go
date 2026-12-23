package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/auth"
	"github.com/MikailGtheG/remotelyOxygen/internal/chat"
	"github.com/MikailGtheG/remotelyOxygen/internal/config"
	"github.com/MikailGtheG/remotelyOxygen/internal/wsock"
)

// Chat liefert den Chat des Agenten (für das Chatfenster vor Ort).
func (s *Server) Chat() *chat.Hub { return s.chat }

// GET /api/chat?since=ID – Verlauf ab einer Nachricht.
func (s *Server) handleChatGet(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	writeJSON(w, s.chatSince(sess, since))
}

// POST /api/chat {"text":"…"} – Nachricht an den Benutzer am Rechner.
func (s *Server) handleChatSend(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	var req struct {
		Text string `json:"text"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "Ungültige Anfrage", http.StatusBadRequest)
		return
	}
	m, err := s.sendPeer(sess, r, req.Text)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Inhalt bleibt aus dem Audit-Log heraus; festgehalten wird, wer wann geschrieben hat.
	s.o.Audit.Write("chat.send", sess.Name, clientIP(r), map[string]string{"chars": strconv.Itoa(len([]rune(m.Text)))})
	writeJSON(w, m)
}

// GET /api/chat/ws – meldet neue Nachrichten und Lesebestätigungen sofort.
func (s *Server) handleChatWS(w http.ResponseWriter, r *http.Request, sess *auth.Session) {
	ws, err := wsock.Upgrade(w, r.WithContext(sess.Context()))
	if err != nil {
		return
	}
	defer ws.Close()
	stop := context.AfterFunc(sess.Context(), func() { ws.Close() })
	defer stop()
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	updates, unsub := s.chat.Subscribe()
	defer unsub()
	closed := make(chan struct{})
	go func() { // Leser: nur um das Schließen zu bemerken
		defer close(closed)
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()
	var lastRead int64 = -1
	var lastUser string
	lastWin := false
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	send := func() bool {
		st := s.chatSince(sess, since)
		if len(st.Msgs) == 0 && st.ReadLocal == lastRead && st.LocalUser == lastUser && st.Window == lastWin {
			return true
		}
		if n := len(st.Msgs); n > 0 {
			since = st.Msgs[n-1].ID
		}
		lastRead, lastUser, lastWin = st.ReadLocal, st.LocalUser, st.Window
		b, _ := json.Marshal(map[string]any{"t": "chat", "state": st})
		return ws.WriteText(string(b)) == nil
	}
	if !send() {
		return
	}
	for {
		select {
		case <-closed:
			return
		case <-updates:
			if !send() {
				return
			}
		case <-ping.C:
			if ws.WriteText(`{"t":"ping"}`) != nil {
				return
			}
		}
	}
}

// chatPeer ist eine öffentliche Kennung. Weder Cookie noch CSRF-Wert verlassen die Sitzung.
func chatPeer(sess *auth.Session) string {
	sum := sha256.Sum256([]byte("oxygen/chat/" + sess.ID))
	return hex.EncodeToString(sum[:12])
}

func (s *Server) sendPeer(sess *auth.Session, r *http.Request, text string) (chat.Msg, error) {
	v := s.viewerFor(sess, r)
	peer := chatPeer(sess)
	// Der Helfer meldet Anzeigenamen, keine geprüften Anmeldedaten.
	label := sess.Name
	if v.ClientUser != "" {
		label = v.ClientUser
	}
	// Ohne Helfer bleiben Rechnername (DNS) oder IP-Adresse, sonst sähen alle Sitzungen eines Kontos gleich aus
	for _, from := range []string{v.ClientComputer, v.Host, v.IP} {
		if from != "" {
			label += " · " + from
			break
		}
	}
	return s.chat.SendPeer("#"+peer[:6]+" · "+label, text, peer)
}

// Die Helper-Angaben anderer Teilnehmer bleiben wie in der Legende Admins vorbehalten.
func (s *Server) chatSince(sess *auth.Session, since int64) chat.State {
	st := s.chat.Since(since)
	if sess.Role != config.RoleAdmin {
		me := chatPeer(sess)
		for i, m := range st.Msgs {
			if m.Side == chat.Remote && len(m.Peer) >= 6 && m.Peer != me {
				st.Msgs[i].From = "Teilnehmer #" + m.Peer[:6]
			}
		}
	}
	return st
}
