// oxygen-server stellt die zentrale, schreibgeschützte Geräteübersicht bereit.
package main

import (
	"flag"
	"log"

	"github.com/MikailGtheG/remotelyOxygen/internal/inventory"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:2443", "HTTPS-Adresse")
	cert := flag.String("cert", "server.pem", "Serverzertifikat")
	key := flag.String("key", "server-key.pem", "Privater Schlüssel")
	ca := flag.String("ca", "ca.pem", "CA der Geräte und Leser")
	reg := flag.String("registry", "inventory.json", "Geräte, Gruppen und Lesezugriffe")
	flag.Parse()
	log.Fatal(inventory.Listen(*listen, *cert, *key, *ca, *reg))
}
