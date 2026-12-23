//go:build windows && (amd64 || arm64)

package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/helper"
	"github.com/MikailGtheG/remotelyOxygen/internal/helperui"
)

// Der Dienst startet diesen Modus mit dem eingeschränkten interaktiven Token.
// Es werden weder Agentenkonfiguration noch Systemschlüssel geladen.
func init() {
	runHelper = serveHelper
	if len(os.Args) >= 2 && (os.Args[1] == "-session" || os.Args[1] == "-helper") {
		if os.Args[1] == "-session" {
			listenWait = 20 * time.Second
			os.Args = append(os.Args[:1], os.Args[2:]...)
		}
		go watchService()
	}
}

func serveHelper() {
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		log.Fatal("Kein lokales Benutzerprofil für den Oxygen-Helfer")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(helper.Port)))
	if err != nil {
		log.Fatalf("Oxygen-Helfer: %v", err)
	}
	s, err := helper.New(filepath.Join(dir, "remotelyOxygen"), version)
	if err != nil {
		log.Fatalf("Helferkopplungen: %v", err)
	}
	s.Approve, s.Who = helperui.Approve, helperui.Who
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	helperui.Run(s, srv, ln)
}
