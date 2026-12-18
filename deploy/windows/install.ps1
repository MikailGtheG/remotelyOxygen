#Requires -RunAsAdministrator
<#
  remotelyOxygen-Agent installieren (Phase 1: läuft im Benutzerkontext).

    powershell -ExecutionPolicy Bypass -File .\install.ps1 [-Port 2000] [-User DOMÄNE\name]

  - kopiert oxygen-agent.exe nach "C:\Program Files\remotelyOxygen"
  - Datenordner C:\ProgramData\remotelyOxygen nur für SYSTEM, Administratoren und den Benutzer
  - Firewall-Regel nur für oxygen-agent.exe auf dem Port
  - Aufgabenplanung: Start bei Anmeldung, höchste Rechte, automatischer Neustart
  Ab Phase 2 wird daraus ein Windows-Dienst (Sperrbildschirm/UAC bedienbar).
#>
param(
    [int]$Port = 2000,
    [string]$User = "$env:USERDOMAIN\$env:USERNAME",
    [string]$Exe = (Join-Path $PSScriptRoot 'oxygen-agent-windows-amd64.exe'),
    [ValidateSet('Any', 'Domain', 'Private', 'Public')][string[]]$FirewallProfile = @('Domain', 'Private')
)
$ErrorActionPreference = 'Stop'
if (-not (Test-Path $Exe)) { throw "$Exe nicht gefunden" }
$dir = Join-Path $env:ProgramFiles 'remotelyOxygen'
$bin = Join-Path $dir 'oxygen-agent.exe'
$data = Join-Path $env:ProgramData 'remotelyOxygen'

Stop-ScheduledTask -TaskName 'remotelyOxygen' -ErrorAction SilentlyContinue
Get-Process oxygen-agent -ErrorAction SilentlyContinue | Stop-Process -Force
New-Item -ItemType Directory -Force $dir, $data | Out-Null
Copy-Item $Exe $bin -Force
& icacls $data /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' "${User}:(OI)(CI)M" | Out-Null
& $bin -data $data -listen ":$Port" -init | Write-Host

Get-NetFirewallRule -DisplayName 'remotelyOxygen' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName 'remotelyOxygen' -Direction Inbound -Protocol TCP -LocalPort $Port -Program $bin `
    -Action Allow -Profile $FirewallProfile | Out-Null

$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Seconds 0) -RestartCount 999 `
    -RestartInterval (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName 'remotelyOxygen' -Force -Settings $settings `
    -Action (New-ScheduledTaskAction -Execute $bin -Argument "-data `"$data`" -listen :$Port") `
    -Trigger (New-ScheduledTaskTrigger -AtLogOn -User $User) `
    -Principal (New-ScheduledTaskPrincipal -UserId $User -LogonType Interactive -RunLevel Highest) | Out-Null
Start-ScheduledTask -TaskName 'remotelyOxygen'
Write-Host "remotelyOxygen läuft: https://$env:COMPUTERNAME`:$Port  (Anmeldung mit Windows-Konto der Gruppe Administratoren)"
Write-Host "Konfiguration: $data\config.json, Audit: $data\audit.log"
