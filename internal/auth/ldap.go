package auth

// Anmeldung an einem Active Directory, unabhängig davon, ob der Rechner selbst in der Domäne ist.
// Nur verschlüsselt (LDAPS oder StartTLS) mit geprüftem Zertifikat. Der Benutzer bindet mit seinem eigenen
// Kennwort, ein Dienstkonto gibt es nicht. Filter werden als BER-Struktur gebaut, nie aus Text
// zusammengesetzt; Benutzereingaben können die Suche deshalb nicht verändern.

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
	"unicode"

	"github.com/MikailGtheG/remotelyOxygen/internal/config"
)

const (
	ldapTimeout    = 10 * time.Second
	ldapMaxMessage = 1 << 20
	ldapStartTLS   = "1.3.6.1.4.1.1466.20037"
	adInChain      = "1.2.840.113556.1.4.1941" // verschachtelte Gruppen
)

// ErrCredentials: Name oder Kennwort falsch (oder Konto gesperrt, abgelaufen).
var ErrCredentials = errors.New("Anmeldedaten abgelehnt")

// ------------------------------------------------------------------ BER

func ber(tag byte, parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := []byte{tag}
	if n < 128 {
		out = append(out, byte(n))
	} else {
		var l []byte
		for v := n; v > 0; v >>= 8 {
			l = append([]byte{byte(v)}, l...)
		}
		out = append(append(out, 0x80|byte(len(l))), l...)
	}
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func berStr(tag byte, s string) []byte { return ber(tag, []byte(s)) }

func berInt(tag byte, v int) []byte {
	b := []byte{byte(v)}
	for v >>= 8; v > 0; v >>= 8 {
		b = append([]byte{byte(v)}, b...)
	}
	if b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}
	return ber(tag, b)
}

type berVal struct {
	tag  byte
	body []byte
}

// berNext zerlegt das erste Element von b.
func berNext(b []byte) (v berVal, rest []byte, err error) {
	bad := errors.New("LDAP: unlesbare Antwort")
	if len(b) < 2 {
		return v, nil, bad
	}
	n, at := int(b[1]), 2
	if n >= 128 {
		count := n & 0x7f
		if count == 0 || count > 3 || len(b) < 2+count {
			return v, nil, bad
		}
		n = 0
		for _, c := range b[2 : 2+count] {
			n = n<<8 | int(c)
		}
		at += count
	}
	if n > len(b)-at {
		return v, nil, bad
	}
	return berVal{b[0], b[at : at+n]}, b[at+n:], nil
}

func berList(b []byte) (out []berVal, err error) {
	for len(b) > 0 {
		var v berVal
		if v, b, err = berNext(b); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ------------------------------------------------------------------ Verbindung

type ldapConn struct {
	c  net.Conn
	r  *bufio.Reader
	id int
}

func (l *ldapConn) send(op []byte) error {
	l.id++
	_, err := l.c.Write(ber(0x30, berInt(0x02, l.id), op))
	return err
}

// read liefert die nächste Antwort auf die laufende Anfrage.
func (l *ldapConn) read() (berVal, error) {
	head, err := l.r.Peek(2)
	if err != nil {
		return berVal{}, err
	}
	n, at := int(head[1]), 2
	if n >= 128 {
		count := n & 0x7f
		if head, err = l.r.Peek(2 + count); err != nil || count == 0 || count > 3 {
			return berVal{}, errors.New("LDAP: unlesbare Antwort")
		}
		n = 0
		for _, c := range head[2:] {
			n = n<<8 | int(c)
		}
		at += count
	}
	if n > ldapMaxMessage {
		return berVal{}, errors.New("LDAP: Antwort zu groß")
	}
	msg := make([]byte, at+n)
	if _, err := io.ReadFull(l.r, msg); err != nil {
		return berVal{}, err
	}
	v, _, err := berNext(msg)
	if err != nil {
		return v, err
	}
	parts, err := berList(v.body)
	if err != nil || len(parts) < 2 || parts[0].tag != 0x02 || len(parts[0].body) != 1 || int(parts[0].body[0]) != l.id {
		return v, errors.New("LDAP: unerwartete Antwort")
	}
	return parts[1], nil
}

// result prüft den Ergebniscode einer Antwort.
func ldapResult(v berVal, tag byte) error {
	p, err := berList(v.body)
	if err != nil || v.tag != tag || len(p) < 3 || len(p[0].body) != 1 {
		return errors.New("LDAP: unerwartete Antwort")
	}
	switch code := p[0].body[0]; code {
	case 0:
		return nil
	case 49: // invalidCredentials; AD nennt den Grund in der Meldung (z. B. data 775 = gesperrt)
		return fmt.Errorf("%w (%s)", ErrCredentials, strings.TrimRight(string(p[2].body), "\x00"))
	default:
		return fmt.Errorf("LDAP-Fehler %d: %s", code, strings.TrimRight(string(p[2].body), "\x00"))
	}
}

func dialLDAP(ctx context.Context, cfg config.AD) (*ldapConn, error) {
	host, port, startTLS := cfg.Endpoint()
	tc := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if cfg.CACert != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(cfg.CACert)) {
			return nil, errors.New("CA-Zertifikat ist kein gültiges PEM")
		}
		tc.RootCAs = pool
	}
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("Domänencontroller nicht erreichbar: %w", err)
	}
	deadline, _ := ctx.Deadline()
	_ = raw.SetDeadline(deadline)
	l := &ldapConn{c: raw, r: bufio.NewReader(raw)}
	if startTLS {
		if err = l.send(ber(0x77, berStr(0x80, ldapStartTLS))); err == nil {
			var v berVal
			if v, err = l.read(); err == nil {
				err = ldapResult(v, 0x78)
			}
		}
		if err == nil && l.r.Buffered() > 0 {
			err = errors.New("LDAP: Daten vor der Verschlüsselung") // untergeschobene Antworten
		}
		if err != nil {
			raw.Close()
			return nil, fmt.Errorf("StartTLS: %w", err)
		}
	}
	tlsConn := tls.Client(raw, tc)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, fmt.Errorf("TLS zum Domänencontroller: %w", err)
	}
	l.c, l.r = tlsConn, bufio.NewReader(tlsConn)
	return l, nil
}

func (l *ldapConn) bind(name, password string) error {
	if err := l.send(ber(0x60, berInt(0x02, 3), berStr(0x04, name), berStr(0x80, password))); err != nil {
		return err
	}
	v, err := l.read()
	if err != nil {
		return err
	}
	return ldapResult(v, 0x61)
}

func fEqual(attr, value string) []byte { return ber(0xa3, berStr(0x04, attr), berStr(0x04, value)) }

func fInChain(attr, dn string) []byte {
	return ber(0xa9, berStr(0x81, adInChain), berStr(0x82, attr), berStr(0x83, dn))
}

func fAnd(f ...[]byte) []byte { return ber(0xa0, f...) }

// search liefert die DNs der Treffer (höchstens 2: mehr braucht keine Abfrage).
func (l *ldapConn) search(base string, scope int, filter []byte) ([]string, error) {
	op := ber(0x63, berStr(0x04, base), berInt(0x0a, scope), berInt(0x0a, 0), berInt(0x02, 2), berInt(0x02, 10),
		ber(0x01, []byte{0}), filter, ber(0x30, berStr(0x04, "1.1"))) // 1.1: keine Attribute
	if err := l.send(op); err != nil {
		return nil, err
	}
	var out []string
	for range 1000 {
		v, err := l.read()
		if err != nil {
			return nil, err
		}
		switch v.tag {
		case 0x64:
			p, err := berList(v.body)
			if err != nil || len(p) < 1 {
				return nil, errors.New("LDAP: unlesbarer Treffer")
			}
			out = append(out, string(p[0].body))
		case 0x73: // Verweise auf andere Verzeichnisse folgen wir nicht
		default:
			return out, ldapResult(v, 0x65)
		}
	}
	return nil, errors.New("LDAP: zu viele Antworten")
}

// ------------------------------------------------------------------ Anmeldung

// ADAccount zerlegt die Eingabe („name“, „name@domäne“, „DOMÄNE\name“) und prüft, ob sie zu diesem
// Verzeichnis passt. explicit: die Eingabe nennt die Domäne selbst.
func ADAccount(cfg config.AD, account string) (user string, explicit bool, err error) {
	user = strings.TrimSpace(account)
	domain := ""
	if d, u, ok := strings.Cut(user, `\`); ok {
		domain, user = d, u
	} else if u, d, ok := strings.Cut(user, "@"); ok {
		user, domain = u, d
	}
	short, _, _ := strings.Cut(cfg.Domain, ".")
	if domain != "" && !strings.EqualFold(domain, cfg.Domain) && !strings.EqualFold(domain, short) {
		return "", false, ErrCredentials
	}
	if user == "" || len(user) > 104 || strings.ContainsAny(user, `\/"[]:;|=,+*?<>@`) || strings.IndexFunc(user, unicode.IsControl) >= 0 {
		return "", false, ErrCredentials
	}
	return user, domain != "", nil
}

// ADLogin prüft Name und Kennwort und liefert Anzeigename und Rolle ("" = angemeldet, aber in keiner der
// beiden Gruppen).
func ADLogin(ctx context.Context, cfg config.AD, account, password string) (name, role string, err error) {
	user, _, err := ADAccount(cfg, account)
	// Ein leeres Kennwort wäre für LDAP eine anonyme Bindung und würde „gelingen“.
	if err != nil || password == "" || len(password) > 512 {
		return "", "", ErrCredentials
	}
	ctx, cancel := context.WithTimeout(ctx, ldapTimeout)
	defer cancel()
	l, err := dialLDAP(ctx, cfg)
	if err != nil {
		return "", "", err
	}
	defer l.c.Close()
	upn := user + "@" + cfg.Domain
	if err := l.bind(upn, password); err != nil {
		return "", "", err
	}
	base := cfg.Base()
	dns, err := l.search(base, 2, fAnd(fEqual("objectClass", "user"), fEqual("sAMAccountName", user)))
	if err != nil {
		return "", "", err
	}
	if len(dns) != 1 {
		return "", "", errors.New("Konto im Suchbereich nicht gefunden (Base-DN prüfen)")
	}
	for _, g := range []struct{ group, role string }{{cfg.AdminGroup, config.RoleAdmin}, {cfg.ViewGroup, config.RoleView}} {
		if g.group == "" {
			continue
		}
		dn := g.group
		if !strings.Contains(dn, "=") { // Gruppenname statt DN
			found, err := l.search(base, 2, fAnd(fEqual("objectClass", "group"), fEqual("sAMAccountName", g.group)))
			if err != nil {
				return "", "", err
			}
			if len(found) != 1 {
				return "", "", fmt.Errorf("Gruppe %q nicht gefunden", g.group)
			}
			dn = found[0]
		}
		member, err := l.search(dns[0], 0, fInChain("memberOf", dn))
		if err != nil {
			return "", "", err
		}
		if len(member) == 1 {
			return upn, g.role, nil
		}
	}
	return upn, "", nil
}
