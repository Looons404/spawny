# Spawny installer for Windows (PowerShell 5.1 or later).
#
#   irm https://raw.githubusercontent.com/looons404/spawny/main/install.ps1 | iex
#
# Downloads the latest release from GitHub, checks its checksum, installs
# spawny.exe, and puts both Spawny and its command directory (where the
# `claude`, `codex`, `pi`... shortcuts go) in your user PATH. Running it again
# updates Spawny (so does `spawny update spawny`).
#
# Settings (environment variables):
#   SPAWNY_VERSION       install this version instead of the latest (v0.2.0)
#   SPAWNY_INSTALL_DIR   where spawny.exe goes (default: %LocalAppData%\Programs\spawny)
#   GITHUB_TOKEN/GH_TOKEN  token for a private repository; a logged-in `gh`
#                        CLI is used as well when needed
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # Invoke-WebRequest is very slow with it
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$Repo = 'looons404/spawny'
$Api = "https://api.github.com/repos/$Repo"

$InstallDir = $env:SPAWNY_INSTALL_DIR
if (-not $InstallDir) { $InstallDir = Join-Path $env:LOCALAPPDATA 'Programs\spawny' }
$ShimDirDefault = $env:SPAWNY_BIN_DIR
if (-not $ShimDirDefault) { $ShimDirDefault = Join-Path $env:LOCALAPPDATA 'spawny\bin' }

$Token = $env:GITHUB_TOKEN
if (-not $Token) { $Token = $env:GH_TOKEN }

function Get-Headers([string]$Accept) {
    $h = @{ 'Accept' = $Accept; 'User-Agent' = 'spawny-installer' }
    if ($script:Token) { $h['Authorization'] = "Bearer $script:Token" }
    return $h
}

function Get-Release {
    if ($env:SPAWNY_VERSION) {
        $v = $env:SPAWNY_VERSION
        if (-not $v.StartsWith('v')) { $v = "v$v" }
        $url = "$Api/releases/tags/$v"
    } else {
        $url = "$Api/releases/latest"
    }
    try {
        return Invoke-RestMethod -Uri $url -Headers (Get-Headers 'application/vnd.github+json')
    } catch {
        if (-not $script:Token -and (Get-Command gh -ErrorAction SilentlyContinue)) {
            $t = (& gh auth token 2>$null)
            if ($t) {
                $script:Token = $t.Trim()
                return Invoke-RestMethod -Uri $url -Headers (Get-Headers 'application/vnd.github+json')
            }
        }
        throw "Cannot read release information from $url. If the repository is private, set GITHUB_TOKEN or log in with 'gh auth login'."
    }
}

function Save-Asset($Release, [string]$Name, [string]$OutFile) {
    $asset = $Release.assets | Where-Object { $_.name -eq $Name } | Select-Object -First 1
    if (-not $asset) { return $false }
    Invoke-WebRequest -Uri $asset.url -Headers (Get-Headers 'application/octet-stream') -OutFile $OutFile -UseBasicParsing
    return $true
}

function Add-UserPath([string[]]$Dirs) {
    $current = [Environment]::GetEnvironmentVariable('Path', 'User')
    $parts = @()
    if ($current) { $parts = $current.Split(';') | Where-Object { $_ } }
    $norm = { param($p) $p.TrimEnd('\').ToLowerInvariant() }
    $wanted = $Dirs | ForEach-Object { & $norm $_ }
    # Our directories go first (shortcuts must win over other installs), once.
    $rest = $parts | Where-Object { $wanted -notcontains (& $norm $_) }
    $new = (@($Dirs) + @($rest)) -join ';'
    if ($new -ne $current) {
        [Environment]::SetEnvironmentVariable('Path', $new, 'User')
        Write-Host 'User PATH updated.'
    }
    # This session too.
    $session = $env:Path.Split(';') | Where-Object { $_ -and ($wanted -notcontains (& $norm $_)) }
    $env:Path = (@($Dirs) + @($session)) -join ';'
}

switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { $arch = 'amd64' }
    'ARM64' { $arch = 'arm64' }
    default { throw "Unsupported CPU: $env:PROCESSOR_ARCHITECTURE" }
}

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("spawny-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    $release = Get-Release
    $tag = $release.tag_name
    $archive = "spawny_$($tag.TrimStart('v'))_windows_$arch.zip"
    Write-Host "Installing Spawny $tag (windows/$arch)..."

    $zip = Join-Path $tmp $archive
    if (-not (Save-Asset $release $archive $zip)) { throw "Release $tag has no $archive" }

    $sums = Join-Path $tmp 'checksums.txt'
    if (Save-Asset $release 'checksums.txt' $sums) {
        $line = Get-Content $sums | Where-Object { ($_ -split '\s+')[1] -eq $archive } | Select-Object -First 1
        $want = ($line -split '\s+')[0]
        $got = (Get-FileHash -Algorithm SHA256 $zip).Hash.ToLowerInvariant()
        if ($want -ne $got) { throw "Checksum mismatch for $archive" }
    } else {
        Write-Warning 'checksums.txt not found: checksum not verified'
    }

    $extract = Join-Path $tmp 'x'
    Expand-Archive -Path $zip -DestinationPath $extract -Force
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    $exe = Join-Path $InstallDir 'spawny.exe'
    if (Test-Path $exe) {
        # A running exe cannot be overwritten but can be renamed.
        $old = "$exe.old"
        Remove-Item $old -Force -ErrorAction SilentlyContinue
        Rename-Item $exe (Split-Path $old -Leaf) -ErrorAction SilentlyContinue
    }
    Copy-Item (Join-Path $extract 'spawny.exe') $exe -Force
    Remove-Item "$exe.old" -Force -ErrorAction SilentlyContinue
    Write-Host "Installed $exe ($(& $exe --version))"

    $shimDir = $null
    try { $shimDir = (& $exe link --dir 2>$null) } catch { }
    if ($LASTEXITCODE -ne 0 -or -not $shimDir) { $shimDir = $ShimDirDefault }
    $shimDir = "$shimDir".Trim()
    New-Item -ItemType Directory -Force -Path $shimDir | Out-Null

    Add-UserPath @($shimDir, $InstallDir)

    if (Get-Command podman -ErrorAction SilentlyContinue) {
        $out = (& $exe link 2>&1 | Out-String)
        if ($out -match '-> spawny run') {
            Write-Host ''
            Write-Host 'Commands that now start through Spawny:'
            $out.Split("`n") | Where-Object { $_ -match '-> spawny run|^note:|^      ' } | ForEach-Object { Write-Host "  $($_.TrimEnd())" }
        }
    } else {
        Write-Host ''
        Write-Host 'Podman is not installed yet: install Podman Desktop or the Podman CLI, run'
        Write-Host '"podman machine init" and "podman machine start", then "spawny doctor".'
    }

    Write-Host ''
    Write-Host 'Done. Open a new terminal, then:'
    Write-Host '  cd your-project'
    Write-Host '  spawny            # pick an agent'
    Write-Host '  claude            # or start one directly once it is installed (spawny build claude)'
} finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
