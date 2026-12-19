package admin

import (
	"encoding/json"
	"errors"

	"io"
	"net/http"
	"strconv"
	"strings"
)

// Handler stellt die Verwaltungsfunktionen als JSON-API bereit. Alle Routen sind nur für Admins
// (das erzwingt der Router); jede ändernde Aktion wird im Audit-Log festgehalten.
type Handler struct {
	Sys   System
	Audit func(r *http.Request, action string, detail map[string]string)
	// SendMessage leitet „Nachricht an den Benutzer“ in den Chat (Absender aus der Sitzung der Anfrage).
	SendMessage func(r *http.Request, text string) error
	slots       chan struct{} // begrenzt gleichzeitige Abfragen (PowerShell, systemctl)
}

func NewHandler(s System, audit func(*http.Request, string, map[string]string)) *Handler {
	return &Handler{Sys: s, Audit: audit, slots: make(chan struct{}, 3)}
}

// Route: Methode, Pfad, Funktion. write = ändernde Aktion (POST).
type Route struct {
	Method, Path string
	Fn           http.HandlerFunc
}

func (h *Handler) Routes() []Route {
	get := func(p string, fn http.HandlerFunc) Route { return Route{"GET", p, h.limit(fn)} }
	post := func(p string, fn http.HandlerFunc) Route { return Route{"POST", p, h.limit(fn)} }
	return []Route{
		get("/api/admin/services", h.services), post("/api/admin/services", h.serviceAction),
		get("/api/admin/eventlogs", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, nz(h.Sys.EventLogs())) }),
		get("/api/admin/events", h.events),
		get("/api/admin/registry", h.registry), post("/api/admin/registry/set", h.registrySet),
		post("/api/admin/registry/delete", h.registryDelete), post("/api/admin/registry/create", h.registryCreate),
		get("/api/admin/accounts", list(h.Sys.Accounts)), post("/api/admin/accounts", h.userAction),
		post("/api/admin/power", h.power),
		get("/api/admin/env", list(h.Sys.Env)), post("/api/admin/env", h.setEnv),
		get("/api/admin/vmem", list(h.Sys.VirtualMemory)), get("/api/admin/time", list(h.Sys.TimeInfo)),
		get("/api/admin/shares", list(h.Sys.Shares)), get("/api/admin/ports", list(h.Sys.Ports)),
		get("/api/admin/openfiles", list(h.Sys.OpenFiles)), get("/api/admin/apps", list(h.Sys.Apps)),
		get("/api/admin/hardware", list(h.Sys.Hardware)), get("/api/admin/devdrivers", list(h.Sys.DeviceDrivers)),
		get("/api/admin/domain", list(h.Sys.Domain)), get("/api/admin/hotfixes", list(h.Sys.Hotfixes)), get("/api/admin/modules", h.modules),
		get("/api/admin/tasks", h.tasks), post("/api/admin/tasks", h.taskAction),
		post("/api/admin/message", h.message),
		get("/api/remote/clipboard", h.clipGet), post("/api/remote/clipboard", h.clipSet),
		Route{"GET", "/api/sys/procicon", h.icon}, // ohne Begrenzung: viele kleine, gecachte Anfragen
		post("/api/sys/priority", h.priority),
	}
}

func (h *Handler) limit(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case h.slots <- struct{}{}:
			defer func() { <-h.slots }()
			fn(w, r)
		case <-r.Context().Done():
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	if errors.Is(err, ErrUnsupported) {
		code = http.StatusNotImplemented
	}
	http.Error(w, err.Error(), code)
}

// nz: leere Listen als [] statt null
func nz[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func list[T any](fn func() (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := fn()
		if err != nil {
			fail(w, err)
			return
		}
		if s, ok := any(v).([]Service); ok {
			writeJSON(w, nz(s))
			return
		}
		writeJSON(w, normalize(v))
	}
}

// normalize ersetzt nil-Listen durch leere (für die bekannten Typen).
func normalize(v any) any {
	switch x := v.(type) {
	case []EnvVar:
		return nz(x)
	case []Share:
		return nz(x)
	case []Port:
		return nz(x)
	case []OpenFile:
		return nz(x)
	case []App:
		return nz(x)
	case []Module:
		return nz(x)
	case InfoPage:
		x.Info = nz(x.Info)
		return x
	case Hardware:
		x.Info, x.Sensors = nz(x.Info), nz(x.Sensors)
		return x
	}
	return v
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("ungültige Anfrage")
	}
	return nil
}

func (h *Handler) audit(r *http.Request, action string, kv ...string) {
	d := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		v := kv[i+1]
		if len(v) > 300 {
			v = v[:300] + "…"
		}
		d[kv[i]] = v
	}
	if h.Audit != nil {
		h.Audit(r, action, d)
	}
}

func (h *Handler) services(w http.ResponseWriter, r *http.Request) {
	s, err := h.Sys.Services(r.URL.Query().Get("drivers") == "1")
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, nz(s))
}

func (h *Handler) serviceAction(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Action string }
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.ServiceAction(req.Name, req.Action); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.service", "name", req.Name, "action", req.Action)
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) events(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("n"))
	if n <= 0 || n > 1000 {
		n = 200
	}
	ev, err := h.Sys.Events(q.Get("log"), q.Get("level"), n)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, nz(ev))
}

func (h *Handler) registry(w http.ResponseWriter, r *http.Request) {
	k, err := h.Sys.Registry(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	k.Keys, k.Values = nz(k.Keys), nz(k.Values)
	writeJSON(w, k)
}

func (h *Handler) registrySet(w http.ResponseWriter, r *http.Request) {
	var req struct{ Path, Name, Type, Data string }
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.RegistrySet(req.Path, req.Name, req.Type, req.Data); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.registry.set", "path", req.Path, "name", req.Name, "type", req.Type)
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) registryDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path, Name string
		Key        bool
	}
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.RegistryDelete(req.Path, req.Name, req.Key); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.registry.delete", "path", req.Path, "name", req.Name, "key", strconv.FormatBool(req.Key))
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) registryCreate(w http.ResponseWriter, r *http.Request) {
	var req struct{ Path string }
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.RegistryCreate(req.Path); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.registry.create", "path", req.Path)
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) userAction(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Action, Password string }
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.UserAction(req.Name, req.Action, req.Password); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.user", "name", req.Name, "action", req.Action) // Kennwort nie ins Protokoll
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) power(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action, Message string
		Delay           int
		Force           bool
	}
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if req.Delay < 0 || req.Delay > 3600 {
		fail(w, errors.New("Verzögerung 0–3600 Sekunden"))
		return
	}
	h.audit(r, "admin.power", "action", req.Action, "delay", strconv.Itoa(req.Delay), "force", strconv.FormatBool(req.Force))
	if err := h.Sys.Power(req.Action, req.Delay, req.Message, req.Force); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) setEnv(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope, Name, Value string
		Delete             bool
	}
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.SetEnv(req.Scope, req.Name, req.Value, req.Delete); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.env", "scope", req.Scope, "name", req.Name, "delete", strconv.FormatBool(req.Delete))
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) modules(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.Atoi(r.URL.Query().Get("pid"))
	if err != nil || pid <= 0 {
		fail(w, errors.New("pid fehlt"))
		return
	}
	m, err := h.Sys.Modules(pid)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, nz(m))
}

func (h *Handler) tasks(w http.ResponseWriter, r *http.Request) {
	t, err := h.Sys.Tasks(r.URL.Query().Get("all") == "1")
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, nz(t))
}

func (h *Handler) taskAction(w http.ResponseWriter, r *http.Request) {
	var req struct{ Path, Name, Action string }
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.TaskAction(req.Path, req.Name, req.Action); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.task", "name", req.Path+req.Name, "action", req.Action)
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) message(w http.ResponseWriter, r *http.Request) {
	var req struct{ Text string }
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	t := strings.TrimSpace(req.Text)
	if t == "" || len(t) > 2000 {
		fail(w, errors.New("Nachricht leer oder zu lang (höchstens 2000 Zeichen)"))
		return
	}
	if h.SendMessage != nil { // neuer Weg: Chat mit Antwortmöglichkeit
		if err := h.SendMessage(r, t); err != nil {
			fail(w, err)
			return
		}
	} else if err := h.Sys.Message("Nachricht vom Administrator", t); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.message", "chars", strconv.Itoa(len([]rune(t))))
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) clipGet(w http.ResponseWriter, r *http.Request) {
	s, err := h.Sys.ClipboardGet()
	if err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "remote.clipboard.get", "chars", strconv.Itoa(len([]rune(s))))
	writeJSON(w, map[string]string{"text": s})
}

func (h *Handler) clipSet(w http.ResponseWriter, r *http.Request) {
	var req struct{ Text string }
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if err := h.Sys.ClipboardSet(req.Text); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "remote.clipboard.set", "chars", strconv.Itoa(len([]rune(req.Text))))
	writeJSON(w, map[string]string{"ok": "1"})
}

func (h *Handler) icon(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.Atoi(r.URL.Query().Get("pid"))
	if err != nil || pid <= 0 {
		http.NotFound(w, r)
		return
	}
	b, err := h.Sys.ProcessIcon(pid)
	if err != nil || len(b) == 0 {
		w.Header().Set("Cache-Control", "private, max-age=600")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(b)
}

func (h *Handler) priority(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PID      int
		Priority string
	}
	if err := decode(r, &req); err != nil {
		fail(w, err)
		return
	}
	if req.PID <= 4 {
		fail(w, errors.New("Systemprozesse werden nicht verändert"))
		return
	}
	if err := h.Sys.SetPriority(req.PID, req.Priority); err != nil {
		fail(w, err)
		return
	}
	h.audit(r, "admin.priority", "pid", strconv.Itoa(req.PID), "priority", req.Priority)
	writeJSON(w, map[string]string{"ok": "1"})
}
