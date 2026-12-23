<#
  Hilfsskript des grafischen Installationsprogramms (wird erhöht ausgeführt, nicht von Hand nötig).

    task.ps1 -Action Stop
    task.ps1 -Action Prepare  -Data <Datenordner> -User <DOMÄNE\name>
    task.ps1 -Action Register -Bin <oxygen-agent.exe> -Data <Datenordner> -User <DOMÄNE\name> -Port 16500 [-OpenNetwork | -Firewall <CIDR> | -KeepFirewall]
    task.ps1 -Action Remove
    task.ps1 -Action VddInstall -Bin <oxygen-agent.exe> -Vdd <Ordner mit MttVDD.inf und vdd_settings.xml>
    task.ps1 -Action VddRemove  -Bin <oxygen-agent.exe>

  Register richtet den Startdienst und zwei interaktive Aufgaben ein. Datenordner nur für SYSTEM, Administratoren und den Benutzer,
  geplante Aufgabe "remotelyOxygen" (bei Anmeldung, höchste Rechte, Neustart bei Absturz – das Update-System
  startet über genau diese Aufgabe neu) und auf Wunsch eine Firewall-Regel für alle Netzwerkprofile.
#>
param(
    [Parameter(Mandatory)][ValidateSet('Stop', 'Prepare', 'Register', 'Remove', 'ConsoleUser', 'VddInstall', 'VddRemove')][string]$Action,
    [string]$Vdd,
    [string]$Bin,
    [string]$Data,
    [ValidatePattern('^[^"\r\n]{1,256}$')][string]$User,
    [ValidateRange(1, 65535)][int]$Port = 2000,
    [ValidatePattern('^[0-9A-Fa-f.:/]{0,64}$')][string]$Firewall = '',
    [switch]$OpenNetwork,
    [switch]$KeepFirewall,
    [string]$Out
)
$ErrorActionPreference = 'Stop'
# Installationsschritte nutzen die systemeigenen Windows-PowerShell-Module.
if ($PSVersionTable.PSEdition -eq 'Desktop') {
    $env:PSModulePath = Join-Path $PSHOME 'Modules'
}
$task = 'remotelyOxygen'
$rule = 'remotelyOxygen'
$helperTask = 'remotelyOxygen-Helfer'
$serviceExe = Join-Path $env:ProgramW6432 'remotelyOxygen Service\oxygen-service.exe'
$servicePath = '"' + $serviceExe + '"'

function Get-OxygenService {
    $svc = Get-CimInstance Win32_Service -Filter "Name='remotelyOxygen'"
    if ($svc -and ($svc.PathName -ne $servicePath -or $svc.StartName -ne 'LocalSystem')) {
        throw 'Ein anderer Dienst verwendet bereits den Namen remotelyOxygen.'
    }
    return $svc
}

function Stop-Agent {
    if (Get-OxygenService) {
        Stop-Service -Name $task -ErrorAction Stop
        (Get-Service -Name $task).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    }
    Stop-ScheduledTask -TaskName $helperTask -ErrorAction SilentlyContinue
    Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
    Get-Process oxygen-agent -ErrorAction SilentlyContinue | Stop-Process -Force
    # Port wird erst nach Prozessende frei
    for ($i = 0; $i -lt 20 -and (Get-Process oxygen-agent -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 250 }
}

# Datenordner vor dem ersten Schreiben absichern: Schlüssel und Konfiguration sind nie für alle lesbar.
function Protect-Data {
    New-Item -ItemType Directory -Force -Path $Data | Out-Null
    $root = Get-Item -LiteralPath $Data -Force
    if ($root.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Datenordner ist eine Verknüpfung' }
    # Nur am Ordner vererbbare Regeln setzen. Dateien brauchen effektive Rechte
    # und dürfen nach einer Reparatur keine alten expliziten Freigaben behalten.
    $sid = ([System.Security.Principal.NTAccount]::new($User)).Translate([System.Security.Principal.SecurityIdentifier])
    & icacls $Data /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' "*$($sid.Value):(OI)(CI)M" /Q
    if ($LASTEXITCODE) { throw "Rechte für $Data konnten nicht gesetzt werden" }
    if (Get-ChildItem -LiteralPath $Data -Force | Select-Object -First 1) {
        & icacls (Join-Path $Data '*') /reset /T /L /Q | Out-Null
        if ($LASTEXITCODE) { throw "Vererbung für $Data konnte nicht gesetzt werden" }
    }
}

$vddKey = 'HKLM:\SOFTWARE\MikeTheTech\VirtualDisplayDriver'

# Virtueller Monitor (Virtual Display Driver): Der Treiber ist mit einem öffentlichen Code-Signing-Zertifikat
# signiert. Damit Windows ihn ohne Rückfrage installiert, steht das Signaturzertifikat nur während der
# Installation unter „Vertrauenswürdige Herausgeber“ und wird danach wieder entfernt.
function Install-Vdd {
    $inf = Join-Path $Vdd 'MttVDD.inf'
    foreach ($f in $inf, (Join-Path $Vdd 'vdd_settings.xml')) {
        if (-not (Test-Path -LiteralPath $f -PathType Leaf)) { throw "Datei fehlt: $f" }
    }
    $cat = (Get-ChildItem -LiteralPath $Vdd -Filter '*.cat' | Select-Object -First 1).FullName
    if (-not $cat) { throw 'Katalogdatei des Treibers fehlt' }
    # Windows PowerShell muss sein eigenes Sicherheitsmodul verwenden,
    # auch wenn das Setup aus PowerShell 7 gestartet wurde.
    Import-Module (Join-Path $PSHOME 'Modules\Microsoft.PowerShell.Security\Microsoft.PowerShell.Security.psd1') -ErrorAction Stop
    $sig = Get-AuthenticodeSignature -LiteralPath $cat
    if ($sig.Status -ne 'Valid') { throw "Signatur des Treibers ungültig: $($sig.Status)" }
    $signer = $sig.SignerCertificate
    # Einstellungen nur lesbar: SYSTEM/Admins voll, Lokaler Dienst (Treiberhost) und Benutzer nur lesen
    icacls $Vdd /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-19:(OI)(CI)RX' '*S-1-5-32-545:(OI)(CI)RX' | Out-Null
    New-Item -Path $vddKey -Force | Out-Null
    Set-ItemProperty -Path $vddKey -Name VDDPATH -Value $Vdd
    $store = New-Object System.Security.Cryptography.X509Certificates.X509Store('TrustedPublisher', 'LocalMachine')
    $store.Open('ReadWrite')
    $added = -not ($store.Certificates | Where-Object Thumbprint -eq $signer.Thumbprint)
    if ($added) { $store.Add($signer) }
    try {
        $report = & $Bin -vdd-install $inf 2>&1 | Out-String
        if ($LASTEXITCODE -ne 0) { throw "Installation des virtuellen Monitors fehlgeschlagen (Code $LASTEXITCODE) $report" }
    } finally {
        if ($added) { $store.Remove($signer) }
        $store.Close()
    }
}

function Remove-Vdd {
    if ($Bin -and (Test-Path -LiteralPath $Bin -PathType Leaf)) {
        Start-Process -FilePath $Bin -ArgumentList '-vdd-remove' -Wait -WindowStyle Hidden | Out-Null
    }
    # Treiberpaket aus dem Treiberspeicher entfernen
    Get-WindowsDriver -Online -ErrorAction SilentlyContinue |
        Where-Object { $_.OriginalFileName -like '*\mttvdd.inf' } |
        ForEach-Object { pnputil.exe /delete-driver $_.Driver /uninstall /force | Out-Null }
    Remove-Item -Path $vddKey -Recurse -Force -ErrorAction SilentlyContinue
}

switch ($Action) {
    'VddInstall' {
        try {
            Install-Vdd
        } catch {
            if ($Out) {
                $detail = "Zeile $($_.InvocationInfo.ScriptLineNumber): $($_.Exception.Message)" -replace '[\r\n]+', ' '
                [IO.File]::WriteAllText($Out, $detail, (New-Object Text.UTF8Encoding $false))
            }
            throw
        }
    }
    'VddRemove' { Remove-Vdd }
    # Installation als SYSTEM (GPO, Intune): Konto ermitteln, das gerade an der Konsole angemeldet ist
    'ConsoleUser' {
        $name = (Get-CimInstance Win32_ComputerSystem).UserName
        if (-not $name) { $name = '' }
        [IO.File]::WriteAllText($Out, $name, (New-Object Text.UTF8Encoding $false))
    }
    'Stop' { Stop-Agent }
    'Prepare' { Protect-Data }
    'Remove' {
        Stop-Agent
        if (Get-OxygenService) {
            & "$env:SystemRoot\System32\sc.exe" delete $task | Out-Null
            if ($LASTEXITCODE) { throw 'Startdienst konnte nicht entfernt werden' }
        }
        Unregister-ScheduledTask -TaskName $helperTask -Confirm:$false -ErrorAction SilentlyContinue
        Unregister-ScheduledTask -TaskName $task -Confirm:$false -ErrorAction SilentlyContinue
        Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    }
    'Register' {
        if (-not (Test-Path -LiteralPath $Bin -PathType Leaf)) { throw "Programmdatei fehlt: $Bin" }
        Protect-Data
        # Eigene Variable: $Firewall hat eine Prüfregel (nur Netzadressen), die PowerShell bei jeder Zuweisung
        # erneut anwendet – 'Any' direkt zuzuweisen, ließe das Skript abbrechen.
        $remote = @()
        if ($Firewall) { $remote = @($Firewall) }
        elseif ($OpenNetwork) {
            # Bei übernommener Konfiguration gilt deren Freigabeliste ("allow"), sonst alle Quelladressen
            $remote = @('Any')
            $cfgFile = Join-Path $Data 'config.json'
            if (Test-Path -LiteralPath $cfgFile -PathType Leaf) {
                $allow = @((Get-Content -LiteralPath $cfgFile -Raw -Encoding UTF8 | ConvertFrom-Json).allow) |
                    Where-Object { $_ -is [string] -and $_ -match '^[0-9A-Fa-f.:/]{1,64}$' }
                if ($allow.Count -gt 0) { $remote = $allow }
            }
        }
        $existing = @(Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue)
        if ($KeepFirewall -and $existing.Count -gt 0) {
            # Regel behalten, aber an Port, Programm und alle Netzwerkprofile angleichen (ältere Versionen
            # erlaubten nur Domäne/Privat – in als „Öffentlich“ eingestuften Netzen blieb der Port zu)
            $existing | Set-NetFirewallRule -Profile Any -Enabled True
            $existing | Get-NetFirewallPortFilter | Set-NetFirewallPortFilter -Protocol TCP -LocalPort $Port
            $existing | Get-NetFirewallApplicationFilter | Set-NetFirewallApplicationFilter -Program $Bin
        } elseif ($remote.Count -gt 0) {
            $existing | Remove-NetFirewallRule
            # Alle Profile: Netze ohne Gateway, neue Adapter und viele Industrie-/VM-Netze stuft Windows als
            # „Öffentlich“ ein. Schutz bieten die Quelladressen, TLS und die Windows-Anmeldung mit Sperre.
            New-NetFirewallRule -DisplayName $rule -Direction Inbound -Protocol TCP -LocalPort $Port -Program $Bin `
                -RemoteAddress $remote -Action Allow -Profile Any | Out-Null
        } elseif (-not $KeepFirewall) {
            $existing | Remove-NetFirewallRule
        }

        $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Seconds 0) -RestartCount 999 `
            -RestartInterval (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew
        # Der Dienst startet beide Aufgaben bei der Anmeldung genau einmal. Kommt er damit zu früh (Sitzung noch
        # nicht bereit), greift dieser Auslöser. Doppelte Starts verhindert IgnoreNew.
        $trigger = New-ScheduledTaskTrigger -AtLogOn -User $User
        Register-ScheduledTask -TaskName $task -Force -Settings $settings `
            -Action (New-ScheduledTaskAction -Execute $Bin -Argument "-session -data `"$Data`"") `
            -Trigger $trigger `
            -Principal (New-ScheduledTaskPrincipal -UserId $User -LogonType Interactive -RunLevel Highest) | Out-Null
        Register-ScheduledTask -TaskName $helperTask -Force -Settings $settings `
            -Action (New-ScheduledTaskAction -Execute $Bin -Argument '-helper') `
            -Trigger $trigger `
            -Principal (New-ScheduledTaskPrincipal -UserId $User -LogonType Interactive -RunLevel Limited) | Out-Null
        if (!(Test-Path -LiteralPath $serviceExe -PathType Leaf)) { throw 'Programmdatei des Startdienstes fehlt' }
        if (!(Get-OxygenService)) {
            New-Service -Name $task -DisplayName 'remotelyOxygen' -BinaryPathName $servicePath -StartupType Automatic `
                -DependsOn Schedule -Description 'Startet Agent und lokalen Dateizugriff im eingerichteten Benutzerkonto.' | Out-Null
        } else {
            Set-Service -Name $task -StartupType Automatic
        }
        # Agent am Anmeldebildschirm: Pfade für den Dienst und ein Protokollordner, den nur SYSTEM und Administratoren lesen
        $params = "HKLM:\SYSTEM\CurrentControlSet\Services\$task\Parameters"
        New-Item -Path $params -Force | Out-Null
        Set-ItemProperty -Path $params -Name Agent -Value $Bin
        Set-ItemProperty -Path $params -Name Data -Value $Data
        $state = Join-Path (Split-Path $serviceExe) 'data'
        New-Item -ItemType Directory -Force -Path $state | Out-Null
        & icacls $state /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' /Q | Out-Null
        if ($LASTEXITCODE) { throw "Rechte für $state konnten nicht gesetzt werden" }
        # Agent und Helfer beenden sich, wenn der Dienst steht. Nach einem Absturz startet Windows ihn neu.
        & "$env:SystemRoot\System32\sc.exe" failure $task reset= 86400 actions= restart/5000/restart/5000/restart/60000 | Out-Null
        if ($LASTEXITCODE) { throw 'Neustartverhalten des Startdienstes konnte nicht gesetzt werden' }
        Start-Service -Name $task
        (Get-Service -Name $task).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
    }
}
