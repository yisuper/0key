# 0key installer for Windows (PowerShell).
# Usage:
#   irm https://raw.githubusercontent.com/yisuper/0key/main/scripts/install.ps1 | iex
#
# Environment overrides:
#   ZEROKEY_VERSION      Release tag to install (default: latest release)
#   ZEROKEY_VARIANT      "gui" or "nogui" (default: gui)
#   ZEROKEY_INSTALL_DIR  Destination directory (default: $env:LOCALAPPDATA\0key\bin)
#   ZEROKEY_REPO         GitHub repo slug (default: yisuper/0key)
#   ZEROKEY_MODIFY_PATH  "1" to auto-add to User PATH, "0" to skip prompt

$ErrorActionPreference = "Stop"

$Repo = if ($env:ZEROKEY_REPO) { $env:ZEROKEY_REPO } else { "yisuper/0key" }
$Variant = if ($env:ZEROKEY_VARIANT) { $env:ZEROKEY_VARIANT } else { "gui" }
$InstallDir = if ($env:ZEROKEY_INSTALL_DIR) { $env:ZEROKEY_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "0key\bin" }

if ($Variant -notin @("gui", "nogui")) {
    throw "Invalid ZEROKEY_VARIANT '$Variant' (expected gui or nogui)"
}

$Arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLower()) {
    "x64"   { "amd64" }
    "arm64" { "arm64" }
    default { throw "Unsupported Windows architecture: $_" }
}

$Version = $env:ZEROKEY_VERSION
if (-not $Version) {
    try {
        $rel = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers @{ "User-Agent" = "0key-installer" }
        $Version = $rel.tag_name
    } catch {
        # Fallback to most recent prerelease when no stable release is published yet.
        $rels = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases?per_page=1" -Headers @{ "User-Agent" = "0key-installer" }
        if ($rels -and $rels.Count -gt 0) {
            $Version = $rels[0].tag_name
        }
    }
}

if (-not $Version) {
    throw "Could not determine latest release version for $Repo"
}

$Asset = "0key-windows-$Arch-$Variant.exe"
$BaseUrl = "https://github.com/$Repo/releases/download/$Version"
$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("0key-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TmpDir -Force | Out-Null

try {
    $TmpBin = Join-Path $TmpDir $Asset
    Write-Host "Installing 0key $Version (windows/$Arch, $Variant) -> $(Join-Path $InstallDir '0key.exe')"
    Invoke-WebRequest -Uri "$BaseUrl/$Asset" -OutFile $TmpBin -UseBasicParsing

    try {
        $ChecksumsPath = Join-Path $TmpDir "checksums.txt"
        Invoke-WebRequest -Uri "$BaseUrl/checksums.txt" -OutFile $ChecksumsPath -UseBasicParsing
        $Line = Select-String -Path $ChecksumsPath -Pattern "\s+$([regex]::Escape($Asset))$" | Select-Object -First 1
        if ($Line) {
            $Expected = ($Line.Line -split "\s+")[0].ToLower()
            $Actual = (Get-FileHash -Path $TmpBin -Algorithm SHA256).Hash.ToLower()
            if ($Actual -ne $Expected) {
                throw "SHA-256 checksum mismatch for $Asset (expected $Expected, got $Actual)"
            }
        }
    } catch {
        if ($_.Exception.Message -like "*checksum mismatch*") { throw }
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $DestBin = Join-Path $InstallDir "0key.exe"
    Move-Item -Path $TmpBin -Destination $DestBin -Force
    Write-Host "Installed 0key to $DestBin"
} finally {
    Remove-Item -Path $TmpDir -Recurse -Force -ErrorAction SilentlyContinue
}

# Check if $InstallDir is already in User PATH or current session PATH
$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
$PathEntries = @()
if ($UserPath) {
    $PathEntries = $UserPath.Split(";") | Where-Object { $_ -and $_.Trim() -ne "" } | ForEach-Object { $_.Trim().TrimEnd("\") }
}
$NormInstallDir = $InstallDir.Trim().TrimEnd("\")
$AlreadyInUserPath = $PathEntries | Where-Object { $_.ToLower() -eq $NormInstallDir.ToLower() }

if (-not $AlreadyInUserPath) {
    Write-Host ""
    Write-Host "Note: $InstallDir is not currently in your User PATH."

    $ShouldAdd = $false
    if ($env:ZEROKEY_MODIFY_PATH -eq "1" -or $env:ZEROKEY_MODIFY_PATH -eq "true") {
        $ShouldAdd = $true
    } elseif ($env:ZEROKEY_MODIFY_PATH -eq "0" -or $env:ZEROKEY_MODIFY_PATH -eq "false") {
        $ShouldAdd = $false
    } else {
        $Reply = Read-Host "Add $InstallDir to your User PATH environment variable automatically? [Y/n]"
        if ([string]::IsNullOrWhiteSpace($Reply) -or $Reply -match "^(y|yes)$") {
            $ShouldAdd = $true
        }
    }

    if ($ShouldAdd) {
        $NewUserPath = if ([string]::IsNullOrWhiteSpace($UserPath)) { $InstallDir } else { "$UserPath;$InstallDir" }
        [Environment]::SetEnvironmentVariable("Path", $NewUserPath, "User")
        if ($env:Path -notlike "*$NormInstallDir*") {
            $env:Path = "$InstallDir;$env:Path"
        }
        Write-Host "Added $InstallDir to User PATH (effective immediately in this session and future terminals)."
    } else {
        Write-Host "To add it manually, run in PowerShell:"
        Write-Host "  [Environment]::SetEnvironmentVariable('Path', [Environment]::GetEnvironmentVariable('Path', 'User') + ';$InstallDir', 'User')"
    }
}
