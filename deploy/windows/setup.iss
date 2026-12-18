; Inno Setup 6. Installation im Profil des aktuellen Benutzers.
[Setup]
AppId=remotelyOxygen.User
AppName=remotelyOxygen
AppVersion=0.2.0-dev
AppPublisher=remotelyOxygen
DefaultDirName={localappdata}\Programs\remotelyOxygen
DefaultGroupName=remotelyOxygen
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
DisableProgramGroupPage=yes
DisableWelcomePage=no
WizardStyle=modern
OutputDir=..\..\dist
OutputBaseFilename=remotelyOxygen-Setup
Compression=lzma2
SolidCompression=yes
UninstallDisplayIcon={app}\oxygen-agent.exe
CloseApplications=no
RestartApplications=no
SetupLogging=no
[Languages]
Name: "de"; MessagesFile: "compiler:Languages\German.isl"
[Tasks]
Name: "startup"; Description: "Agent bei meiner Windows-Anmeldung starten"; Flags: unchecked
Name: "desktop"; Description: "Verknüpfung auf dem Desktop anlegen"; Flags: unchecked
[Files]
Source: "..\..\dist\oxygen-setup.exe"; Flags: dontcopy
Source: "..\..\dist\oxygen-agent-windows-amd64.exe"; DestDir: "{app}"; DestName: "oxygen-agent.exe"; Check: not IsArm64; Flags: ignoreversion
Source: "..\..\dist\oxygen-agent-windows-arm64.exe"; DestDir: "{app}"; DestName: "oxygen-agent.exe"; Check: IsArm64; Flags: ignoreversion
[Icons]
Name: "{group}\Agent starten"; Filename: "{app}\oxygen-agent.exe"; Parameters: "-data ""{localappdata}\remotelyOxygen\Data"""
Name: "{group}\Weboberfläche"; Filename: "https://127.0.0.1:{code:GetPort}/"
Name: "{group}\Deinstallieren"; Filename: "{uninstallexe}"
Name: "{userdesktop}\remotelyOxygen"; Filename: "{app}\oxygen-agent.exe"; Parameters: "-data ""{localappdata}\remotelyOxygen\Data"""; Tasks: desktop
Name: "{userstartup}\remotelyOxygen"; Filename: "{app}\oxygen-agent.exe"; Parameters: "-data ""{localappdata}\remotelyOxygen\Data"""; Tasks: startup
[Run]
Filename: "{app}\oxygen-agent.exe"; Parameters: "-data ""{localappdata}\remotelyOxygen\Data"""; Description: "Agent jetzt starten"; Flags: nowait postinstall skipifsilent
Filename: "https://127.0.0.1:{code:GetPort}/"; Description: "Weboberfläche öffnen"; Flags: shellexec postinstall skipifsilent unchecked
[Code]
var
  Existing, Access: TInputOptionWizardPage;
  Config: TInputQueryWizardPage;
  DataDir, InfoFile, Fingerprint: String;
  HasConfig: Boolean;

function GetPort(Param: String): String;
begin
  Result := GetIniString('Setup', 'Port', '2000', InfoFile);
end;

function KeepConfig: Boolean;
begin
  Result := HasConfig and (Existing.Values[0] or Existing.Values[1]);
end;

procedure InitializeWizard;
begin
  DataDir := ExpandConstant('{localappdata}\remotelyOxygen\Data');
  InfoFile := ExpandConstant('{tmp}\setup-result.ini');
  HasConfig := FileExists(DataDir + '\config.json');
  ExtractTemporaryFile('oxygen-setup.exe');
  Existing := CreateInputOptionPage(wpSelectDir, 'Vorhandene Installation', 'Konfiguration im Benutzerprofil gefunden',
    'Schließen Sie den laufenden Agenten. Zertifikat und Anmelderegeln bleiben erhalten.', True, False);
  Existing.Add('Einstellungen beibehalten');
  Existing.Add('Nur das Uploadlimit aufheben, übrige Einstellungen behalten');
  Existing.Add('Netzwerk, Uploadlimit und Protokollaufbewahrung neu festlegen');
  Existing.SelectedValueIndex := 0;
  Access := CreateInputOptionPage(Existing.ID, 'Zugriff auf diesen Computer', 'Wer darf die Anmeldung erreichen?',
    'Die Erstanmeldung erfolgt mit einem Windows-Administratorkonto. Der Agent läuft mit Ihren Benutzerrechten. Bei einer Fernverbindung erscheint ein Hinweis.', True, False);
  Access.Add('Nur dieser Computer (empfohlen für den ersten Test)');
  Access.Add('Dieser Computer und eine bestimmte IP-Adresse oder ein Netz');
  Access.SelectedValueIndex := 0;
  Config := CreateInputQueryPage(Access.ID, 'Verbindung und Protokolle', 'HTTPS, Dateiübertragung und Audit',
    'Für Netzwerkzugriff z. B. 192.168.1.25 oder 192.168.1.0/24 eingeben. Die Windows-Firewall bleibt unverändert.');
  Config.Add('HTTPS-Port (1 bis 65535)', False);
  Config.Add('Zugelassene IP-Adresse oder CIDR-Netz', False);
  Config.Add('Maximale Dateigröße in MiB (0 = unbegrenzt)', False);
  Config.Add('Protokolle aufbewahren in Tagen (0 = unbegrenzt)', False);
  Config.Values[0] := '2000';
  Config.Values[2] := '0';
  Config.Values[3] := '90';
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
  if PageID = wpFinished then
    WizardForm.FinishedLabel.Caption := 'HTTPS-Port ' + GetPort('') + '. Prüfen Sie beim ersten Öffnen den SHA-256-Fingerabdruck des TLS-Zertifikats:' + #13#10 + #13#10 + Fingerprint;
end;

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
    Net := '';
    if Access.Values[1] then begin
      Net := Trim(Config.Values[1]);
      if Net = '' then begin Result := 'Bitte das zugelassene Netz angeben.'; Exit; end;
      for I := 1 to Length(Net) do
        if Pos(Net[I], '0123456789abcdefABCDEF.:/') = 0 then begin Result := 'Ungültige IP-Adresse.'; Exit; end;
    end;
    Args := Args + ' -port=' + IntToStr(StrToIntDef(Config.Values[0], -1)) +
      ' -upload=' + IntToStr(StrToIntDef(Config.Values[2], -1)) +
      ' -days=' + IntToStr(StrToIntDef(Config.Values[3], -1)) + ' -network=' + Net;
  end;
  if CheckOnly then Args := Args + ' -check';
  DeleteFile(InfoFile);
  if not Exec(ExpandConstant('{tmp}\oxygen-setup.exe'), Args, '', SW_HIDE, ewWaitUntilTerminated, Code) then
    Result := 'Konfigurationsprüfung konnte nicht gestartet werden.'
  else if Code <> 0 then begin
    Result := 'Einstellungen ungültig. Bitte Eingaben und Port prüfen.';
    if LoadStringFromFile(InfoFile, Detail) then Result := UTF8Decode(Detail);
  end;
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
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Problem: String;
begin
  if CurStep = ssInstall then begin
    Problem := ConfigureAgent(False);
    if Problem <> '' then RaiseException(Problem);
    Fingerprint := GetIniString('Setup', 'Fingerprint', '', InfoFile);
  end;
end;
