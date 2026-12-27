param(
    [string]$OutputDir = "",
    [switch]$SkipTests
)

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if ([string]::IsNullOrWhiteSpace($OutputDir)) { $OutputDir = Join-Path $repo 'dist\windows' }
New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null
$OutputDir = (Resolve-Path $OutputDir).Path
$guiSource = Join-Path $repo 'windows\OpenFluxRelay'

$go = (Get-Command go -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty Source)
if (-not $go) {
    $candidate = 'D:\acheck\go-sdk\go\bin\go.exe'
    if (Test-Path $candidate) { $go = $candidate }
}
if (-not $go) { throw 'Go toolchain not found (go in PATH or D:\acheck\go-sdk\go\bin\go.exe).' }

$csc = $null
$vsRoots = @(
    'C:\Program Files (x86)\Microsoft Visual Studio\18\BuildTools',
    'C:\Program Files\Microsoft Visual Studio\18\BuildTools',
    'C:\Program Files (x86)\Microsoft Visual Studio\2022\BuildTools',
    'C:\Program Files\Microsoft Visual Studio\2022\Community'
)
foreach ($root in $vsRoots) {
    $candidate = Join-Path $root 'MSBuild\Current\Bin\Roslyn\csc.exe'
    if (Test-Path $candidate) { $csc = $candidate; break }
}
if (-not $csc) {
    $candidate = 'C:\Windows\Microsoft.NET\Framework64\v4.0.30319\csc.exe'
    if (Test-Path $candidate) { $csc = $candidate }
}
if (-not $csc) { throw 'C# compiler (Roslyn csc.exe or .NET Framework csc.exe) not found.' }

$fx = 'C:\Windows\Microsoft.NET\Framework64\v4.0.30319'
if (-not (Test-Path (Join-Path $fx 'PresentationFramework.dll'))) {
    $wpfPath = Join-Path $fx 'WPF'
} else {
    $wpfPath = $fx
}
if (-not (Test-Path (Join-Path $wpfPath 'PresentationFramework.dll'))) {
    throw "WPF assemblies not found under $wpfPath"
}

Push-Location $repo
try {
    & $go build ./...
    if ($LASTEXITCODE -ne 0) { throw 'go build ./... failed' }
    if (-not $SkipTests) {
        & $go test ./internal/relay ./cmd/openflux-relay ./internal/provision -count=1
        if ($LASTEXITCODE -ne 0) { throw 'go test failed' }
    }
    & $go build -trimpath -ldflags '-s -w' -o (Join-Path $OutputDir 'openflux-relay.exe') ./cmd/openflux-relay
    if ($LASTEXITCODE -ne 0) { throw 'Windows CLI build failed' }

    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $linuxDir = Join-Path $repo 'dist\linux'
    New-Item -ItemType Directory -Force -Path $linuxDir | Out-Null
    & $go build -trimpath -ldflags '-s -w' -o (Join-Path $linuxDir 'openflux-relay') ./cmd/openflux-relay
    $code = $LASTEXITCODE
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    if ($code -ne 0) { throw 'Linux CLI build failed' }
} finally {
    Pop-Location
}

$sourceFiles = Get-ChildItem -Path $guiSource -Filter '*.cs' | Sort-Object Name | ForEach-Object { $_.FullName }
$outExe = Join-Path $OutputDir 'OpenFluxRelay.exe'
$arguments = @(
    '/nologo', '/target:winexe', '/langversion:latest', '/optimize+', '/debug:pdbonly',
    ('/out:' + $outExe),
    ('/lib:' + $fx), ('/lib:' + $wpfPath),
    '/r:mscorlib.dll', '/r:System.dll', '/r:System.Core.dll', '/r:System.Web.Extensions.dll',
    '/r:System.Security.dll', '/r:System.Xaml.dll', '/r:WindowsBase.dll',
    '/r:PresentationCore.dll', '/r:PresentationFramework.dll',
    ('/resource:' + (Join-Path $guiSource 'Theme.xaml') + ',OpenFluxRelay.Theme.xaml')
)
$arguments += $sourceFiles
& $csc @arguments
if ($LASTEXITCODE -ne 0) { throw 'WPF GUI build failed' }

Write-Host "Built:"
Write-Host "  $(Join-Path $OutputDir 'OpenFluxRelay.exe')"
Write-Host "  $(Join-Path $OutputDir 'openflux-relay.exe')"
Write-Host "  $(Join-Path $repo 'dist\linux\openflux-relay')"
