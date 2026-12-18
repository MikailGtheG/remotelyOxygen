//go:build windows

package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// winSys: Windows-Umsetzung. Systemnahes direkt über die Windows-API, Verwaltungsabfragen über feste
// PowerShell-Skripte (Werte nur über Umgebungsvariablen).
type winSys struct{ noSys }

func New() System { return winSys{} }

var winLogs = []KV{{K: "System", V: "System"}, {K: "Application", V: "Anwendung"}, {K: "Security", V: "Sicherheit"},
	{K: "Setup", V: "Installation"}, {K: "Windows PowerShell", V: "Windows PowerShell"}}

func (winSys) EventLogs() []KV { return winLogs }

func (winSys) Events(log, level string, n int) ([]Event, error) {
	ok := false
	for _, l := range winLogs {
		ok = ok || l.K == log
	}
	if !ok {
		return nil, errors.New("unbekanntes Protokoll")
	}
	lv := map[string]string{"error": "1,2", "warning": "1,2,3"}[level]
	b, err := ps(`$f=@{LogName=$env:OXY_LOG}; if($env:OXY_LEVEL){ $f.Level=[int[]]($env:OXY_LEVEL -split ',') }
try { $e=@(Get-WinEvent -FilterHashtable $f -MaxEvents ([int]$env:OXY_N)) } catch { if($_.FullyQualifiedErrorId -like 'NoMatchingEventsFound*'){ '[]'; exit 0 }; throw }
$e | Select-Object TimeCreated,Id,Level,ProviderName,@{n='Message';e={ if($_.Message){ $_.Message } else { '' } }} | ConvertTo-Json -Compress -Depth 2`,
		90*time.Second, map[string]string{"LOG": log, "LEVEL": lv, "N": strconv.Itoa(n)})
	if err != nil {
		return nil, err
	}
	return parsePSEvents(b)
}

func (winSys) Accounts() (Accounts, error) {
	b, err := ps(`$u=@(Get-LocalUser | Select-Object Name,FullName,Description,Enabled,LastLogon)
$g=@(Get-LocalGroup | ForEach-Object { $m=@(); try { $m=@(Get-LocalGroupMember -Group $_ -ErrorAction Stop | ForEach-Object { [string]$_.Name }) } catch {}
  [pscustomobject]@{Name=$_.Name;Description=$_.Description;Members=$m} })
[pscustomobject]@{Users=$u;Groups=$g} | ConvertTo-Json -Compress -Depth 4`, 90*time.Second, nil)
	if err != nil {
		return Accounts{}, err
	}
	return parsePSAccounts(b)
}

var (
	procNetUserSetInfo = netapi32.NewProc("NetUserSetInfo")
)

func (winSys) UserAction(name, action, password string) error {
	if !reUserName.MatchString(name) {
		return errors.New("ungültiger Benutzername")
	}
	switch action {
	case "enable":
		_, err := ps(`Enable-LocalUser -Name $env:OXY_NAME`, 30*time.Second, map[string]string{"NAME": name})
		return err
	case "disable":
		_, err := ps(`Disable-LocalUser -Name $env:OXY_NAME`, 30*time.Second, map[string]string{"NAME": name})
		return err
	case "password":
		return setPassword(name, password) // über die API, Kennwort taucht in keiner Befehlszeile auf
	}
	return errors.New("unbekannte Aktion")
}

func (winSys) Tasks(all bool) ([]Task, error) {
	flag := ""
	if all {
		flag = "1"
	}
	b, err := ps(`$t=@(Get-ScheduledTask | Where-Object { $env:OXY_ALL -or $_.TaskPath -notlike '\Microsoft\*' })
$t | ForEach-Object { $i = $_ | Get-ScheduledTaskInfo -ErrorAction SilentlyContinue
  [pscustomobject]@{TaskName=$_.TaskName;TaskPath=$_.TaskPath;State=[string]$_.State;
    Action=((@($_.Actions) | ForEach-Object { ("$($_.Execute) $($_.Arguments)").Trim() }) -join '; ');
    LastRunTime=$i.LastRunTime;NextRunTime=$i.NextRunTime;LastTaskResult=$i.LastTaskResult} } | ConvertTo-Json -Compress -Depth 2`,
		120*time.Second, map[string]string{"ALL": flag})
	if err != nil {
		return nil, err
	}
	return parsePSTasks(b)
}

func (winSys) TaskAction(path, name, action string) error {
	if !reTaskPath.MatchString(path) || !reTaskPath.MatchString(name) {
		return errors.New("ungültiger Aufgabenname")
	}
	cmd := map[string]string{"run": "Start-ScheduledTask", "end": "Stop-ScheduledTask", "enable": "Enable-ScheduledTask", "disable": "Disable-ScheduledTask"}[action]
	if cmd == "" {
		return errors.New("unbekannte Aktion")
	}
	_, err := ps(cmd+` -TaskPath $env:OXY_PATH -TaskName $env:OXY_NAME | Out-Null`, 60*time.Second, map[string]string{"PATH": path, "NAME": name})
	return err
}

func (winSys) VirtualMemory() (InfoPage, error) {
	b, err := ps(`$cs=Get-CimInstance Win32_ComputerSystem; $os=Get-CimInstance Win32_OperatingSystem
$p=@(Get-CimInstance Win32_PageFileUsage | ForEach-Object { [pscustomobject]@{Name=$_.Name;Size=$_.AllocatedBaseSize;Used=$_.CurrentUsage;Peak=$_.PeakUsage} })
[pscustomobject]@{Auto=$cs.AutomaticManagedPagefile;Total=$os.TotalVirtualMemorySize;Free=$os.FreeVirtualMemory;Files=$p} | ConvertTo-Json -Compress -Depth 3`, 60*time.Second, nil)
	if err != nil {
		return InfoPage{}, err
	}
	var r struct {
		Auto        bool
		Total, Free int64
		Files       []struct {
			Name             string
			Size, Used, Peak int64
		}
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return InfoPage{}, err
	}
	auto := "nein"
	if r.Auto {
		auto = "ja (von Windows verwaltet)"
	}
	p := InfoPage{Info: []KV{{K: "Auslagerungsdatei automatisch", V: auto}, {K: "Virtueller Speicher gesamt", V: fmt.Sprintf("%d MB", r.Total/1024)},
		{K: "Virtueller Speicher frei", V: fmt.Sprintf("%d MB", r.Free/1024)}}, Head: []string{"Datei", "Größe", "Genutzt", "Spitze"}}
	for _, f := range r.Files {
		p.Table = append(p.Table, []string{f.Name, fmt.Sprintf("%d MB", f.Size), fmt.Sprintf("%d MB", f.Used), fmt.Sprintf("%d MB", f.Peak)})
	}
	return p, nil
}

func (winSys) TimeInfo() (InfoPage, error) {
	now := time.Now()
	z, off := now.Zone()
	p := InfoPage{Info: []KV{{K: "Ortszeit", V: now.Format("02.01.2006 15:04:05")}, {K: "UTC", V: now.UTC().Format("02.01.2006 15:04:05")},
		{K: "Zeitzone", V: fmt.Sprintf("%s (UTC%+d)", z, off/3600)}}}
	if b, err := ps(`w32tm /query /status 2>&1 | Out-String`, 20*time.Second, nil); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), ": "); ok && k != "" {
				p.Info = append(p.Info, KV{K: k, V: strings.TrimSpace(v)})
			}
		}
	}
	return p, nil
}

func (winSys) Shares() ([]Share, error) {
	b, err := ps(`@(Get-SmbShare | Select-Object Name,Path,Description) | ConvertTo-Json -Compress`, 60*time.Second, nil)
	if err != nil {
		return nil, err
	}
	var raw []struct{ Name, Path, Description string }
	if err := json.Unmarshal(psArray(b), &raw); err != nil {
		return nil, err
	}
	out := []Share{}
	for _, r := range raw {
		out = append(out, Share{Name: r.Name, Path: r.Path, Desc: r.Description})
	}
	return out, nil
}

// OpenFiles: über das Netzwerk (SMB) geöffnete Dateien – wie „Geöffnete Dateien“ bei RA.
func (winSys) OpenFiles() ([]OpenFile, error) {
	b, err := ps(`@(Get-SmbOpenFile | Select-Object Path,ClientUserName,ClientComputerName) | ConvertTo-Json -Compress`, 60*time.Second, nil)
	if err != nil {
		return nil, err
	}
	var raw []struct{ Path, ClientUserName, ClientComputerName string }
	if err := json.Unmarshal(psArray(b), &raw); err != nil {
		return nil, err
	}
	out := []OpenFile{}
	for _, r := range raw {
		out = append(out, OpenFile{Path: r.Path, User: r.ClientUserName + " @ " + r.ClientComputerName})
	}
	return out, nil
}

func (winSys) Hardware() (Hardware, error) {
	b, err := ps(`$cs=Get-CimInstance Win32_ComputerSystem; $bb=Get-CimInstance Win32_BaseBoard; $bios=Get-CimInstance Win32_BIOS; $cpu=@(Get-CimInstance Win32_Processor)[0]
$t=@(); try { $t=@(Get-CimInstance -Namespace root/wmi -ClassName MSAcpi_ThermalZoneTemperature -ErrorAction Stop | ForEach-Object { [pscustomobject]@{Name=$_.InstanceName;Value=[math]::Round($_.CurrentTemperature/10-273.15,1)} }) } catch {}
[pscustomobject]@{Hersteller=$cs.Manufacturer;Modell=$cs.Model;Mainboard=("$($bb.Manufacturer) $($bb.Product)").Trim();BIOS=("$($bios.Manufacturer) $($bios.SMBIOSBIOSVersion)").Trim();
 BIOSDatum=$bios.ReleaseDate;Seriennummer=$bios.SerialNumber;CPU=$cpu.Name;Kerne=$cpu.NumberOfCores;Threads=$cpu.NumberOfLogicalProcessors;TaktMHz=$cpu.MaxClockSpeed;
 RAM=[math]::Round($cs.TotalPhysicalMemory/1GB,1);Sensors=$t} | ConvertTo-Json -Compress -Depth 3`, 90*time.Second, nil)
	if err != nil {
		return Hardware{}, err
	}
	info, err := parsePSInfo(b, []KV{{K: "Hersteller", V: "Hersteller"}, {K: "Modell", V: "Modell"}, {K: "Mainboard", V: "Mainboard"},
		{K: "BIOS", V: "BIOS"}, {K: "BIOSDatum", V: "BIOS-Datum"}, {K: "Seriennummer", V: "Seriennummer"}, {K: "CPU", V: "Prozessor"},
		{K: "Kerne", V: "Kerne"}, {K: "Threads", V: "Threads"}, {K: "TaktMHz", V: "Takt (MHz)"}, {K: "RAM", V: "Arbeitsspeicher (GB)"}})
	if err != nil {
		return Hardware{}, err
	}
	var s struct {
		Sensors []struct {
			Name  string
			Value float64
		}
	}
	_ = json.Unmarshal(b, &s)
	h := Hardware{Info: info, Sensors: []Sensor{}}
	for _, x := range s.Sensors {
		h.Sensors = append(h.Sensors, Sensor{Name: x.Name, Value: x.Value, Unit: "°C"})
	}
	return h, nil
}

func (winSys) Domain() (InfoPage, error) {
	b, err := ps(`$cs=Get-CimInstance Win32_ComputerSystem
$roles=@('Eigenständige Arbeitsstation','Mitgliedsarbeitsstation','Eigenständiger Server','Mitgliedsserver','Sicherungs-Domänencontroller','Primärer Domänencontroller')
$dc=''; if($cs.PartOfDomain){ try { $dc=([System.DirectoryServices.ActiveDirectory.Domain]::GetComputerDomain().FindDomainController()).Name } catch {} }
[pscustomobject]@{Name=$cs.Name;Domain=$cs.Domain;Member=$(if($cs.PartOfDomain){'ja'}else{'nein'});Role=$roles[$cs.DomainRole];Workgroup=$cs.Workgroup;DC=$dc;LogonServer=$env:LOGONSERVER} | ConvertTo-Json -Compress`, 60*time.Second, nil)
	if err != nil {
		return InfoPage{}, err
	}
	info, err := parsePSInfo(b, []KV{{K: "Name", V: "Rechnername"}, {K: "Domain", V: "Domäne"}, {K: "Member", V: "Domänenmitglied"},
		{K: "Role", V: "Rolle"}, {K: "Workgroup", V: "Arbeitsgruppe"}, {K: "DC", V: "Domänencontroller"}, {K: "LogonServer", V: "Anmeldeserver"}})
	return InfoPage{Info: info}, err
}

// Hotfixes: installierte Windows-Updates (wie „Installierte Hotfixes“ im RA-Dashboard).
func (winSys) Hotfixes() ([]App, error) {
	b, err := ps(`@(Get-HotFix | Sort-Object InstalledOn -Descending | Select-Object HotFixID,Description,@{n='Date';e={ if($_.InstalledOn){ $_.InstalledOn.ToString('dd.MM.yyyy') } else { '' } }},InstalledBy) | ConvertTo-Json -Compress`, 90*time.Second, nil)
	if err != nil {
		return nil, err
	}
	var raw []struct{ HotFixID, Description, Date, InstalledBy string }
	if err := json.Unmarshal(psArray(b), &raw); err != nil {
		return nil, err
	}
	out := []App{}
	for _, r := range raw {
		out = append(out, App{Name: r.HotFixID, Version: r.Description, Installed: r.Date, Publisher: r.InstalledBy})
	}
	return out, nil
}
