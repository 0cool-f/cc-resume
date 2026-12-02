# install.ps1 installs the cc-resume release build for Windows (amd64 or arm64)
# as cc-resume.exe in %LOCALAPPDATA%\Microsoft\WindowsApps, a directory that is
# on the user PATH by default, after checking it against the release's
# SHA256SUMS:
#
#   irm https://raw.githubusercontent.com/0cool-f/cc-resume/main/install.ps1 | iex
#
# Run it again to update. It works in Windows PowerShell 5.1 and PowerShell 7,
# never needs administrator rights and never changes PATH.
#
# Environment:
#   CC_RESUME_VERSION      a release tag to install instead of the latest, e.g. v0.1.0
#   CC_RESUME_INSTALL_DIR  the directory to install into
#   CC_RESUME_BASE_URL     the directory the files are downloaded from (mirrors, tests)
#
# The whole script is the function Install-CcResume, called on the last line,
# so a download that the network cuts short never runs a partial script and
# the strict settings never leak into the caller's session.

function Install-CcResume {
    Set-StrictMode -Version 3.0
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'

    $repo = '0cool-f/cc-resume'

    # Windows PowerShell 5.1 does not offer TLS 1.2 by default.
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    # A 32-bit process on a 64-bit system reports the real architecture in
    # PROCESSOR_ARCHITEW6432.
    $machine = $env:PROCESSOR_ARCHITEW6432
    if (-not $machine) { $machine = $env:PROCESSOR_ARCHITECTURE }
    switch ($machine) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "cc-resume install: there is no release build for $machine" }
    }

    $version = $env:CC_RESUME_VERSION
    if (-not $version) { $version = 'latest' }
    if ($env:CC_RESUME_BASE_URL) {
        $base = $env:CC_RESUME_BASE_URL.TrimEnd('/')
    } elseif ($version -eq 'latest') {
        $base = "https://github.com/$repo/releases/latest/download"
    } else {
        $base = "https://github.com/$repo/releases/download/$version"
    }

    $dir = $env:CC_RESUME_INSTALL_DIR
    if (-not $dir) {
        if (-not $env:LOCALAPPDATA) { throw 'cc-resume install: LOCALAPPDATA is not set' }
        $dir = Join-Path $env:LOCALAPPDATA 'Microsoft\WindowsApps'
    }
    $file = "cc-resume_windows_$arch.exe"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('cc-resume-install-' + [IO.Path]::GetRandomFileName())
    $staged = $null
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Host "cc-resume install: downloading $file ($version)"
        Invoke-WebRequest -UseBasicParsing -Uri "$base/$file" -OutFile (Join-Path $tmp $file)
        Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile (Join-Path $tmp 'SHA256SUMS')

        $want = $null
        foreach ($line in Get-Content -LiteralPath (Join-Path $tmp 'SHA256SUMS')) {
            if ($line -match '^([0-9A-Fa-f]{64}) [ *](.+)$' -and $Matches[2] -eq $file) {
                $want = $Matches[1]
                break
            }
        }
        if (-not $want) { throw "cc-resume install: SHA256SUMS lists no $file" }
        $got = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $tmp $file)).Hash
        if ($got -ne $want) {
            throw "cc-resume install: checksum mismatch for ${file}: the download is damaged or was altered"
        }

        $out = & (Join-Path $tmp $file) --version 2>&1
        if ($LASTEXITCODE -ne 0) { throw 'cc-resume install: the downloaded binary does not run on this system' }

        # Staged next to the target and moved over it, so an interrupted
        # install never leaves a partial cc-resume.exe.
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        $staged = Join-Path $dir ('.cc-resume.new.' + [IO.Path]::GetRandomFileName() + '.exe')
        Copy-Item -LiteralPath (Join-Path $tmp $file) -Destination $staged
        $target = Join-Path $dir 'cc-resume.exe'
        # Windows refuses to replace the image of a running process.
        try {
            Move-Item -LiteralPath $staged -Destination $target -Force
        } catch {
            throw "cc-resume install: could not replace ${target}; close every running cc-resume and run the installer again ($($_.Exception.Message))"
        }
        $staged = $null
        Write-Host "cc-resume install: installed $out as $target"

        $full = [IO.Path]::GetFullPath($dir).TrimEnd('\')
        $onPath = $false
        foreach ($p in ($env:Path -split ';')) {
            if ($p.Trim('"', ' ').TrimEnd('\') -ieq $full) { $onPath = $true }
        }
        if (-not $onPath) {
            Write-Host "cc-resume install: $dir is not in PATH; add it in Settings > System > About > Advanced system settings > Environment Variables"
        }
    } finally {
        if ($staged -and (Test-Path -LiteralPath $staged)) { Remove-Item -LiteralPath $staged -Force }
        Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }
}

Install-CcResume
