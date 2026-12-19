# Lädt den Virtual Display Driver (MIT, https://github.com/VirtualDrivers/Virtual-Display-Driver) in einer
# festen Version aus dem offiziellen Release und legt die Treiberdateien nach dist\vdd-x64 und dist\vdd-arm64.
# Abbruch, wenn die Katalogsignatur nicht gültig ist oder das Paket nicht das erwartete Gerät beschreibt.
param([ValidatePattern('^[0-9.]+$')][string]$Version = '26.12.2')
$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
$base = "https://github.com/VirtualDrivers/Virtual-Display-Driver/releases/download/$Version"
foreach ($a in @(@{ Arch = 'x64'; File = 'VirtualDisplayDriver-x64.Driver.Only.zip' }, @{ Arch = 'arm64'; File = 'VirtualDisplayDriver-ARM64.Driver.Only.zip' })) {
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("vdd-" + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    $zip = Join-Path $tmp $a.File
    Invoke-WebRequest -Uri "$base/$($a.File)" -OutFile $zip -UseBasicParsing
    Write-Host "$($a.File) SHA256 $((Get-FileHash $zip -Algorithm SHA256).Hash)"
    Expand-Archive -LiteralPath $zip -DestinationPath (Join-Path $tmp 'x')
    $inf = Get-ChildItem -LiteralPath (Join-Path $tmp 'x') -Recurse -Filter 'MttVDD.inf' | Select-Object -First 1
    if (-not $inf) { throw "MttVDD.inf fehlt in $($a.File)" }
    if (-not (Select-String -LiteralPath $inf.FullName -SimpleMatch 'Root\MttVDD' -Quiet)) { throw 'unerwartete Hardware-ID' }
    $cat = Get-ChildItem -LiteralPath $inf.DirectoryName -Filter '*.cat' | Select-Object -First 1
    if (-not $cat) { throw 'Katalogdatei fehlt' }
    $sig = Get-AuthenticodeSignature -LiteralPath $cat.FullName
    if ($sig.Status -ne 'Valid') { throw "Katalogsignatur $($sig.Status): $($sig.StatusMessage)" }
    Write-Host "signiert von: $($sig.SignerCertificate.Subject) ($($sig.SignerCertificate.Thumbprint))"
    $dst = "dist/vdd-$($a.Arch)"
    New-Item -ItemType Directory -Force -Path $dst | Out-Null
    Copy-Item -Path (Join-Path $inf.DirectoryName '*') -Destination $dst -Recurse -Force
    Get-ChildItem $dst | ForEach-Object { Write-Host ("  {0}  {1}" -f (Get-FileHash $_.FullName -Algorithm SHA256).Hash, $_.Name) }
    Remove-Item -LiteralPath $tmp -Recurse -Force
}
