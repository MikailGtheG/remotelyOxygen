package auth

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

// fakeAD: ein kleines Verzeichnis über TLS mit einem Konto „anna“ (Kennwort geheim) in der Gruppe Ansicht.
func fakeAD(t *testing.T) config.AD {
	t.Helper()
	ts := httptest.NewTLSServer(http.NotFoundHandler()) // nur für ein Zertifikat auf 127.0.0.1
	t.Cleanup(ts.Close)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: ts.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveAD(c)
		}
	}()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	return config.AD{Enabled: true, Server: ln.Addr().String(), Domain: "firma.local", AdminGroup: "Admins",
		ViewGroup: "CN=Ansicht,DC=firma,DC=local", CACert: string(ca)}
}

func serveAD(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	for {
		head := make([]byte, 2)
		if _, err := io.ReadFull(r, head); err != nil {
			return
		}
		n := int(head[1])
		if n >= 128 {
			l := make([]byte, n&0x7f)
			io.ReadFull(r, l)
			n = 0
			for _, x := range l {
				n = n<<8 | int(x)
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		msg, _ := berList(body)
		id, op := int(msg[0].body[0]), msg[1]
		p, _ := berList(op.body)
		reply := func(o []byte) { c.Write(ber(0x30, berInt(0x02, id), o)) }
		result := func(tag byte, code int) { reply(ber(tag, berInt(0x0a, code), berStr(0x04, ""), berStr(0x04, ""))) }
		entry := func(dn string) { reply(ber(0x64, berStr(0x04, dn), ber(0x30))) }
		switch op.tag {
		case 0x60:
			if string(p[1].body) == "anna@firma.local" && string(p[2].body) == "geheim" {
				result(0x61, 0)
			} else {
				result(0x61, 49)
			}
		case 0x63:
			base, filter := string(p[0].body), string(p[6].body)
			switch {
			case base == "CN=Anna,DC=firma,DC=local": // Mitgliedschaft
				if strings.Contains(filter, "CN=Ansicht") {
					entry(base)
				}
			case strings.Contains(filter, "anna"):
				entry("CN=Anna,DC=firma,DC=local")
			case strings.Contains(filter, "Admins"):
				entry("CN=Admins,DC=firma,DC=local")
			}
			result(0x65, 0)
		}
	}
}

func TestADLogin(t *testing.T) {
	cfg := fakeAD(t)
	ctx := context.Background()
	for _, account := range []string{"anna", "anna@firma.local", `FIRMA\anna`} {
		name, role, err := ADLogin(ctx, cfg, account, "geheim")
		if err != nil || role != config.RoleView || name != "anna@firma.local" {
			t.Fatalf("%s: %q %q %v", account, name, role, err)
		}
	}
	for _, c := range [][2]string{{"anna", "falsch"}, {"anna", ""}, {"anna@andere.de", "geheim"}, {"an*", "geheim"}, {"", "geheim"}} {
		if _, _, err := ADLogin(ctx, cfg, c[0], c[1]); !errors.Is(err, ErrCredentials) {
			t.Fatalf("%q/%q: %v", c[0], c[1], err)
		}
	}
	untrusted := cfg
	untrusted.CACert = ""
	if _, _, err := ADLogin(ctx, untrusted, "anna", "geheim"); err == nil || errors.Is(err, ErrCredentials) {
		t.Fatalf("unbekanntes Zertifikat angenommen: %v", err)
	}
}
