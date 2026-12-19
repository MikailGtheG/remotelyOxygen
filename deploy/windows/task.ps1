<#
  Hilfsskript des grafischen Installationsprogramms (wird erhöht ausgeführt, nicht von Hand nötig).

    task.ps1 -Action Stop
    task.ps1 -Action Prepare  -Data <Datenordner> -User <DOMÄNE\name>
    task.ps1 -Action Register -Bin <oxygen-agent.exe> -Data <Datenordner> -User <DOMÄNE\name> -Port 16500 [-OpenNetwork | -Firewall <CIDR> | -KeepFirewall]
    task.ps1 -Action Remove

  Register legt dasselbe an wie install.ps1: Datenordner nur für SYSTEM, Administratoren und den Benutzer,
  geplante Aufgabe "remotelyOxygen" (bei Anmeldung, höchste Rechte, Neustart bei Absturz – das Update-System
  startet über genau diese Aufgabe neu) und auf Wunsch eine Firewall-Regel für private und Domänennetze.
#>
param(
    [Parameter(Mandatory)][ValidateSet('Stop', 'Prepare', 'Register', 'Remove', 'ConsoleUser')][string]$Action,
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
$task = 'remotelyOxygen'
$rule = 'remotelyOxygen'

function Stop-Agent {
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

switch ($Action) {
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
        Unregister-ScheduledTask -TaskName $task -Confirm:$false -ErrorAction SilentlyContinue
        Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    }
    'Register' {
        if (-not (Test-Path -LiteralPath $Bin -PathType Leaf)) { throw "Programmdatei fehlt: $Bin" }
        Protect-Data
        if (-not $KeepFirewall) { Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue | Remove-NetFirewallRule }
        if ($OpenNetwork) { $Firewall = 'Any' }
        if ($Firewall -and -not $KeepFirewall) {
            New-NetFirewallRule -DisplayName $rule -Direction Inbound -Protocol TCP -LocalPort $Port -Program $Bin `
                -RemoteAddress $Firewall -Action Allow -Profile Domain, Private | Out-Null
        }

        $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Seconds 0) -RestartCount 999 `
            -RestartInterval (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew
        Register-ScheduledTask -TaskName $task -Force -Settings $settings `
            -Action (New-ScheduledTaskAction -Execute $Bin -Argument "-data `"$Data`"") `
            -Trigger (New-ScheduledTaskTrigger -AtLogOn -User $User) `
            -Principal (New-ScheduledTaskPrincipal -UserId $User -LogonType Interactive -RunLevel Highest) | Out-Null
        Start-ScheduledTask -TaskName $task
    }
}
