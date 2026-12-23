package main

import (
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

// Übergang zwischen Windows-Anmeldung und Desktop: Der Agent am Anmeldebildschirm hält den Port, bis der Agent des
// Benutzers wirklich bereit ist, und gibt ihm dann Port und Sitzungen. Der Browser bleibt angemeldet und
// verbindet sich nur neu. Gehört der Port schon einem anderen Agenten (Remotedesktop), bleibt der Prozess
// als Broker für den Bildschirm am Gerät und übernimmt den Port, sobald er frei wird.

// logonLimit: So lange darf der Agent des Benutzers nach der Windows-Anmeldung zum Start brauchen.
const logonLimit = 90 * time.Second

// requestPort bittet den Agenten am Anmeldebildschirm um Port und Sitzungen.
var requestPort func() ([]byte, error)

type portKeeper struct {
	ws    *web.Server
	mk    func() *http.Server
	addr  string
	retry time.Duration
	quit  func() // nach der Übergabe

	mu   sync.Mutex
	srv  *http.Server
	gone bool
}

// run bedient den Port, sobald er frei ist. Kehrt nur nach der Übergabe zurück.
func (k *portKeeper) run() {
	busy := false
	for {
		ln, err := net.Listen("tcp", k.addr)
		k.mu.Lock()
		if k.gone {
			k.mu.Unlock()
			if err == nil {
				ln.Close()
			}
			return
		}
		if err != nil {
			k.mu.Unlock()
			if !busy {
				log.Printf("Anmeldebildschirm: Port %s gehört dem Agenten eines Benutzers, warte", k.addr)
			}
			busy = true
			time.Sleep(k.retry)
			continue
		}
		srv := k.mk()
		k.srv = srv
		k.mu.Unlock()
		busy = false
		log.Printf("Anmeldebildschirm: bereit auf https://%s", k.addr)
		err = srv.ServeTLS(ln, "", "")
		k.mu.Lock()
		k.srv = nil
		k.mu.Unlock()
		if !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Anmeldebildschirm: %v", err)
			time.Sleep(k.retry)
		}
	}
}

// serving: Dieser Prozess bedient gerade den Port.
func (k *portKeeper) serving() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.srv != nil
}

func (k *portKeeper) yield() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.srv == nil || k.gone {
		return nil, errors.New("Dieser Prozess bedient den Port nicht")
	}
	data, err := k.ws.Handover(func() { k.srv.Close() })
	if err != nil {
		return nil, err
	}
	k.gone = true
	log.Print("Anmeldebildschirm: Agent des Benutzers übernimmt")
	if k.quit != nil {
		time.AfterFunc(500*time.Millisecond, k.quit) // Antwort noch zustellen
	}
	return data, nil
}

// listenOrTakeOver öffnet den Port. Ist er belegt, wird der Agent am Anmeldebildschirm um Übergabe gebeten.
func listenOrTakeOver(addr string, limit time.Duration, ws *web.Server) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	asked := requestPort == nil
	var next time.Time
	for end := time.Now().Add(limit); err != nil && time.Now().Before(end); {
		if !asked && time.Now().After(next) {
			next = time.Now().Add(time.Second)
			if data, rerr := requestPort(); rerr == nil {
				asked = true
				if n, aerr := ws.Sessions().Adopt(data); aerr != nil {
					log.Printf("Übergabe vom Anmeldebildschirm: %v", aerr)
				} else {
					log.Printf("Port vom Anmeldebildschirm übernommen, %d Sitzungen laufen weiter", n)
				}
			}
		}
		if ln, err = net.Listen("tcp", addr); err != nil {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return ln, err
}
