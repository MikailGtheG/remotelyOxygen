package inventory

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func identity(t *testing.T, id int64, ca *x509.CertPool) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spec := &x509.Certificate{SerialNumber: big.NewInt(id), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	raw, err := x509.CreateCertificate(rand.Reader, spec, spec, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	ca.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key, Leaf: leaf}
}

func TestInventoryTLS(t *testing.T) {
	ca := x509.NewCertPool()
	device, reader, unknown := identity(t, 1, ca), identity(t, 2, ca), identity(t, 3, ca)
	reg := Registry{Devices: map[string]Device{fingerprint(device.Leaf): {"PC01", "Labor"}}, Readers: []string{fingerprint(reader.Leaf)}}
	s, err := New(reg)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	s.now = func() time.Time { return clock }
	ts := httptest.NewUnstartedServer(s)
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientCAs: ca, ClientAuth: tls.RequireAndVerifyClientCert}
	ts.StartTLS()
	defer ts.Close()
	client := func(cert tls.Certificate) *http.Client {
		tr := ts.Client().Transport.(*http.Transport).Clone()
		tr.TLSClientConfig.Certificates = []tls.Certificate{cert}
		return &http.Client{Transport: tr, Timeout: 3 * time.Second}
	}
	body := []byte(`{"version":"0.2.0","platform":"windows-amd64"}`)
	for _, cert := range []tls.Certificate{reader, unknown} {
		if send(context.Background(), client(cert), ts.URL+ReportPath, body) == nil {
			t.Fatal("Unregistrierter Absender akzeptiert")
		}
	}
	d := client(device)
	if err := send(context.Background(), d, ts.URL+ReportPath, body); err != nil {
		t.Fatal(err)
	}
	if send(context.Background(), d, ts.URL+ReportPath, []byte(`{"name":"PC02","version":"0.2.0","platform":"linux-amd64"}`)) == nil {
		t.Fatal("Fremde Identität akzeptiert")
	}
	r, err := d.Get(ts.URL + ListPath)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatal("Gerät darf Übersicht lesen")
	}
	r, err = client(reader).Get(ts.URL + ListPath + "?group=Labor")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var list []Status
	if json.NewDecoder(r.Body).Decode(&list) != nil || len(list) != 1 || !list[0].Online || list[0].Name != "PC01" {
		t.Fatal(list)
	}
	if len(s.list("andere")) != 0 {
		t.Fatal("Gruppenfilter")
	}
	s.mu.Lock()
	v := s.latest[fingerprint(device.Leaf)]
	stale := clock.Add(-4 * time.Minute)
	v.Seen = &stale
	s.latest[fingerprint(device.Leaf)] = v
	s.mu.Unlock()
	if s.list("")[0].Online {
		t.Fatal("Veraltete Meldung als aktuell gewertet")
	}
}

func TestPolicy(t *testing.T) {
	dev, reader := strings.Repeat("a", 64), strings.Repeat("b", 64)
	reg := Registry{Devices: map[string]Device{dev: {"PC01", "Labor"}}, Readers: []string{dev}}
	if _, err := New(reg); err == nil {
		t.Fatal("Doppelrolle")
	}
	path := filepath.Join("..", "..", "release", "v0.2.0", "manifest.json")
	reg.Readers = []string{reader}
	reg.Targets = map[string]string{"Labor": path}
	s, err := New(reg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.latest[dev] = Status{Report: Report{"0.1.0", "linux-amd64"}, Seen: &now}
	if v := s.list("")[0]; v.State != "älter" || v.Target != "0.2.0" {
		t.Fatal(v)
	}
	bad := filepath.Join(t.TempDir(), "manifest.json")
	os.WriteFile(bad, []byte("{}"), 0o600)
	os.WriteFile(bad+".sig", bytes.Repeat([]byte("a"), 88), 0o600)
	reg.Targets["Labor"] = bad
	if _, err := New(reg); err == nil {
		t.Fatal("Unsichere Zielversion")
	}
}
