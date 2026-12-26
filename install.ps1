# Install takt on Windows (amd64 or arm64) where Git isn't installed; with
# Git, curl -fsSL https://takt.now/install | sh in Git Bash does the same.
# It installs into %LOCALAPPDATA%\takt\bin with no administrator and puts
# it on your PATH; then a short wizard joins this machine to a fleet it
# finds on the network (the fleet approves it by a code), or starts one.
# Usage:
#   irm https://takt.now/install.ps1 | iex
#   $env:TAKT_FROM_DIR = "C:\path\to\dist"; .\install.ps1
#   $env:TAKT_DRY_RUN = "1"; irm https://takt.now/install.ps1 | iex   # say what it would set up; change nothing
$ErrorActionPreference = "Stop"
$DryRun = $env:TAKT_DRY_RUN -eq "1"

$Version = if ($env:TAKT_VERSION) { $env:TAKT_VERSION } else { "0.4.1" }
$Arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
  "Arm64" { "arm64" }
  default { "amd64" }
}
$Archive = "takt_${Version}_windows_${Arch}.zip"
$InstallDir = if ($env:TAKT_INSTALL_DIR) { $env:TAKT_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "takt\bin" }
# Takt installed for the whole machine already (C:\ProgramData\takt): the
# download, unpacked in a folder of its own, updates that install through
# the wizard; no copy of its own goes in your folder or on your PATH.
$ProgramDataDir = if ($env:ProgramData) { $env:ProgramData } else { "C:\ProgramData" }
# Combined as strings: Join-Path refuses a drive that isn't there (C: in
# PowerShell on Linux, which runs this script's tests).
$MachineProgram = [System.IO.Path]::Combine($ProgramDataDir, "takt", "bin", "takt.exe")
$Machine = -not $env:TAKT_INSTALL_DIR -and (Test-Path ([System.IO.Path]::Combine($ProgramDataDir, "takt", "system.json"))) -and (Test-Path $MachineProgram)
if ($Machine) { $InstallDir = Join-Path ([System.IO.Path]::GetTempPath()) ("takt-update-" + [System.Guid]::NewGuid().ToString("N")) }
if (-not $DryRun) { New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null }

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("takt-install-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

try {
  $ZipPath = Join-Path $TmpDir $Archive
  $SumsPath = Join-Path $TmpDir "checksums.txt"
  if ($env:TAKT_FROM_DIR) {
    $LocalZip = Join-Path $env:TAKT_FROM_DIR $Archive
    if (-not (Test-Path $LocalZip)) { throw "Missing $LocalZip" }
    Copy-Item $LocalZip $ZipPath
    # Local files are yours; a checksums.txt beside them is checked too.
    $LocalSums = Join-Path $env:TAKT_FROM_DIR "checksums.txt"
    if (Test-Path $LocalSums) { Copy-Item $LocalSums $SumsPath }
  } else {
    $BaseUrl = if ($env:TAKT_RELEASE_URL) { $env:TAKT_RELEASE_URL } else { "https://github.com/crmne/takt/releases/download/v${Version}" }
    Write-Host "Downloading ${BaseUrl}/${Archive}..."
    # Windows PowerShell's progress bar redraws for every block it reads,
    # which made a 17 MB download take over a minute. It is put back after,
    # as this runs in the person's own session (irm ... | iex).
    $SavedProgress = $ProgressPreference
    $ProgressPreference = 'SilentlyContinue'
    try {
      try { Invoke-WebRequest -UseBasicParsing -Uri "${BaseUrl}/${Archive}" -OutFile $ZipPath }
      catch { throw "takt install: couldn't download ${BaseUrl}/${Archive} ($($_.Exception.GetBaseException().Message)); nothing was installed. Try again in a moment." }
      # The release's checksums.txt vouches for the download: without it, or
      # without a matching line in it, nothing is installed.
      try { Invoke-WebRequest -UseBasicParsing -Uri "${BaseUrl}/checksums.txt" -OutFile $SumsPath }
      catch { throw "takt install: couldn't download ${BaseUrl}/checksums.txt, so $Archive can't be verified; nothing was installed. Try again in a moment." }
    } finally { $ProgressPreference = $SavedProgress }
  }
  if (Test-Path $SumsPath) {
    $Expected = $null
    foreach ($line in Get-Content $SumsPath) {
      $f = -split $line
      if ($f.Count -ge 2 -and ($f[1] -eq $Archive -or $f[1] -eq "*$Archive")) { $Expected = $f[0].ToLower(); break }
    }
    if (-not $Expected) { throw "takt install: the release's checksums.txt has no line for $Archive, so it can't be verified; nothing was installed." }
    $Actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $ZipPath).Hash.ToLower()
    if ($Actual -ne $Expected) { throw "takt install: $Archive doesn't match the release's checksum (expected $Expected, got $Actual); nothing was installed. Download it again, and report it at https://github.com/crmne/takt/issues if it keeps happening." }
  }
  $Unpacked = Join-Path $TmpDir "x"
  Expand-Archive -Path $ZipPath -DestinationPath $Unpacked -Force
  if ($DryRun) {
    # Nothing installed: the wizard, run from the download, says what it
    # would set up.
    if ($Machine) {
      Write-Host "Would update Takt for the whole machine ($MachineProgram) to $Version"
    } else {
      Write-Host "Would install takt $Version to $(Join-Path $InstallDir 'takt.exe')"
      if (-not (($env:Path -split ";") -contains $InstallDir)) { Write-Host "Would add $InstallDir to your PATH" }
    }
    Write-Host ""
    & (Join-Path $Unpacked "takt.exe") install-wizard --dry-run
    return
  }
  # Run again over an install, the wizard updates it: it says from which
  # version.
  $Installed = if ($Machine) { $MachineProgram } else { Join-Path $InstallDir "takt.exe" }
  $script:From = if (Test-Path $Installed) { try { (& $Installed version 2>$null | Out-String).Trim() } catch { "" } } else { "" }
  # takt.exe, and takt-worker.exe, the windowless build Takt's Scheduled
  # Tasks run. Windows won't overwrite a program that runs (an upgrade
  # while the coordinator runs), but lets it be renamed aside first.
  foreach ($name in @("takt.exe", "takt-worker.exe")) {
    $src = Join-Path $Unpacked $name
    if (-not (Test-Path $src)) { continue }
    $dst = Join-Path $InstallDir $name
    Remove-Item "$dst.old" -Force -ErrorAction SilentlyContinue
    try { Copy-Item $src $dst -Force }
    catch {
      Move-Item $dst "$dst.old" -Force
      Copy-Item $src $dst -Force
    }
  }
} finally {
  Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
}

if ($Machine) {
  Write-Host "Takt runs for this whole machine already (version $script:From): updating it to $Version"
} else {
# Read and written as the registry keeps it, so %VARS% in it stay.
$EnvKey = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment", $true)
$UserPath = [string]$EnvKey.GetValue("Path", "", "DoNotExpandEnvironmentNames")
if (-not (($UserPath -split ";") -contains $InstallDir)) {
  $EnvKey.SetValue("Path", ((@($InstallDir) + @($UserPath -split ";" | Where-Object { $_ })) -join ";"), "ExpandString")
  # Setting a variable through .NET tells Windows the environment changed.
  [Environment]::SetEnvironmentVariable("TAKT_PATH_CHANGED", $null, "User")
  Write-Host "Added $InstallDir to your PATH: new windows find takt."
}
$EnvKey.Close()
if (-not (($env:Path -split ";") -contains $InstallDir)) { $env:Path = "$InstallDir;$env:Path" }
Write-Host "Takt $Version installed in $InstallDir"
}

# The wizard: join a fleet found on the network (it approves this machine
# by a code), or start a new fleet here. TAKT_JOIN=<code>, TAKT_COORDINATOR=1,
# TAKT_YES=1 and TAKT_NAME answer it; TAKT_NO_WIZARD=1 skips it. It installs
# Takt for the whole machine (Windows services, one User Account Control
# prompt); TAKT_USER=1 keeps it for you alone, with no administrator.
# takt.exe registers no Scheduled Task itself: it writes the PowerShell that
# does, which runs here, and a new fleet takes a second step once its
# coordinator runs (the wizard exits with 10 for it).
$answered = $env:TAKT_JOIN -or $env:TAKT_FLEET -or $env:TAKT_COORDINATOR -or $env:TAKT_YES
# Updating a whole-machine install asks nothing, so it runs even with no
# one to answer (over ssh).
if ($env:TAKT_NO_WIZARD -eq "1" -or (-not $answered -and -not $Machine -and [Console]::IsInputRedirected)) {
  if ($Machine) { Remove-Item -Recurse -Force $InstallDir -ErrorAction SilentlyContinue }
  Write-Host ""
  Write-Host "Next: run takt install-wizard to join a fleet or start one."
  return
}
$Exe = Join-Path $InstallDir "takt.exe"
$Tasks = Join-Path ([System.IO.Path]::GetTempPath()) ("takt-tasks-" + [System.Guid]::NewGuid().ToString("N") + ".ps1")
$FromArgs = if ($script:From) { @('--from', $script:From) } else { @() }
# What the wizard wrote runs here; when it fails, Takt isn't set up, and
# the installer stops with an error (an exit code of 1 for a script).
$RunTasks = {
  if (-not (Test-Path $Tasks)) { return }
  & powershell.exe -NoProfile -ExecutionPolicy Bypass -File $Tasks
  $code = $LASTEXITCODE
  Remove-Item $Tasks -Force -ErrorAction SilentlyContinue
  if ($code -ne 0) { throw "takt install: setting up Takt's services didn't finish (exit $code; what went wrong is above); run takt install-wizard to try again" }
}
& $Exe install-wizard --script $Tasks @FromArgs
$rc = $LASTEXITCODE
& $RunTasks
if ($rc -eq 10) {
  & $Exe install-wizard --continue --script $Tasks
  $rc = $LASTEXITCODE
  & $RunTasks
}
if ($Machine) { Remove-Item -Recurse -Force $InstallDir -ErrorAction SilentlyContinue }
if ($rc -ne 0) { throw "takt install: the wizard stopped (exit $rc); run takt install-wizard to try again" }
