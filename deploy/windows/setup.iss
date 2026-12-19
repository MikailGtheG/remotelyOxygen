; Grafisches Installationsprogramm für remotelyOxygen (Inno Setup 6).
; Bauen: ISCC /DAppVer=0.2.1 deploy\windows\setup.iss  (erwartet dist\oxygen-setup.exe und die Agenten für amd64/arm64)
;
; Installiert wie install.ps1: Programm in "Programme", Daten in %ProgramData%\remotelyOxygen (nur SYSTEM,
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
OutputBaseFilename=remotelyOxygen-Setup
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
Name: "firewall"; Description: "Windows-Firewall nur für das freigegebene Netz öffnen"; Check: NetworkChosen
Name: "desktop"; Description: "Verknüpfung zur Weboberfläche auf dem Desktop"; Flags: unchecked

[Files]
Source: "..\..\dist\oxygen-setup.exe"; Flags: dontcopy
Source: "task.ps1"; Flags: dontcopy
Source: "task.ps1"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\dist\oxygen-agent-windows-amd64.exe"; DestDir: "{app}"; DestName: "oxygen-agent.exe"; Check: not IsArm64; Flags: ignoreversion
Source: "..\..\dist\oxygen-agent-windows-arm64.exe"; DestDir: "{app}"; DestName: "oxygen-agent.exe"; Check: IsArm64; Flags: ignoreversion

[Icons]
Name: "{group}\remotelyOxygen-Weboberfläche"; Filename: "https://127.0.0.1:{code:GetPort}/"
Name: "{autodesktop}\remotelyOxygen"; Filename: "https://127.0.0.1:{code:GetPort}/"; Tasks: desktop

[Run]
Filename: "https://127.0.0.1:{code:GetPort}/"; Description: "Weboberfläche öffnen"; Flags: shellexec postinstall skipifsilent nowait runasoriginaluser; Check: ConsoleReady

[UninstallRun]
Filename: "{sys}\WindowsPowerShell\v1.0\powershell.exe"; Parameters: "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File ""{app}\task.ps1"" -Action Remove"; Flags: runhidden waituntilterminated; RunOnceId: "RemoveTask"

[Code]
var
  Existing, Access: TInputOptionWizardPage;
  Config: TInputQueryWizardPage;
  DataDir, InfoFile, Fingerprint, AccountName, PostError, EffectivePort: String;
  HasConfig: Boolean;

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

function NetworkChosen: Boolean;
begin
  Result := (not KeepConfig) and Access.Values[1];
end;

function NetValue: String;
begin
  if NetworkChosen then Result := Trim(Config.Values[1]) else Result := '';
end;

procedure InitializeWizard;
begin
  DataDir := ExpandConstant('{commonappdata}\remotelyOxygen');
  InfoFile := ExpandConstant('{tmp}\setup-result.ini');
  HasConfig := FileExists(DataDir + '\config.json');
  AccountName := GetEnv('USERDOMAIN') + '\' + GetUserNameString;
  ExtractTemporaryFile('oxygen-setup.exe');
  ExtractTemporaryFile('task.ps1');

  Existing := CreateInputOptionPage(wpSelectDir, 'Vorhandene Installation', 'Es gibt bereits eine Konfiguration',
    'Zertifikat, Anmelderegeln und alle übrigen Einstellungen bleiben bei jeder Auswahl erhalten. ' +
    'Ein laufender Agent wird vor dem Austausch beendet und danach neu gestartet.', True, False);
  Existing.Add('Einstellungen beibehalten (Port, Netz, Uploadlimit, Protokolle)');
  Existing.Add('Nur das Uploadlimit aufheben, übrige Einstellungen behalten');
  Existing.Add('Port, Netz und Protokolle neu festlegen, Uploadlimit aufheben');
  Existing.SelectedValueIndex := 0;

  Access := CreateInputOptionPage(Existing.ID, 'Zugriff auf diesen Computer', 'Wer darf die Anmeldeseite erreichen?',
    'Anmelden können Konten der Gruppe Administratoren dieses Computers. Der Agent läuft für ' + AccountName +
    ' mit höchsten Rechten. Bei jeder Fernverbindung erscheint ein Hinweis auf dem Bildschirm.', True, False);
  Access.Add('Nur dieser Computer');
  Access.Add('Dieser Computer und eine bestimmte IP-Adresse oder ein Netz');
  Access.SelectedValueIndex := 0;

  Config := CreateInputQueryPage(Access.ID, 'Verbindung', 'HTTPS-Port und Protokolle',
    'Netz z. B. 192.168.1.25 oder 192.168.1.0/24. Uploads sind unbegrenzt.');
  Config.Add('HTTPS-Port (1 bis 65535):', False);
  Config.Add('Zugelassene IP-Adresse oder Netz (CIDR):', False);
  Config.Add('Protokolle aufbewahren in Tagen (0 = unbegrenzt):', False);
  Config.Values[0] := ExpandConstant('{param:OXYPORT|2000}');
  Config.Values[2] := '90';
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := ((PageID = Existing.ID) and not HasConfig) or
    (((PageID = Access.ID) or (PageID = Config.ID)) and KeepConfig);
end;

procedure CurPageChanged(PageID: Integer);
begin
  if PageID = Config.ID then begin
    Config.Edits[1].Enabled := Access.Values[1];
    if not Access.Values[1] then Config.Values[1] := '';
  end;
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
  Args, Net: String;
  I, Code: Integer;
  Detail: AnsiString;
begin
  Result := '';
  Args := '-data "' + DataDir + '" -info "' + InfoFile + '"';
  if KeepConfig then begin
    Args := Args + ' -keep';
    if Existing.Values[1] then Args := Args + ' -unlimited';
  end
  else begin
    Net := NetValue;
    if NetworkChosen and (Net = '') then begin Result := 'Bitte die zugelassene IP-Adresse oder das Netz angeben.'; Exit; end;
    for I := 1 to Length(Net) do
      if Pos(Net[I], '0123456789abcdefABCDEF.:/') = 0 then begin Result := 'Ungültige IP-Adresse oder ungültiges Netz.'; Exit; end;
    Args := Args + ' -port=' + IntToStr(StrToIntDef(Trim(Config.Values[0]), -1)) +
      ' -upload=0' +
      ' -days=' + IntToStr(StrToIntDef(Trim(Config.Values[2]), -1));
    if Net <> '' then Args := Args + ' -network=' + Net;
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
begin
  Result := ConfigureAgent(True);
  if Result = '' then begin
    EffectivePort := GetIniString('Setup', 'Port', '', InfoFile);
    if (StrToIntDef(EffectivePort, 0) < 1) or (StrToIntDef(EffectivePort, 0) > 65535) then
      Result := 'Der HTTPS-Port konnte nicht ermittelt werden.';
  end;
  if Result = '' then
    Result := RunTask(ExpandConstant('{tmp}\task.ps1'), '-Action Stop');
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Args: String;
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
  if PostError = '' then begin
    Args := '-Action Register -Bin "' + ExpandConstant('{app}\oxygen-agent.exe') + '" -Data "' + DataDir +
      '" -User "' + AccountName + '" -Port ' + GetPort('');
    if KeepConfig then
      Args := Args + ' -KeepFirewall'
    else if WizardIsTaskSelected('firewall') and (NetValue <> '') then
      Args := Args + ' -Firewall ' + NetValue;
    PostError := RunTask(ExpandConstant('{app}\task.ps1'), Args);
  end;
  if PostError = '' then begin
    if not Exec(ExpandConstant('{tmp}\oxygen-setup.exe'), '-data "' + DataDir + '" -probe -port=' + EffectivePort,
        '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then
      PostError := 'Die Weboberfläche antwortet nicht unter https://127.0.0.1:' + EffectivePort +
        '/ mit dem erwarteten Zertifikat. Bitte prüfen Sie ' + DataDir + '\agent.log und die Aufgabe remotelyOxygen.';
  end;
  if PostError <> '' then begin
    Log(PostError);
    if not WizardSilent then MsgBox(PostError, mbError, MB_OK);
  end;
end;

function GetCustomSetupExitCode: Integer;
begin
  if PostError <> '' then Result := 10 else Result := 0;
end;
