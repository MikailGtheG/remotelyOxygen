package web

import (
	"sync/atomic"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/remote"
)

type switchDisplay struct {
	stubDesktop
	on atomic.Bool
}

func (d *switchDisplay) Screens() (int, int, int, int) {
	if d.on.Load() {
		return d.stubDesktop.Screens()
	}
	return 0, 0, 0, 0
}

func TestDisplayReconnect(t *testing.T) {
	e := newEnv(t, nil)
	d := new(switchDisplay)
	e.srv.remote = remote.New(d)
	c := e.client()
	c.login(t, "admin", "richtig-123")
	if c.req("GET", "/api/remote/stream", "", "", false).StatusCode != 503 {
		t.Fatal("Bei fehlender Anzeige darf kein Bildstrom starten")
	}
	for _, on := range []bool{false, true, false} {
		d.on.Store(on)
		var me struct {
			Features struct {
				Remote           bool
				DisplayAvailable bool
			}
		}
		if c.json("GET", "/api/me", "", &me) != 200 || me.Features.Remote != on || me.Features.DisplayAvailable != on {
			t.Fatal("Anzeigestatus falsch", on)
		}
	}
}
