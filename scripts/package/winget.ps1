# Validate the WinGet manifests, install from them and remove the program again.
# Only for disposable machines, because it changes a WinGet setting.
param([Parameter(Mandatory)][string]$Dist, [Parameter(Mandatory)][string]$Manifests)
$ErrorActionPreference = 'Stop'

function Invoke-WinGet {
    Write-Output "== winget $args"
    winget @args
    $script:code = $LASTEXITCODE
    Write-Output ("exit code 0x{0:X8}" -f $script:code)
}

# A blocked job is green, so the summary of the run states what was tested.
function Write-Result([string]$Text) {
    Write-Output $Text
    if ($env:GITHUB_STEP_SUMMARY) { "WinGet on $([Runtime.InteropServices.RuntimeInformation]::OSArchitecture): $Text" >> $env:GITHUB_STEP_SUMMARY }
}
function Write-Blocked([string]$Reason) {
    Write-Output "::warning title=WinGet::BLOCKED: $Reason"
    Write-Result "**BLOCKED**, $Reason"
}

if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
    Write-Blocked 'this runner has no winget, so the manifests were neither validated nor installed'
    exit 0
}
winget --version

Invoke-WinGet validate --manifest $Manifests --disable-interactivity
# 0x8A150028 means valid with warnings, which are printed above.
if ($code -ne 0 -and ('{0:X8}' -f $code) -ne '8A150028') { throw 'the manifests are not valid' }

Invoke-WinGet settings --enable LocalManifestFiles
if ($code -ne 0) {
    Write-Blocked 'this runner does not allow local manifests, so only validation passed'
    exit 0
}

# The Microsoft Store source asks for an agreement and is not needed here.
Invoke-WinGet source remove --name msstore --disable-interactivity
if ($code -ne 0) { throw 'the store source is still there' }

$server = Start-Process python -ArgumentList '-m', 'http.server', '8000', '--bind', '127.0.0.1', '--directory', $Dist -PassThru -WindowStyle Hidden
try {
    $provenance = Get-Content (Join-Path $Dist provenance.json) -Raw | ConvertFrom-Json
    $env:NUNTIUS_HOME = Join-Path $env:RUNNER_TEMP 'home'
    foreach ($try in 1..20) {
        try { Invoke-WebRequest http://localhost:8000/provenance.json -OutFile (Join-Path $env:RUNNER_TEMP probe) ; break } catch { Start-Sleep 1 }
    }
    Invoke-WinGet install --manifest $Manifests --disable-interactivity
    if ($code -ne 0) { throw 'the installation failed' }

    # The current PATH is older than the installation.
    $links = @("$env:LOCALAPPDATA\Microsoft\WinGet\Links\nuntius.exe", "$env:ProgramFiles\WinGet\Links\nuntius.exe")
    $packages = @("$env:LOCALAPPDATA\Microsoft\WinGet\Packages", "$env:ProgramFiles\WinGet\Packages") | Where-Object { Test-Path $_ }
    $program = @($links | Where-Object { Test-Path $_ }) + @(Get-ChildItem $packages -Recurse -Filter nuntius.exe | ForEach-Object FullName) | Select-Object -First 1
    if (-not $program) { throw 'nuntius.exe was not installed' }
    Write-Output "installed as $program"
    $info = & $program version --json | ConvertFrom-Json
    $info
    if ($info.version -ne $provenance.version) { throw "version $($info.version) is not $($provenance.version)" }
    $arch = $info.platform.Split('/')[1]
    $native = if ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq 'Arm64') { 'arm64' } else { 'amd64' }
    if ($arch -ne $native) { throw "installed $arch on $native" }
    $want = ($provenance.binaries | Where-Object arch -EQ $arch).sha256
    if ((Get-FileHash $program).Hash -ne $want) { throw 'the installed program is not the one in the provenance' }
    if (Get-Process nuntius -ErrorAction SilentlyContinue) { throw 'a process started' }
    & $program snapshot before

    # A package from a local manifest belongs to no source, so WinGet knows it
    # only by the name in the list of installed programs.
    Invoke-WinGet list --name Nuntius --exact --disable-interactivity
    Invoke-WinGet uninstall --name Nuntius --exact --disable-interactivity
    if ($code -ne 0) { throw 'the removal failed' }
    if (Test-Path $program) { throw 'the program is still there' }
    if (-not (Test-Path (Join-Path $env:NUNTIUS_HOME 'snapshots\before.json'))) { throw 'the snapshot is gone' }
    Write-Result 'installation and removal passed'
}
finally {
    Stop-Process -Id $server.Id
}
