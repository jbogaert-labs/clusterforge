# ClusterForge monitoring agent for Windows (cf-monagent): downloads the
# agent from your ClusterForge, checks its SHA-256 and installs it as the
# service "ClusterForge Monitoring Agent".
#
# In PowerShell as administrator (ClusterForge shows this command with the
# key of the host under Monitoring -> Hosts):
#   $env:CF_MON_SERVER='https://clusterforge.example'; $env:CF_MON_KEY='cfm_...'
#   irm https://clusterforge.example/install/monagent.ps1 | iex
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$server = "$env:CF_MON_SERVER".Trim().TrimEnd('/')
if (-not $server) { throw 'Set $env:CF_MON_SERVER to the address of ClusterForge, such as https://clusterforge.example' }
if (-not $env:CF_MON_KEY) { throw 'Set $env:CF_MON_KEY to the key of this host (ClusterForge: Monitoring -> Hosts -> Windows agent)' }
$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) { throw 'Run PowerShell as administrator' }
if (-not [Environment]::Is64BitOperatingSystem) { throw 'cf-monagent needs 64-bit Windows' }

$name = 'cf-monagent-windows-amd64.exe'
$dir = Join-Path $env:ProgramFiles 'ClusterForge'
$exe = Join-Path $dir 'cf-monagent.exe'
$tmp = Join-Path $env:TEMP ('cf-monagent-' + [guid]::NewGuid().ToString() + '.exe')

Write-Host "Downloading cf-monagent from $server"
Invoke-WebRequest -UseBasicParsing -Uri "$server/downloads/$name" -OutFile $tmp
$sum = Invoke-WebRequest -UseBasicParsing -Uri "$server/downloads/$name.sha256"
$text = if ($sum.Content -is [byte[]]) { [Text.Encoding]::ASCII.GetString($sum.Content) } else { [string]$sum.Content }
$want = ($text.Trim() -split '\s+')[0].ToLowerInvariant()
$have = (Get-FileHash -Algorithm SHA256 -LiteralPath $tmp).Hash.ToLowerInvariant()
if ($want -ne $have) {
    Remove-Item -LiteralPath $tmp -Force
    throw "SHA-256 of the download does not match ($have); not installed"
}

New-Item -ItemType Directory -Force -Path $dir | Out-Null
if (Get-Service -Name 'cf-monagent' -ErrorAction SilentlyContinue) {
    Stop-Service -Name 'cf-monagent' -Force -ErrorAction SilentlyContinue
}
Move-Item -LiteralPath $tmp -Destination $exe -Force
& $exe install -server $server
$code = $LASTEXITCODE
Remove-Item Env:CF_MON_KEY -ErrorAction SilentlyContinue
if ($code -ne 0) { throw "cf-monagent install failed ($code)" }
& $exe version
