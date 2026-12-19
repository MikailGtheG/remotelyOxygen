//go:build oxyfake && !windows

package main

import (
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

// Test-Build: ein nachgebildeter Benutzer am Rechner liest jede Nachricht und antwortet kurz.
func init() {
	attachLocalChat = func(ws *web.Server) {
		hub := ws.Chat()
		hub.SetLocal(`TEST\benutzer`, true)
		hub.OnRemote(func() {
			go func() {
				time.Sleep(400 * time.Millisecond)
				hub.MarkReadLocal(hub.Last())
				time.Sleep(300 * time.Millisecond)
				_, _ = hub.SendLocal("Verstanden, danke!")
			}()
		})
	}
}
