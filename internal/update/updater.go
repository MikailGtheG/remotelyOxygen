package update

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Settings entspricht dem Abschnitt "update" in config.json.
type Settings struct {
	Mode           string `json:"mode,omitempty"`            // auto (Standard), download, off
	Channel        string `json:"channel,omitempty"`         // stable (Standard), beta
	ManifestURL    string `json:"manifest_url,omitempty"`    // leer: GitHub-Release des Projekts
	Window         string `json:"window,omitempty"`          // Wartungsfenster für automatische Installation, z. B. "03:00-05:00"
	IntervalHours  int    `json:"interval_hours,omitempty"`  // Prüfintervall, Standard 6
	TLSFingerprint string `json:"tls_fingerprint,omitempty"` // SHA-256 des Zertifikats eines eigenen Spiegels (selbstsigniert)
	Mirror         bool   `json:"mirror,omitempty"`          // geprüfte Releases unter /updates/ für andere Agenten anbieten
	PublicKey      string `json:"public_key,omitempty"`      // nur für eigene Builds mit eigenem Schlüssel
	TaskName       string `json:"task_name,omitempty"`       // Windows: Name der geplanten Aufgabe (Standard remotelyOxygen)
}

const DefaultManifestURL = "https://github.com/MikailGtheG/remotelyOxygen/releases/latest/download/manifest.json"

func (s Settings) withDefaults() Settings {
	if s.Mode == "" {
		s.Mode = "auto"
	}
	if s.Channel == "" {
		s.Channel = "stable"
	}
	if s.ManifestURL == "" {
		s.ManifestURL = DefaultManifestURL
	}
	if s.Window == "" {
		s.Window = "03:00-05:00"
	}
	if s.IntervalHours <= 0 {
		s.IntervalHours = 6
	}
	if s.TaskName == "" {
		s.TaskName = "remotelyOxygen"
	}
	return s
}

// Validate prüft die Einstellungen (vor dem Speichern über die Oberfläche).
func (s Settings) Validate() error {
	switch s.Mode {
	case "", "auto", "download", "off":
	default:
		return errors.New("update.mode: auto, download oder off")
	}
	switch s.Channel {
	case "", "stable", "beta":
	default:
		return errors.New("update.channel: stable oder beta")
	}
	if s.ManifestURL != "" {
		u, err := url.Parse(s.ManifestURL)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("update.manifest_url muss eine https-Adresse sein")
		}
	}
	if s.Window != "" {
		if _, _, err := parseWindow(s.Window); err != nil {
			return err
		}
	}
	if s.TLSFingerprint != "" {
		if _, err := parseFingerprint(s.TLSFingerprint); err != nil {
			return err
		}
	}
	if s.IntervalHours < 0 || s.IntervalHours > 24*7 {
		return errors.New("update.interval_hours: 1–168")
	}
	return nil
}

// Platform: Schlüssel im Manifest, z. B. "windows-amd64".
func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// State wird in <data>/update/state.json gespeichert.
type State struct {
	AgentID    string     `json:"agent_id"`
	LastCheck  time.Time  `json:"last_check,omitempty"`
	LastError  string     `json:"last_error,omitempty"`
	Available  *Manifest  `json:"available,omitempty"`
	Downloaded string     `json:"downloaded,omitempty"` // Version, deren Datei geprüft bereitliegt
	Pending    *Pending   `json:"pending,omitempty"`
	History    []HistItem `json:"history,omitempty"`
}

type Pending struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Exe      string    `json:"exe"`
	Since    time.Time `json:"since"`
	Attempts int       `json:"attempts"`
}

type HistItem struct {
	Time   time.Time `json:"time"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Result string    `json:"result"` // installiert, zurückgerollt, fehlgeschlagen
	Detail string    `json:"detail,omitempty"`
}

// Updater prüft, lädt, installiert und spiegelt Updates.
type Updater struct {
	mu       sync.Mutex
	dir      string
	version  string
	set      Settings
	st       State
	busy     bool
	Audit    func(action string, detail map[string]string)
	Restart  func() // nach erfolgreichem Austausch der Programmdatei (Standard: restart())
	client   *http.Client
	setMu    sync.Mutex
	stopLoop chan struct{}
}

func New(dataDir, version string, s Settings) (*Updater, error) {
	u := &Updater{dir: filepath.Join(dataDir, "update"), version: strings.TrimPrefix(version, "v"), stopLoop: make(chan struct{})}
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return nil, err
	}
	u.st = loadState(u.dir)
	if u.st.AgentID == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		u.st.AgentID = hex.EncodeToString(b)
		_ = u.saveLocked()
	}
	u.Audit = func(string, map[string]string) {}
	u.Restart = func() { restart(u.Status().Settings.TaskName) }
	u.Apply(s)
	return u, nil
}

// Apply übernimmt geänderte Einstellungen.
func (u *Updater) Apply(s Settings) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.set = s.withDefaults()
	u.client = newClient(u.set.TLSFingerprint)
}

func newClient(pin string) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if fp, err := parseFingerprint(pin); err == nil && pin != "" {
		// Eigener Spiegel mit selbstsigniertem Zertifikat: genau dieses Zertifikat akzeptieren.
		tr.TLSClientConfig.InsecureSkipVerify = true
		tr.TLSClientConfig.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("kein Zertifikat")
			}
			if sum := sha256.Sum256(raw[0]); !bytes.Equal(sum[:], fp) {
				return errors.New("Zertifikat des Update-Spiegels passt nicht zum hinterlegten Fingerabdruck")
			}
			return nil
		}
	}
	return &http.Client{Transport: tr, Timeout: 30 * time.Minute,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 5 || r.URL.Scheme != "https" {
				return errors.New("Weiterleitung abgelehnt")
			}
			return nil
		}}
}

func parseFingerprint(s string) ([]byte, error) {
	h := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(s))
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 32 {
		return nil, errors.New("tls_fingerprint: SHA-256 als Hex (64 Zeichen, Doppelpunkte erlaubt)")
	}
	return b, nil
}

func parseWindow(w string) (from, to int, err error) {
	var h1, m1, h2, m2 int
	if _, e := fmt.Sscanf(w, "%d:%d-%d:%d", &h1, &m1, &h2, &m2); e != nil || h1 > 23 || h2 > 24 || m1 > 59 || m2 > 59 || h1 < 0 || h2 < 0 || m1 < 0 || m2 < 0 {
		return 0, 0, errors.New("update.window: Format HH:MM-HH:MM")
	}
	return h1*60 + m1, h2*60 + m2, nil
}

// InWindow: liegt t im Wartungsfenster (auch über Mitternacht, z. B. 22:00-04:00)?
func InWindow(w string, t time.Time) bool {
	from, to, err := parseWindow(w)
	if err != nil {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if from <= to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

// Eligible: gestaffelte Verteilung – jeder Agent landet stabil in einem Bereich 0–99 (aus Agent-ID und Version).
func Eligible(agentID, version string, rollout int) bool {
	sum := sha256.Sum256([]byte(agentID + "|" + version))
	return int(sum[0])%100 < rollout
}

func loadState(dir string) State {
	var st State
	if b, err := os.ReadFile(filepath.Join(dir, "state.json")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (u *Updater) saveLocked() error { return saveState(u.dir, &u.st) }

func saveState(dir string, st *State) error {
	if len(st.History) > 20 {
		st.History = st.History[len(st.History)-20:]
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := filepath.Join(dir, "state.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "state.json"))
}

// Status für die Oberfläche.
type Status struct {
	Version   string     `json:"version"`
	Platform  string     `json:"platform"`
	Settings  Settings   `json:"settings"`
	AgentID   string     `json:"agent_id"`
	LastCheck time.Time  `json:"last_check,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	Available *Manifest  `json:"available,omitempty"`
	Newer     bool       `json:"newer"`
	Eligible  bool       `json:"eligible"`
	Ready     bool       `json:"ready"`
	Busy      bool       `json:"busy"`
	InWindow  bool       `json:"in_window"`
	Signed    bool       `json:"signed"`
	History   []HistItem `json:"history,omitempty"`
}

func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := Status{Version: u.version, Platform: Platform(), Settings: u.set, AgentID: u.st.AgentID, LastCheck: u.st.LastCheck,
		LastError: u.st.LastError, Available: u.st.Available, Busy: u.busy, InWindow: InWindow(u.set.Window, time.Now()),
		Signed: u.set.PublicKey != "" || PublicKey != "", History: append([]HistItem(nil), u.st.History...)}
	if m := u.st.Available; m != nil {
		s.Newer = Compare(m.Version, u.version) > 0
		s.Eligible = Eligible(u.st.AgentID, m.Version, m.Rollout)
		s.Ready = u.st.Downloaded == m.Version
	}
	return s
}

func (u *Updater) get(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "remotelyOxygen/"+u.version)
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", rawURL, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("Antwort zu groß")
	}
	return b, err
}

func resolve(manifestURL string, f File) (string, error) {
	if f.URL != "" {
		return f.URL, nil
	}
	u, err := url.Parse(manifestURL)
	if err != nil {
		return "", err
	}
	u.Path = path.Join(path.Dir(u.Path), f.Name)
	u.RawQuery = ""
	return u.String(), nil
}

// Check lädt und prüft das Manifest. Nur Releases des eingestellten Kanals zählen (Kanal beta nimmt auch stable).
func (u *Updater) Check(ctx context.Context) (*Manifest, error) {
	u.mu.Lock()
	set := u.set
	u.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	data, err := u.get(ctx, set.ManifestURL, MaxManifest)
	var sig []byte
	if err == nil {
		sig, err = u.get(ctx, set.ManifestURL+".sig", 1024)
	}
	var m *Manifest
	if err == nil {
		m, err = Verify(data, sig, set.PublicKey)
	}
	if err == nil && set.Channel == "stable" && m.Channel != "stable" {
		err = fmt.Errorf("Release %s gehört zum Kanal %q", m.Version, m.Channel)
	}
	u.mu.Lock()
	u.st.LastCheck = time.Now().UTC()
	if err != nil {
		u.st.LastError = err.Error()
	} else {
		u.st.LastError = ""
		u.st.Available = m
		_ = os.WriteFile(filepath.Join(u.dir, "manifest.json"), data, 0o600)
		_ = os.WriteFile(filepath.Join(u.dir, "manifest.json.sig"), sig, 0o600)
	}
	_ = u.saveLocked()
	u.mu.Unlock()
	return m, err
}

// Download lädt die Datei für diese Plattform (bei Spiegel-Betrieb alle) und prüft Hash und Größe.
func (u *Updater) Download(ctx context.Context, m *Manifest) error {
	u.mu.Lock()
	set := u.set
	u.mu.Unlock()
	plats := []string{Platform()}
	if set.Mirror {
		plats = plats[:0]
		for p := range m.Files {
			plats = append(plats, p)
		}
	}
	for _, p := range plats {
		f, ok := m.Files[p]
		if !ok {
			if p == Platform() {
				return fmt.Errorf("Release %s enthält nichts für %s", m.Version, p)
			}
			continue
		}
		dst := filepath.Join(u.dir, f.Name)
		if sum, n, err := FileSHA256(dst); err == nil && sum == f.SHA256 && n == f.Size {
			continue // schon vorhanden
		}
		if err := u.fetch(ctx, set.ManifestURL, f, dst); err != nil {
			return err
		}
	}
	u.mu.Lock()
	u.st.Downloaded = m.Version
	_ = u.saveLocked()
	u.mu.Unlock()
	u.Audit("update.download", map[string]string{"version": m.Version})
	return nil
}

func (u *Updater) fetch(ctx context.Context, manifestURL string, f File, dst string) error {
	src, err := resolve(manifestURL, f)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "remotelyOxygen/"+u.version)
	resp, err := u.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", f.Name, resp.StatusCode)
	}
	tmp, err := os.CreateTemp(u.dir, ".dl-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, f.Size+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("%s: Prüfsumme oder Größe stimmt nicht – Download verworfen", f.Name)
	}
	return os.Rename(tmp.Name(), dst)
}

// Install tauscht die laufende Programmdatei gegen die geprüfte neue aus und startet neu.
// Die alte Datei bleibt als .old liegen, bis die neue Version 2 Minuten stabil läuft (Rollback).
func (u *Updater) Install(ctx context.Context) error {
	return u.install(ctx, false)
}

func (u *Updater) install(ctx context.Context, auto bool) error {
	u.mu.Lock()
	if u.busy || u.st.Pending != nil {
		u.mu.Unlock()
		return errors.New("Update läuft bereits")
	}
	u.busy = true
	m := u.st.Available
	set := u.set
	u.mu.Unlock()
	defer func() { u.mu.Lock(); u.busy = false; u.mu.Unlock() }()
	if m == nil {
		return errors.New("kein Update verfügbar – erst prüfen")
	}
	// Der veränderbare lokale Zustand ist kein Signaturnachweis.
	data, err := os.ReadFile(filepath.Join(u.dir, "manifest.json"))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(u.dir, "manifest.json.sig"))
	if err != nil {
		return err
	}
	verified, err := Verify(data, sig, set.PublicKey)
	if err != nil {
		return err
	}
	if verified.Version != m.Version || (set.Channel == "stable" && verified.Channel != "stable") {
		return errors.New("Manifest geändert, bitte erneut prüfen")
	}
	m = verified
	if Compare(m.Version, u.version) <= 0 {
		return errors.New("Version " + m.Version + " ist nicht neuer")
	}
	if m.MinVersion != "" && Compare(u.version, m.MinVersion) < 0 {
		return fmt.Errorf("zuerst auf %s aktualisieren", m.MinVersion)
	}
	if err := u.Download(ctx, m); err != nil {
		return err
	}
	f := m.Files[Platform()]
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	u.mu.Lock()
	if set != u.set || (auto && (set.Mode != "auto" || !InWindow(set.Window, time.Now()) || !Eligible(u.st.AgentID, m.Version, m.Rollout))) {
		u.mu.Unlock()
		return errors.New("Update verschoben: Einstellungen, Rollout oder Zeitfenster geändert")
	}
	err = u.stageLocked(exe, m.Version, f)
	u.mu.Unlock()
	if err != nil {
		u.history(m.Version, "fehlgeschlagen", err.Error())
		return err
	}
	u.Audit("update.install", map[string]string{"from": u.version, "to": m.Version})
	log.Printf("Update %s → %s installiert, Neustart", u.version, m.Version)
	go func() { time.Sleep(time.Second); u.Restart() }()
	return nil
}

// Erst den Rückweg sichern, dann die laufende Datei austauschen.
func (u *Updater) stageLocked(exe, version string, f File) error {
	u.st.Pending = &Pending{From: u.version, To: version, Exe: exe, Since: time.Now().UTC()}
	if err := u.saveLocked(); err != nil {
		u.st.Pending = nil
		return fmt.Errorf("Rollback-Zustand nicht gespeichert: %w", err)
	}
	if err := swap(exe, filepath.Join(u.dir, f.Name), f.SHA256); err != nil {
		u.st.Pending = nil
		return errors.Join(err, u.saveLocked())
	}
	return nil
}

// swap: neue Datei neben die alte kopieren, prüfen, dann umbenennen (alte bleibt als .old).
func swap(exe, src, want string) error {
	next, old := exe+".new", exe+".old"
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(next, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if sum, _, e := FileSHA256(next); e != nil || sum != want {
			err = errors.New("neue Programmdatei beschädigt")
		}
	}
	if err != nil {
		os.Remove(next)
		return err
	}
	if err := clearOld(exe); err != nil {
		os.Remove(next)
		return err
	}
	if err := os.Rename(exe, old); err != nil {
		os.Remove(next)
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// clearOld macht den Namen .old frei. Der Oxygen-Helfer läuft aus derselben Programmdatei und kann nach
// einem Update noch die vorige Fassung ausführen. Windows lässt eine laufende Datei nicht löschen oder
// überschreiben, wohl aber umbenennen. Solche Reste (.old-…) räumt ein späterer Aufruf weg.
func clearOld(exe string) error {
	dir, prefix := filepath.Dir(exe), filepath.Base(exe)+".old-"
	if list, err := os.ReadDir(dir); err == nil {
		for _, e := range list {
			if strings.HasPrefix(e.Name(), prefix) && e.Type().IsRegular() {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	old := exe + ".old"
	err := os.Remove(old)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return os.Rename(old, old+"-"+strconv.FormatInt(time.Now().UnixNano(), 36))
}

func (u *Updater) history(to, result, detail string) {
	u.mu.Lock()
	u.st.History = append(u.st.History, HistItem{Time: time.Now().UTC(), From: u.version, To: to, Result: result, Detail: detail})
	_ = u.saveLocked()
	u.mu.Unlock()
}

// Boot muss ganz am Anfang von main laufen: Nach einem Update zählt es die Startversuche der neuen Version.
// Startet sie dreimal nicht stabil, wird die alte Programmdatei zurückgeholt und neu gestartet.
func Boot(dataDir, version, taskName string) {
	dir := filepath.Join(dataDir, "update")
	st := loadState(dir)
	p := st.Pending
	if p == nil || strings.TrimPrefix(version, "v") != p.To {
		return
	}
	p.Attempts++
	err := saveState(dir, &st)
	if err != nil {
		log.Printf("Startversuch nicht gespeichert, Rollback erforderlich: %v", err)
	}
	if err == nil && p.Attempts <= 3 {
		return
	}
	old := p.Exe + ".old"
	if _, err := os.Stat(old); err != nil {
		return
	}
	_ = os.Remove(p.Exe + ".bad")
	if err := os.Rename(p.Exe, p.Exe+".bad"); err != nil {
		log.Printf("Rollback nicht möglich: %v", err)
		return
	}
	if err := os.Rename(old, p.Exe); err != nil {
		log.Printf("Rollback fehlgeschlagen: %v", errors.Join(err, os.Rename(p.Exe+".bad", p.Exe)))
		return
	}
	st.History = append(st.History, HistItem{Time: time.Now().UTC(), From: p.From, To: p.To, Result: "zurückgerollt",
		Detail: "neue Version startete dreimal nicht stabil"})
	st.Pending = nil
	if err := saveState(dir, &st); err != nil {
		log.Printf("Rollback nicht protokolliert: %v", err)
	}
	log.Printf("Update %s → %s zurückgerollt", p.From, p.To)
	if taskName == "" {
		taskName = "remotelyOxygen"
	}
	restartFn(taskName)
}

// restartFn ist in Tests austauschbar.
var restartFn = restart

// Commit: Die neue Version läuft stabil – Rollback-Datei löschen, Ergebnis protokollieren.
func (u *Updater) Commit() {
	u.mu.Lock()
	p := u.st.Pending
	if p == nil || p.To != u.version {
		u.mu.Unlock()
		return
	}
	prev := u.st.History
	u.st.Pending = nil
	u.st.History = append(u.st.History, HistItem{Time: time.Now().UTC(), From: p.From, To: p.To, Result: "installiert"})
	if err := u.saveLocked(); err != nil {
		u.st.Pending, u.st.History = p, prev
		u.mu.Unlock()
		log.Printf("Bestätigung nicht gespeichert, Backup bleibt erhalten: %v", err)
		return
	}
	u.mu.Unlock()
	_ = clearOld(p.Exe)
	_ = os.Remove(p.Exe + ".bad")
	u.Audit("update.committed", map[string]string{"from": p.From, "to": p.To})
}

// Run: Hintergrundschleife. Prüft im eingestellten Intervall (mit Zufallsversatz, damit nicht alle Agenten
// gleichzeitig laden), lädt herunter und installiert bei mode=auto im Wartungsfenster.
func (u *Updater) Run(ctx context.Context) {
	stableAfter := time.NewTimer(2 * time.Minute)
	defer stableAfter.Stop()
	jitter := func(d time.Duration) time.Duration {
		b := make([]byte, 2)
		_, _ = rand.Read(b)
		return d + time.Duration(int(b[0])<<8|int(b[1]))%(10*60)*time.Second
	}
	inWindow := false
	next := time.Now().Add(jitter(time.Minute))
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stableAfter.C:
			u.Commit()
		case <-tick.C:
			u.mu.Lock()
			set := u.set
			u.mu.Unlock()
			now := time.Now()
			open := set.Mode == "auto" && InWindow(set.Window, now)
			entered := open && !inWindow
			inWindow = open
			if set.Mode == "off" || (!entered && now.Before(next)) {
				continue
			}
			next = time.Now().Add(jitter(time.Duration(set.IntervalHours) * time.Hour))
			u.cycle(ctx, set)
		}
	}
}

func (u *Updater) cycle(ctx context.Context, set Settings) {
	m, err := u.Check(ctx)
	if err != nil {
		log.Printf("Update-Prüfung: %v", err)
		return
	}
	newer := Compare(m.Version, u.version) > 0
	if (!newer && !set.Mirror) || !Eligible(u.Status().AgentID, m.Version, m.Rollout) {
		return
	}
	if err := u.Download(ctx, m); err != nil {
		u.mu.Lock()
		u.st.LastError = err.Error()
		_ = u.saveLocked()
		u.mu.Unlock()
		return
	}
	if newer && set.Mode == "auto" && InWindow(set.Window, time.Now()) {
		if err := u.install(ctx, true); err != nil {
			log.Printf("Update-Installation: %v", err)
		}
	}
}

// ------------------------------------------------------------------ Spiegel für andere Agenten

// MirrorHandler liefert unter /updates/ das zuletzt geprüfte Manifest samt Signatur und die Dateien
// – unverändert, also mit der Originalsignatur. Andere Agenten setzen manifest_url auf
// https://<dieser-rechner>:2000/updates/manifest.json und tls_fingerprint auf dessen Zertifikat.
func (u *Updater) MirrorHandler(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	on, m := u.set.Mirror, u.st.Available
	u.mu.Unlock()
	if !on || m == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/updates/")
	allowed := name == "manifest.json" || name == "manifest.json.sig"
	for _, f := range m.Files {
		if f.Name == name {
			allowed = true
		}
	}
	if !allowed || !reFileName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(u.dir, name))
}
