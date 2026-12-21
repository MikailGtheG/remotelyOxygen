# Baut dist\remotelyOxygen-Setup.exe mit Inno Setup 6 und NSIS (32-Bit-Auswahl).
# Vorher legacy/build.sh <Version> dist mit dem Go-1.10.8-Werkzeug ausführen.
# Erwartet dist\oxygen-setup.exe sowie Agent und Helfer (oxygen-agent-/oxygen-helper-windows-amd64.exe und -arm64.exe).
#   pwsh scripts/setup.ps1 -Version 0.2.1
param([Parameter(Mandatory)][ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$')][string]$Version)
$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
foreach ($f in 'oxygen-legacy-agent-windows-386.exe', 'oxygen-setup.exe', 'oxygen-agent-windows-amd64.exe', 'oxygen-agent-windows-arm64.exe', 'oxygen-helper-windows-amd64.exe', 'oxygen-helper-windows-arm64.exe') {
    if (-not (Test-Path "dist/$f")) { throw "dist/$f fehlt" }
}
foreach ($d in 'vdd-x64', 'vdd-arm64') {
    if (-not (Test-Path "dist/$d/MttVDD.inf")) { throw "dist/$d fehlt – zuerst scripts/fetch-vdd.ps1 ausführen" }
}
foreach ($arch in 'amd64','arm64') {
    $oldArch = $env:GOARCH
    try {
        $env:GOARCH = $arch
        go build -trimpath -buildvcs=false -ldflags '-s -w' -o "dist/oxygen-service-$arch.exe" ./cmd/oxygen-service
        if ($LASTEXITCODE) { throw "Dienst für $arch konnte nicht gebaut werden" }
    } finally { $env:GOARCH = $oldArch }
}
$iscc = Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 6\ISCC.exe'
if (-not (Test-Path $iscc)) {
    choco install innosetup -y --no-progress | Out-Null
    if (-not (Test-Path $iscc)) { throw 'Inno Setup 6 nicht gefunden' }
}
& $iscc /Qp "/DAppVer=$Version" deploy/windows/setup.iss
if ($LASTEXITCODE) { throw "ISCC: $LASTEXITCODE" }
$nsis = Join-Path ${env:ProgramFiles(x86)} 'NSIS\makensis.exe'
if (-not (Test-Path $nsis)) {
    choco install nsis -y --no-progress | Out-Null
    if (-not (Test-Path $nsis)) { throw 'NSIS fehlt' }
}
& $nsis /V3 deploy/windows/universal.nsi
if ($LASTEXITCODE) { throw "NSIS: $LASTEXITCODE" }
$h = (Get-FileHash dist/remotelyOxygen-Setup.exe -Algorithm SHA256).Hash.ToLower()
"$h  remotelyOxygen-Setup.exe" | Out-File -Encoding ascii dist/remotelyOxygen-Setup.exe.sha256
Write-Host "dist/remotelyOxygen-Setup.exe  SHA-256 $h"
