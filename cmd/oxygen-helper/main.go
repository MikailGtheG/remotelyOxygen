// oxygen-helper: lokaler Helfer für die Weboberfläche von remotelyOxygen (ersetzt das ActiveX-Steuerelement
// von RemotelyAnywhere). Läuft mit den Rechten des angemeldeten Benutzers und nur auf 127.0.0.1.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/helper"
)

var version = "0.4.0-dev"

// approve und runUI kommen je nach Plattform (Windows: Fenster und Infobereich).
var (
	approve = func(origin string) bool { return false }
	runUI   = func(s *helper.Server, srv *http.Server) { log.Fatal(srv.Serve(listener)) }
)

var listener net.Listener

func dataDir() string {
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		return filepath.Join(d, "remotelyOxygen")
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "remotelyOxygen")
	}
	return "."
}

func who() (string, string) {
	host, _ := os.Hostname()
	user := os.Getenv("USERNAME")
	if d := os.Getenv("USERDOMAIN"); d != "" && user != "" {
		user = d + `\` + user
	}
	if user == "" {
		user = os.Getenv("USER")
	}
	return host, user
}

func main() {
	port := flag.Int("port", helper.Port, "Port auf 127.0.0.1")
	dir := flag.String("data", dataDir(), "Ordner für die Kopplungen")
	flag.Parse()

	s, err := helper.New(*dir, version)
	if err != nil {
		log.Fatalf("Helfer: %v", err)
	}
	s.Approve = approve
	s.Who = who
	listener, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) || isAddrInUse(err) {
			fmt.Fprintln(os.Stderr, "Der Oxygen-Helfer läuft bereits.")
			os.Exit(0)
		}
		log.Fatalf("Port %d: %v", *port, err)
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	log.Printf("remotelyOxygen-Helfer %s auf http://127.0.0.1:%d", version, *port)
	runUI(s, srv)
}
