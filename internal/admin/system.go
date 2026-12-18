package admin

// System: alle Verwaltungsfunktionen eines Betriebssystems. Was es nicht gibt, liefert ErrUnsupported.
type System interface {
	Services(drivers bool) ([]Service, error)
	ServiceAction(name, action string) error
	EventLogs() []KV
	Events(log, level string, n int) ([]Event, error)
	Registry(path string) (RegKey, error)
	RegistrySet(path, name, typ, data string) error
	RegistryDelete(path, name string, key bool) error
	RegistryCreate(path string) error
	Accounts() (Accounts, error)
	UserAction(name, action, password string) error
	Power(action string, delaySec int, message string, force bool) error
	Env() ([]EnvVar, error)
	SetEnv(scope, name, value string, del bool) error
	VirtualMemory() (InfoPage, error)
	TimeInfo() (InfoPage, error)
	Shares() ([]Share, error)
	Ports() ([]Port, error)
	OpenFiles() ([]OpenFile, error)
	Modules(pid int) ([]Module, error)
	Apps() ([]App, error)
	Hardware() (Hardware, error)
	DeviceDrivers() ([]Module, error)
	Tasks(all bool) ([]Task, error)
	TaskAction(path, name, action string) error
	Domain() (InfoPage, error)
	Message(title, text string) error
	ClipboardGet() (string, error)
	ClipboardSet(s string) error
	ProcessIcon(pid int) ([]byte, error)
	SetPriority(pid int, class string) error
	ChangePassword(account, oldPw, newPw string) error
	Hotfixes() ([]App, error)
}

// noSys: Grundlage – alles „nicht verfügbar“. Plattformen überschreiben, was sie können.
type noSys struct{}

func (noSys) Services(bool) ([]Service, error)                 { return nil, ErrUnsupported }
func (noSys) ServiceAction(string, string) error               { return ErrUnsupported }
func (noSys) EventLogs() []KV                                  { return nil }
func (noSys) Events(string, string, int) ([]Event, error)      { return nil, ErrUnsupported }
func (noSys) Registry(string) (RegKey, error)                  { return RegKey{}, ErrUnsupported }
func (noSys) RegistrySet(string, string, string, string) error { return ErrUnsupported }
func (noSys) RegistryDelete(string, string, bool) error        { return ErrUnsupported }
func (noSys) RegistryCreate(string) error                      { return ErrUnsupported }
func (noSys) Accounts() (Accounts, error)                      { return Accounts{}, ErrUnsupported }
func (noSys) UserAction(string, string, string) error          { return ErrUnsupported }
func (noSys) Power(string, int, string, bool) error            { return ErrUnsupported }
func (noSys) Env() ([]EnvVar, error)                           { return nil, ErrUnsupported }
func (noSys) SetEnv(string, string, string, bool) error        { return ErrUnsupported }
func (noSys) VirtualMemory() (InfoPage, error)                 { return InfoPage{}, ErrUnsupported }
func (noSys) TimeInfo() (InfoPage, error)                      { return InfoPage{}, ErrUnsupported }
func (noSys) Shares() ([]Share, error)                         { return nil, ErrUnsupported }
func (noSys) Ports() ([]Port, error)                           { return nil, ErrUnsupported }
func (noSys) OpenFiles() ([]OpenFile, error)                   { return nil, ErrUnsupported }
func (noSys) Modules(int) ([]Module, error)                    { return nil, ErrUnsupported }
func (noSys) Apps() ([]App, error)                             { return nil, ErrUnsupported }
func (noSys) Hardware() (Hardware, error)                      { return Hardware{}, ErrUnsupported }
func (noSys) DeviceDrivers() ([]Module, error)                 { return nil, ErrUnsupported }
func (noSys) Tasks(bool) ([]Task, error)                       { return nil, ErrUnsupported }
func (noSys) TaskAction(string, string, string) error          { return ErrUnsupported }
func (noSys) Domain() (InfoPage, error)                        { return InfoPage{}, ErrUnsupported }
func (noSys) Message(string, string) error                     { return ErrUnsupported }
func (noSys) ClipboardGet() (string, error)                    { return "", ErrUnsupported }
func (noSys) ClipboardSet(string) error                        { return ErrUnsupported }
func (noSys) ProcessIcon(int) ([]byte, error)                  { return nil, ErrUnsupported }
func (noSys) SetPriority(int, string) error                    { return ErrUnsupported }
func (noSys) ChangePassword(string, string, string) error      { return ErrUnsupported }
func (noSys) Hotfixes() ([]App, error)                         { return nil, ErrUnsupported }
