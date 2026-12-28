param(
    [string]$Upstream = '../server',
    [string]$Commit = '',
    [switch]$Check
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
$configPath = Join-Path $root 'UPSTREAM.json'
$config = Get-Content -Raw -Encoding UTF8 $configPath | ConvertFrom-Json
if (![IO.Path]::IsPathRooted($Upstream)) { $Upstream = Join-Path $root $Upstream }
$target = Join-Path $root $config.target
$latin1 = [Text.Encoding]::GetEncoding(28591)
$utf8 = New-Object Text.UTF8Encoding($false)

if ($Check -and $Commit) { throw 'Use either -Check or -Commit' }
if (!(Test-Path -LiteralPath $Upstream)) { throw "Upstream repository not found: $Upstream" }

function Resolve-Commit([string]$Reference) {
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    $full = & git -C $Upstream rev-parse --verify --quiet "$Reference^{commit}" 2>$null
    $code = $LASTEXITCODE
    $ErrorActionPreference = $previous
    if ($code) { throw "Commit $Reference is not in $Upstream" }
    return $full
}

function Test-Excluded([string]$Path) {
    if ($config.include -and ($config.include -contains $Path)) { return $false }
    foreach ($pattern in $config.exclude) { if ($Path -like $pattern) { return $true } }
    return $false
}

function Get-UpstreamFiles([string]$Reference) {
    $temp = Join-Path ([IO.Path]::GetTempPath()) "openflux-sync-$([guid]::NewGuid().ToString('N'))"
    New-Item -ItemType Directory $temp | Out-Null
    try {
        & git -C $Upstream -c core.autocrlf=false archive --format=tar -o "$temp/source.tar" $Reference -- $config.directories
        if ($LASTEXITCODE) { throw 'git archive failed' }
        New-Item -ItemType Directory "$temp/tree" | Out-Null
        & tar -xf "$temp/source.tar" -C "$temp/tree"
        if ($LASTEXITCODE) { throw 'tar failed' }
        $base = (Get-Item "$temp/tree").FullName
        $files = @{}
        foreach ($file in Get-ChildItem $base -Recurse -File) {
            $path = $file.FullName.Substring($base.Length + 1).Replace('\', '/')
            if (Test-Excluded $path) { continue }
            $text = $latin1.GetString([IO.File]::ReadAllBytes($file.FullName)).Replace("`r`n", "`n")
            $files[$path] = $text.Replace($config.module, $config.targetModule)
        }
        return $files
    } finally {
        Remove-Item -LiteralPath $temp -Recurse -Force
    }
}

function Get-TargetFiles {
    $files = @{}
    if (!(Test-Path -LiteralPath $target)) { return $files }
    $base = (Get-Item $target).FullName
    foreach ($file in Get-ChildItem $base -Recurse -File) {
        $path = $file.FullName.Substring($base.Length + 1).Replace('\', '/')
        $files[$path] = $latin1.GetString([IO.File]::ReadAllBytes($file.FullName)).Replace("`r`n", "`n")
    }
    return $files
}

function Compare-Files($Expected, $Actual) {
    foreach ($path in @($Expected.Keys) + @($Actual.Keys) | Sort-Object -Unique) {
        if (!$Actual.ContainsKey($path)) { "missing  $path" }
        elseif (!$Expected.ContainsKey($path)) { "extra    $path" }
        elseif ($Expected[$path] -cne $Actual[$path]) { "changed  $path" }
    }
}

$pinned = Resolve-Commit $config.commit
$expected = Get-UpstreamFiles $pinned
$differences = @(Compare-Files $expected (Get-TargetFiles))
if ((Get-Content -Raw -Encoding UTF8 (Join-Path $root 'THIRD_PARTY_NOTICES.md')) -notmatch $pinned) {
    $differences += 'notices  THIRD_PARTY_NOTICES.md does not name the pinned commit'
}
if ($differences.Count) {
    $differences | Write-Output
    throw "$($differences.Count) differences from $pinned"
}
if ($Check -or !$Commit) {
    Write-Output "$($expected.Count) of $($expected.Count) files match $pinned"
    return
}

$next = Resolve-Commit $Commit
$files = Get-UpstreamFiles $next
foreach ($path in $expected.Keys) {
    if (!$files.ContainsKey($path)) { Remove-Item -LiteralPath (Join-Path $target $path) }
}
foreach ($path in $files.Keys) {
    if ($expected.ContainsKey($path) -and $expected[$path] -ceq $files[$path]) { continue }
    $destination = Join-Path $target $path
    New-Item -ItemType Directory -Force (Split-Path $destination) | Out-Null
    [IO.File]::WriteAllBytes($destination, $latin1.GetBytes($files[$path]))
}
foreach ($name in 'UPSTREAM.json', 'THIRD_PARTY_NOTICES.md') {
    $path = Join-Path $root $name
    [IO.File]::WriteAllText($path, [IO.File]::ReadAllText($path).Replace($pinned, $next), $utf8)
}
Write-Output "Updated $($files.Count) files from $pinned to $next"
Write-Output 'Review the dates in THIRD_PARTY_NOTICES.md and README.md, then run gofmt, go mod tidy and go test ./...'
