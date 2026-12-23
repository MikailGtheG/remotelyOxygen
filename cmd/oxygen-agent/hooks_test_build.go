//go:build oxyfake

package main

// Nur im Test-Build (go build -tags oxyfake): Test-Konten aus OXY_TEST_USERS und ein OIDC-Client,
// der selbstsignierte Test-Anbieter akzeptiert. Nie in Releases.

import (
	"crypto/tls"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/desktop"
	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

// OXY_TEST_USERS="admin:passwort:S-1-5-32-544;gast:passwort:S-1-5-21-9"
var testSwitches func(desktop.Desktop) // siehe handover_fake.go

func testHooks(o *web.Options) {
	if testSwitches != nil {
		testSwitches(o.Desktop)
	}
	o.SignIn = o.SignIn || os.Getenv("OXY_TEST_SIGNIN") == "1" // Oberfläche des Anmeldebildschirms prüfen
	if k := os.Getenv("OXY_TEST_PROMPT"); k != "" {
		if d, ok := o.Desktop.(interface {
			SetPrompt(desktop.CredentialPrompt)
		}); ok {
			d.SetPrompt(desktop.CredentialPrompt{Kind: k, Ready: k == "password"})
		}
	}
	spec := os.Getenv("OXY_TEST_USERS")
	if spec == "" {
		return
	}
	log.Print("WARNUNG: Test-Build mit Test-Konten")
	users := map[string][2]string{}
	for _, u := range strings.Split(spec, ";") {
		if p := strings.SplitN(u, ":", 3); len(p) == 3 {
			users[p[0]] = [2]string{p[1], p[2]}
		}
	}
	o.Password = func(account, pw string) (string, []string, error) {
		if u, ok := users[account]; ok && u[0] == pw {
			return `TEST\` + strings.TrimPrefix(account, `TEST\`), []string{u[1]}, nil
		}
		return "", nil, errors.New("falsch")
	}
}

func oidcHTTPClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: os.Getenv("OXY_TEST_INSECURE_OIDC") == "1"}}}
}
