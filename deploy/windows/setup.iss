; Grafisches Installationsprogramm für remotelyOxygen (Inno Setup 6).
; Bauen: ISCC /DAppVer=0.2.1 deploy\windows\setup.iss  (erwartet dist\oxygen-setup.exe und die Agenten für amd64/arm64)
;
; Installiert zusätzlich den automatischen Windows-Startdienst. Programm in "Programme", Daten in %ProgramData%\remotelyOxygen (nur SYSTEM,
; Administratoren und der Benutzer), geplante Aufgabe "remotelyOxygen" mit höchsten Rechten bei Anmeldung.
; Über genau diese Aufgabe startet das Update-System den Agenten nach einem Update neu.
#ifndef AppVer
  #define AppVer "0.0.0-dev"
#endif

[Setup]
AppId={{6E0B7C35-3D52-4C1E-9F43-0A8E2B6D9C71}
AppName=remotelyOxygen
AppVersion={#AppVer}
AppVerName=remotelyOxygen {#AppVer}
AppPublisher=Erarslan Technologies
AppPublisherURL=https://github.com/MikailGtheG/remotelyOxygen
DefaultDirName={autopf}\remotelyOxygen
DefaultGroupName=remotelyOxygen
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
DisableProgramGroupPage=yes
WizardStyle=modern
OutputDir=..\..\dist
OutputBaseFilename=remotelyOxygen-Modern
Compression=lzma2
SolidCompression=yes
UninstallDisplayIcon={app}\oxygen-agent.exe
UninstallDisplayName=remotelyOxygen
CloseApplications=no
RestartApplications=no
LicenseFile=..\..\LICENSE

[Languages]
Name: "de"; MessagesFile: "compiler:Languages\German.isl"

[Tasks]
Name: "firewall"; Description: "Windows-Firewall für den Port öffnen (alle Netzwerkprofile; Quelladressen wie konfiguriert)"
Name: "desktop"; Description: "Verknüpfung zur Weboberfläche auf dem Desktop"; Flags: unchecked
Name: "vdd"; Description: "Virtuellen Monitor bereitstellen (Fernsteuerung ohne angeschlossenen Monitor, unsichtbarer Zusatzmonitor)"; Flags: unchecked

[Files]
Source: "..\..\dist\oxygen-service-amd64.exe"; DestDir: "{commonpf64}\remotelyOxygen Service"; DestName: "oxygen-service.exe"; Check: not IsArm64; Flags: ignoreversion
Source: "..\..\dist\oxygen-service-arm64.exe"; DestDir: "{commonpf64}\remotelyOxygen Service"; DestName: "oxygen-service.exe"; Check: IsArm64; Flags: ignoreversion
Source: "..\..\dist\oxygen-setup.exe"; Flags: dontcopy
Source: "task.ps1"; Flags: dontcopy
Source: "task.ps1"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\oxygen-agent-windows-amd64.exe"; DestDir: "{app}"; DestName: "oxygen-agent.exe"; Check: not IsArm64; Flags: ignoreversion
Source: "..\..\dist\oxygen-agent-windows-arm64.exe"; DestDir: "{app}"; DestName: "oxygen-agent.exe"; Check: IsArm64; Flags: ignoreversion
; Helfer liegt immer bei: der Agent bietet ihn Admins in der Weboberfläche zum Herunterladen an
Source: "..\..\dist\oxygen-helper-windows-amd64.exe"; DestDir: "{app}"; DestName: "oxygen-helper.exe"; Check: not IsArm64; Flags: ignoreversion
Source: "..\..\dist\oxygen-helper-windows-arm64.exe"; DestDir: "{app}"; DestName: "oxygen-helper.exe"; Check: IsArm64; Flags: ignoreversion
; Virtueller Monitor: Virtual Display Driver (MIT, signiert), aus dem offiziellen Release geprüft übernommen
Source: "..\..\dist\vdd-x64\*"; DestDir: "{app}\vdd"; Check: not IsArm64; Tasks: vdd; Flags: ignoreversion
Source: "..\..\dist\vdd-arm64\*"; DestDir: "{app}\vdd"; Check: IsArm64; Tasks: vdd; Flags: ignoreversion
Source: "vdd\vdd_settings.xml"; DestDir: "{app}\vdd"; Tasks: vdd; Flags: ignoreversion
Source: "vdd\LICENSE-VirtualDisplayDriver.txt"; DestDir: "{app}\vdd"; Tasks: vdd; Flags: ignoreversion

[Registry]
Root: HKLM; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "remotelyOxygen-Helfer"; Flags: deletevalue

[Icons]
Name: "{group}\remotelyOxygen-Weboberfläche"; Filename: "https://127.0.0.1:{code:GetPort}/"
Name: "{autodesktop}\remotelyOxygen"; Filename: "https://127.0.0.1:{code:GetPort}/"; Tasks: desktop

[Run]
Filename: "https://127.0.0.1:{code:GetPort}/"; Description: "Weboberfläche öffnen"; Flags: shellexec postinstall skipifsilent nowait runasoriginaluser; Check: ConsoleReady

[UninstallDelete]
Type: filesandordirs; Name: "{commonpf64}\remotelyOxygen Service\data"
Type: dirifempty; Name: "{commonpf64}\remotelyOxygen Service"

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM oxygen-helper.exe"; Flags: runhidden waituntilterminated; RunOnceId: "StopHelper"
Filename: "{sys}\WindowsPowerShell\v1.0\powershell.exe"; Parameters: "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File ""{app}\task.ps1"" -Action Remove"; Flags: runhidden waituntilterminated; RunOnceId: "RemoveTask"
Filename: "{sys}\WindowsPowerShell\v1.0\powershell.exe"; Parameters: "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File ""{app}\task.ps1"" -Action VddRemove -Bin ""{app}\oxygen-agent.exe"""; Flags: runhidden waituntilterminated; RunOnceId: "RemoveVdd"

[Code]
var
  Existing: TInputOptionWizardPage;
  Config: TInputQueryWizardPage;
  DataDir, InfoFile, Fingerprint, AccountName, PostError, EffectivePort, NetParam, Hint: String;
  HasConfig: Boolean;

// ---------------------------------------------------------------- Parameter für die automatische Verteilung
//   /PORT=16500                  HTTPS-Port (Standard 16500; /OXYPORT= gilt weiter)
//   /CONFIG=keep|unlimited|new   vorhandene Konfiguration: behalten (Standard), nur Uploadlimit aufheben, neu festlegen
//   /LOGDAYS=90                  Audit-Protokoll aufbewahren (0 = unbegrenzt)
//   /NETWORK=192.168.1.0/24      nur dieses Netz zulassen (Standard: alle Quelladressen); Firewall dann nur dafür
//   /RESULT=C:\pfad\oxygen.ini   Ergebnis für Skripte: Port, Fingerabdruck, Fehler
// Dazu die Inno-Setup-Schalter /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /LOG= /DIR= /MERGETASKS="!firewall,desktop".

function ParamConfig: String;
begin
  Result := Lowercase(Trim(ExpandConstant('{param:CONFIG|keep}')));
end;

function ParamPort: String;
begin
  Result := Trim(ExpandConstant('{param:PORT|}'));
  if Result = '' then Result := Trim(ExpandConstant('{param:OXYPORT|16500}'));
end;

function ValidNet(S: String): Boolean;
var
  I: Integer;
begin
  Result := Length(S) <= 64;
  for I := 1 to Length(S) do
    if Pos(S[I], '0123456789abcdefABCDEF.:/') = 0 then Result := False;
end;

// Falsche Parameter beenden das Setup vor jeder Änderung (Rückgabecode 1), statt still etwas anderes zu tun.
function InitializeSetup: Boolean;
var
  Problem: String;
begin
  Problem := '';
  NetParam := Trim(ExpandConstant('{param:NETWORK|}'));
  if (ParamConfig <> 'keep') and (ParamConfig <> 'unlimited') and (ParamConfig <> 'new') then
    Problem := '/CONFIG= erlaubt keep, unlimited oder new.'
  else if (StrToIntDef(ParamPort, 0) < 1) or (StrToIntDef(ParamPort, 0) > 65535) then
    Problem := '/PORT= muss zwischen 1 und 65535 liegen.'
  else if (StrToIntDef(ExpandConstant('{param:LOGDAYS|90}'), -1) < 0) or (StrToIntDef(ExpandConstant('{param:LOGDAYS|90}'), -1) > 3650) then
    Problem := '/LOGDAYS= muss zwischen 0 und 3650 liegen.'
  else if not ValidNet(NetParam) then
    Problem := '/NETWORK= erwartet eine IP-Adresse oder ein Netz wie 192.168.1.0/24.';
  Result := Problem = '';
  if not Result then begin
    Log('Parameterfehler: ' + Problem);
    SuppressibleMsgBox(Problem, mbError, MB_OK, IDOK);
  end;
end;

function GetPort(Param: String): String;
begin
  Result := EffectivePort;
end;

function ConsoleReady: Boolean;
begin
  Result := (PostError = '') and (EffectivePort <> '');
end;

function KeepConfig: Boolean;
begin
  Result := HasConfig and (Existing.Values[0] or Existing.Values[1]);
end;

// Konto für die geplante Aufgabe. Als SYSTEM (Softwareverteilung) gibt es keinen sinnvollen Anmelder,
// deshalb /USER= oder das gerade angemeldete Konto; sonst bleibt der Name leer und das Setup bricht ab.
function ResolveAccount: String;
var
  Code: Integer;
  Name: AnsiString;
  OutFile: String;
begin
  Result := Trim(ExpandConstant('{param:USER|}'));
  if Result <> '' then Exit;
  if (CompareText(GetUserNameString, 'SYSTEM') <> 0) and (Copy(GetUserNameString, Length(GetUserNameString), 1) <> '$') then begin
    Result := GetEnv('USERDOMAIN') + '\' + GetUserNameString;
    Exit;
  end;
  OutFile := ExpandConstant('{tmp}\console-user.txt');
  if Exec(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
      '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + ExpandConstant('{tmp}\task.ps1') + '" -Action ConsoleUser -Out "' + OutFile + '"',
      '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0) and LoadStringFromFile(OutFile, Name) then
    Result := Trim(UTF8Decode(Name)); // UTF-8 ohne BOM aus task.ps1
end;

procedure InitializeWizard;
begin
  DataDir := ExpandConstant('{commonappdata}\remotelyOxygen');
  InfoFile := ExpandConstant('{tmp}\setup-result.ini');
  HasConfig := FileExists(DataDir + '\config.json');
  ExtractTemporaryFile('oxygen-setup.exe');
  ExtractTemporaryFile('task.ps1');
  AccountName := ResolveAccount;

  Existing := CreateInputOptionPage(wpSelectDir, 'Vorhandene Installation', 'Es gibt bereits eine Konfiguration',
    'Zertifikat, Anmelderegeln und alle übrigen Einstellungen bleiben bei jeder Auswahl erhalten. ' +
    'Ein laufender Agent wird vor dem Austausch beendet und danach neu gestartet.', True, False);
  Existing.Add('Einstellungen beibehalten (Port, Netz, Uploadlimit, Protokolle)');
  Existing.Add('Nur das Uploadlimit aufheben, übrige Einstellungen behalten');
  Existing.Add('Port und Protokolle neu festlegen, IP- und Uploadlimit aufheben');
  if ParamConfig = 'unlimited' then Existing.SelectedValueIndex := 1
  else if ParamConfig = 'new' then Existing.SelectedValueIndex := 2
  else Existing.SelectedValueIndex := 0;

  Config := CreateInputQueryPage(Existing.ID, 'Verbindung', 'HTTPS-Port und Protokolle',
    'Alle Quelladressen dürfen die Anmeldung erreichen. Der Agent läuft für ' + AccountName +
    ' mit höchsten Rechten. Uploads sind unbegrenzt.');
  Config.Add('HTTPS-Port (1 bis 65535):', False);
  Config.Add('Protokolle aufbewahren in Tagen (0 = unbegrenzt):', False);
  Config.Values[0] := ParamPort;
  Config.Values[1] := Trim(ExpandConstant('{param:LOGDAYS|90}'));
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := ((PageID = Existing.ID) and not HasConfig) or
    ((PageID = Config.ID) and KeepConfig);
end;

procedure CurPageChanged(PageID: Integer);
begin
  if PageID = wpFinished then begin
    if PostError <> '' then
      WizardForm.FinishedLabel.Caption := 'Die Dateien sind installiert, aber die Einrichtung ist nicht vollständig:' + #13#10 + PostError
    else
      WizardForm.FinishedLabel.Caption := 'remotelyOxygen läuft unter https://127.0.0.1:' + GetPort('') + '/' + #13#10 + #13#10 +
        'Vergleichen Sie beim ersten Öffnen den SHA-256-Fingerabdruck des Zertifikats:' + #13#10 + Fingerprint;
  end;
end;

// Konfigurationshelfer: prüft (CheckOnly) oder schreibt config.json und Zertifikat.
function ConfigureAgent(CheckOnly: Boolean): String;
var
  Args: String;
  Code: Integer;
  Detail: AnsiString;
begin
  Result := '';
  Args := '-data "' + DataDir + '" -info "' + InfoFile + '"';
  if KeepConfig then begin
    Args := Args + ' -keep';
    if Existing.Values[1] then Args := Args + ' -unlimited';
  end
  else begin
    if NetParam <> '' then Args := Args + ' -network=' + NetParam else Args := Args + ' -all-addresses';
    Args := Args + ' -port=' + IntToStr(StrToIntDef(Trim(Config.Values[0]), -1)) +
      ' -upload=0' +
      ' -days=' + IntToStr(StrToIntDef(Trim(Config.Values[1]), -1));
  end;
  if CheckOnly then Args := Args + ' -check';
  DeleteFile(InfoFile);
  if not Exec(ExpandConstant('{tmp}\oxygen-setup.exe'), Args, '', SW_HIDE, ewWaitUntilTerminated, Code) then
    Result := 'Der Konfigurationshelfer konnte nicht gestartet werden.'
  else if Code <> 0 then begin
    Result := 'Einstellungen ungültig. Bitte Port und Eingaben prüfen.';
    if LoadStringFromFile(InfoFile, Detail) then Result := UTF8Decode(Detail);
  end;
end;

// Hilfsskript task.ps1 (feste Datei, Werte nur als geprüfte Parameter).
function RunTask(Script, Args: String): String;
var
  Code: Integer;
begin
  Result := '';
  if not Exec(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
      '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + Script + '" ' + Args,
      '', SW_HIDE, ewWaitUntilTerminated, Code) then
    Result := 'PowerShell konnte nicht gestartet werden.'
  else if Code <> 0 then
    Result := 'Einrichtungsschritt "' + Args + '" fehlgeschlagen (Code ' + IntToStr(Code) + ').';
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  Problem: String;
begin
  Result := True;
  if (CurPageID = Config.ID) or ((CurPageID = Existing.ID) and KeepConfig) then begin
    Problem := ConfigureAgent(True);
    Result := Problem = '';
    if not Result and not WizardSilent then MsgBox(Problem, mbError, MB_OK);
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ErrCode: Integer;
begin
  if AccountName = '' then begin
    Result := 'Kein Benutzerkonto für den Start des Agenten. Bei Installation als SYSTEM /USER=DOMÄNE\name angeben oder installieren, während ein Benutzer angemeldet ist.';
    Exit;
  end;
  Result := ConfigureAgent(True);
  if Result = '' then begin
    EffectivePort := GetIniString('Setup', 'Port', '', InfoFile);
    if (StrToIntDef(EffectivePort, 0) < 1) or (StrToIntDef(EffectivePort, 0) > 65535) then
      Result := 'Der HTTPS-Port konnte nicht ermittelt werden.';
  end;
  if Result = '' then
    Result := RunTask(ExpandConstant('{tmp}\task.ps1'), '-Action Stop');
  // laufende Helfer (in allen Sitzungen) beenden, damit die Datei ersetzt werden kann
  if Result = '' then
    Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /IM oxygen-helper.exe', '', SW_HIDE, ewWaitUntilTerminated, ErrCode);
end;

// /RESULT=: Ergebnis für Verteilungsskripte (z. B. Fingerabdrücke aller Rechner einsammeln)
procedure WriteResult;
var
  Path: String;
begin
  Path := Trim(ExpandConstant('{param:RESULT|}'));
  if Path = '' then Exit;
  SaveStringToFile(Path, '[remotelyOxygen]' + #13#10 + 'Computer=' + GetComputerNameString + #13#10 +
    'Port=' + EffectivePort + #13#10 + 'Fingerprint=' + Fingerprint + #13#10 + 'Fehler=' + PostError + #13#10 + 'Hinweis=' + Hint + #13#10, False);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Args, VddReport: String;
  VddDetail: AnsiString;
  Code: Integer;
begin
  if CurStep <> ssPostInstall then Exit;
  PostError := RunTask(ExpandConstant('{app}\task.ps1'), '-Action Prepare -Data "' + DataDir + '" -User "' + AccountName + '"');
  if PostError = '' then begin
    PostError := ConfigureAgent(False);
    if (PostError = '') and (GetIniString('Setup', 'Port', '', InfoFile) <> EffectivePort) then
      PostError := 'Der gespeicherte HTTPS-Port hat sich während der Installation geändert.';
    Fingerprint := GetIniString('Setup', 'Fingerprint', '', InfoFile);
  end;
  // Virtueller Monitor vor dem Start des Agenten: Ein Fehler hier verhindert die Installation nicht.
  if (PostError = '') and WizardIsTaskSelected('vdd') then begin
    VddReport := ExpandConstant('{tmp}\vdd-error.txt');
    Hint := RunTask(ExpandConstant('{app}\task.ps1'), '-Action VddInstall -Bin "' + ExpandConstant('{app}\oxygen-agent.exe') +
      '" -Vdd "' + ExpandConstant('{app}\vdd') + '" -Out "' + VddReport + '"');
    if Hint <> '' then begin
      if LoadStringFromFile(VddReport, VddDetail) then Hint := Trim(UTF8Decode(VddDetail));
      Hint := 'Virtueller Monitor nicht installiert: ' + Hint;
      Log(Hint);
      if not WizardSilent then MsgBox(Hint + #13#10 + 'remotelyOxygen funktioniert trotzdem; nur ohne virtuellen Monitor.', mbInformation, MB_OK);
    end;
  end;
  if PostError = '' then begin
    Args := '-Action Register -Bin "' + ExpandConstant('{app}\oxygen-agent.exe') + '" -Data "' + DataDir +
      '" -User "' + AccountName + '" -Port ' + GetPort('');
    // Firewall-Aufgabe gewählt: Regel (neu) anlegen – auch bei übernommener Konfiguration, damit eine fehlende
    // Regel repariert wird; dann gelten deren Quelladressen. Nicht gewählt: vorhandene Regel nur angleichen.
    if WizardIsTaskSelected('firewall') and (NetParam <> '') then
      Args := Args + ' -Firewall ' + NetParam
    else if WizardIsTaskSelected('firewall') then
      Args := Args + ' -OpenNetwork'
    else if KeepConfig then
      Args := Args + ' -KeepFirewall';
    PostError := RunTask(ExpandConstant('{app}\task.ps1'), Args);
  end;
  if PostError = '' then begin
    if not Exec(ExpandConstant('{tmp}\oxygen-setup.exe'), '-data "' + DataDir + '" -probe -port=' + EffectivePort,
        '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then
      PostError := 'Die Weboberfläche antwortet nicht unter https://127.0.0.1:' + EffectivePort +
        '/ mit dem erwarteten Zertifikat. Bitte prüfen Sie ' + DataDir + '\agent.log und den Dienst remotelyOxygen.';
  end;
  // Als SYSTEM startet der Dienst nur Programme unter „Program Files“
  if (PostError = '') and (Pos(Lowercase(ExpandConstant('{commonpf64}\')), Lowercase(ExpandConstant('{app}\'))) <> 1) then begin
    if Hint <> '' then Hint := Hint + ' ';
    Hint := Hint + 'Anmeldebildschirm, Sperrbildschirm und UAC-Abfragen sind nicht bedienbar: Dafür muss das Programm unter ' + ExpandConstant('{commonpf64}') + ' liegen.';
    Log(Hint);
    if not WizardSilent then MsgBox('Anmeldebildschirm, Sperrbildschirm und UAC-Abfragen lassen sich mit diesem Ordner nicht fernsteuern.' + #13#10 +
      'Dafür muss remotelyOxygen unter ' + ExpandConstant('{commonpf64}') + ' installiert sein.', mbInformation, MB_OK);
  end;
  if PostError <> '' then begin
    Log(PostError);
    if not WizardSilent then MsgBox(PostError, mbError, MB_OK);
  end;
  WriteResult;
end;

function GetCustomSetupExitCode: Integer;
begin
  if PostError <> '' then Result := 10 else Result := 0;
end;
