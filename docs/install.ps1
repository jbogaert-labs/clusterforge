# ClusterForge: install or update on Windows with Docker Desktop, in one line.
#
#   irm https://docs.jbogaert.be/clusterforge/install.ps1 | iex
#
# Running the same line again updates: it keeps your .env (secrets, settings),
# backs up the database, pulls the new images and restarts.
#
# Options (environment variables, e.g. $env:CF_LANGUAGE = 'nl' before the line):
#   CF_DIR          install directory                  (default %USERPROFILE%\clusterforge)
#   CF_BIND         address of the web interface       (default 127.0.0.1 = this PC only)
#   CF_LANGUAGE     default interface language, en|nl  (default en)
#   CF_VERSION      image tag for a new install        (default latest)
#   NONINTERACTIVE  1 = ask nothing (installs Docker Desktop when it is missing)
#   CF_SKIP_CHECKS  1 = continue below the minimum requirements
#
# Minimum: 64-bit Windows 10/11 with Docker Desktop (WSL 2), 2 CPU cores,
# 4 GB RAM, 10 GB free disk. Recommended: 2-4 cores, 8 GB RAM, 20 GB SSD.
# Docs: https://docs.jbogaert.be/clusterforge/install/

& {
  $ErrorActionPreference = 'Stop'
  Set-StrictMode -Version 2

  $App = 'clusterforge'
  $GhRepo = 'jbogaert-labs/clusterforge'
  $ImageRepo = if ($env:CF_IMAGE_REPO) { $env:CF_IMAGE_REPO } else { 'ghcr.io/jbogaert-labs/clusterforge-server' }
  $Docs = 'https://docs.jbogaert.be/clusterforge/'
  # compose.yaml comes from the tag of the version that is installed, never
  # from main (ReleaseTag below). CF_COMPOSE_URL overrides it.
  $ComposeUrl = $env:CF_COMPOSE_URL
  $Dir = if ($env:CF_DIR) { $env:CF_DIR } else { Join-Path $env:USERPROFILE $App }

  # ClusterForge needs ~1 GB itself (measured 14/12: ~410 MB at rest); Docker Desktop
  # and Windows need the rest, hence 4 GB. Keep these in step with the requirements table in README.md and docs/install(.nl).md.
  $MinCpu = 2;  $RecCpu = 2
  $MinRamGB = 4; $RecRamGB = 8
  $MinDiskGB = 10; $RecDiskGB = 20

  $NonInteractive = $env:NONINTERACTIVE -eq '1'
  $SkipChecks = $env:CF_SKIP_CHECKS -eq '1'

  function Say($m) { Write-Host "==> $m" -ForegroundColor Cyan }
  function Ok($m) { Write-Host "  + $m" -ForegroundColor Green }
  function Warn($m) { Write-Host "  ! $m" -ForegroundColor Yellow }
  # Stops the installer without closing the PowerShell window (iex runs in your session).
  function Fail($m) { throw "$m`nHelp: ${Docs}install/" }

  function AskYes($q) {
    if ($NonInteractive) { return $true }
    $a = Read-Host "$q [Y/n]"
    return -not ($a -match '^[nN]')
  }

  function BelowMin($m) {
    if ($SkipChecks) { Warn "$m (continuing: CF_SKIP_CHECKS=1)" } else { Fail "$m. Set `$env:CF_SKIP_CHECKS = '1' to try anyway." }
  }

  function Dc {
    & docker compose --project-directory $Dir -f (Join-Path $Dir 'compose.yaml') @args
  }

  function DcOk {
    Dc @args
    if ($LASTEXITCODE -ne 0) { Fail "docker compose $($args -join ' ') failed" }
  }

  function NewSecret {
    $b = New-Object byte[] 32
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($b) } finally { $rng.Dispose() }
    return -join ($b | ForEach-Object { $_.ToString('x2') })
  }

  # ReleaseTag is the git tag of the version to install: the given version,
  # or the latest release.
  function ReleaseTag($v) {
    if (-not $v -or $v -eq 'latest') {
      try { $v = (Invoke-RestMethod -UseBasicParsing -Uri "https://api.github.com/repos/$GhRepo/releases/latest").tag_name }
      catch { Fail 'could not look up the latest release on api.github.com; set CF_VERSION to vX.Y.Z and try again' }
    }
    if (-not $v.StartsWith('v')) { $v = "v$v" }
    if ($v -notmatch '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') { Fail "$v is not a release version (vX.Y.Z)" }
    return $v
  }

  function EnvValue($name) {
    $f = Join-Path $Dir '.env'
    $line = Get-Content $f | Where-Object { $_ -match "^$name=" } | Select-Object -Last 1
    if ($line) { return ($line -replace "^$name=", '').Trim('"', "'") }
    return ''
  }

  function IanaTimeZone {
    $id = [TimeZoneInfo]::Local.Id
    if ($id -match '/') { return $id }
    $iana = $null
    try {
      if ([TimeZoneInfo]::TryConvertWindowsIdToIanaId($id, [ref]$iana)) { return $iana }
    } catch { }
    return 'UTC'
  }

  Write-Host 'ClusterForge installer' -ForegroundColor White

  # --- This machine -----------------------------------------------------
  Say 'Checking this machine'
  $arch = $env:PROCESSOR_ARCHITECTURE
  if ($arch -ne 'AMD64' -and $arch -ne 'ARM64') { Fail "CPU architecture $arch is not supported (64-bit x86 or ARM needed)" }
  $cpus = [Environment]::ProcessorCount
  if ($cpus -lt $MinCpu) { BelowMin "$cpus CPU core(s), at least $MinCpu needed" }
  elseif ($cpus -lt $RecCpu) { Warn "$cpus CPU cores ($arch); $RecCpu recommended" }
  else { Ok "$cpus CPU cores ($arch)" }

  $ramGB = [math]::Round((Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory / 1GB, 1)
  # Windows reports a bit less than the installed memory.
  if ($ramGB -lt $MinRamGB * 0.9) { BelowMin "$ramGB GB RAM, at least $MinRamGB GB needed" }
  elseif ($ramGB -lt $RecRamGB * 0.9) { Warn "$ramGB GB RAM; $RecRamGB GB recommended" }
  else { Ok "$ramGB GB RAM" }

  $drive = Get-PSDrive -Name ([IO.Path]::GetPathRoot($Dir).Substring(0, 1))
  $freeGB = [math]::Floor($drive.Free / 1GB)
  if ($freeGB -lt $MinDiskGB) { BelowMin "$freeGB GB free on $($drive.Name):, at least $MinDiskGB GB needed" }
  elseif ($freeGB -lt $RecDiskGB) { Warn "$freeGB GB free on $($drive.Name):; $RecDiskGB GB recommended" }
  else { Ok "$freeGB GB free on $($drive.Name):" }

  # --- Docker -------------------------------------------------------------
  Say 'Checking Docker'
  if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
    if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
      Fail 'Docker Desktop is not installed. Get it from https://docs.docker.com/desktop/setup/install/windows-install/ and run this command again.'
    }
    if (-not (AskYes 'Docker Desktop is not installed. Install it now with winget?')) {
      Fail 'Docker Desktop is needed: https://docs.docker.com/desktop/setup/install/windows-install/'
    }
    & winget install -e --id Docker.DockerDesktop --accept-package-agreements --accept-source-agreements
    if ($LASTEXITCODE -ne 0) { Fail 'winget could not install Docker Desktop' }
    Write-Host ''
    Write-Host 'Docker Desktop is installed. Start it (a restart of Windows may be needed),' -ForegroundColor Yellow
    Write-Host 'wait until it shows "Engine running", then run the same command again:' -ForegroundColor Yellow
    Write-Host "  irm ${Docs}install.ps1 | iex"
    return
  }
  & docker info *> $null
  if ($LASTEXITCODE -ne 0) {
    Fail 'Docker is not running. Start Docker Desktop, wait until it shows "Engine running", then run this command again.'
  }
  Ok "Docker $(& docker version -f '{{.Server.Version}}' 2>$null)"
  $cv = (& docker compose version --short 2>$null)
  if ($LASTEXITCODE -ne 0 -or -not ("$cv".TrimStart('v') -match '^[2-9]\.')) { Fail 'Docker Compose v2 is missing: update Docker Desktop.' }
  Ok "Docker Compose $cv"

  # --- Files --------------------------------------------------------------
  $envFile = Join-Path $Dir '.env'
  $fresh = -not (Test-Path $envFile)
  if (-not $fresh) { Say "Existing install in ${Dir}: updating (your .env stays as it is)" }

  if (-not $ComposeUrl) {
    $want = $env:CF_VERSION
    if (-not $fresh) {
      $pinned = EnvValue 'CF_IMAGE'
      $want = if ($pinned -and -not $pinned.EndsWith(':latest')) { $pinned.Substring($pinned.LastIndexOf(':') + 1) } else { '' }
    }
    $ComposeUrl = "https://raw.githubusercontent.com/$GhRepo/$(ReleaseTag $want)/compose.yaml"
  }
  Say "Downloading compose.yaml ($ComposeUrl)"
  New-Item -ItemType Directory -Force -Path $Dir | Out-Null
  $composeFile = Join-Path $Dir 'compose.yaml'
  $tmp = "$composeFile.new"
  Invoke-WebRequest -UseBasicParsing -Uri $ComposeUrl -OutFile $tmp
  if (-not (Select-String -Path $tmp -Pattern '^services:' -Quiet)) { Remove-Item $tmp; Fail "$ComposeUrl is not a compose file" }
  if (Test-Path $composeFile) { Copy-Item $composeFile "$composeFile.bak" -Force }
  Move-Item $tmp $composeFile -Force
  Ok $composeFile

  $utf8 = New-Object System.Text.UTF8Encoding $false
  if ($fresh) {
    $bind = if ($env:CF_BIND) { $env:CF_BIND } else { '127.0.0.1' }
    $lang = if ($env:CF_LANGUAGE) { $env:CF_LANGUAGE } else { 'en' }
    if ($lang -ne 'en' -and $lang -ne 'nl') { Fail 'CF_LANGUAGE must be en or nl' }
    $tag = if ($env:CF_VERSION) { $env:CF_VERSION } else { 'latest' }
    $lines = @(
      "# Made by install.ps1 on $((Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')). Never overwritten by the installer.",
      "# All options: ${Docs}configuration/",
      "POSTGRES_PASSWORD=$(NewSecret)",
      '# Encrypts stored secrets (Proxmox and Git tokens). Keep a copy OUTSIDE this machine.',
      "CF_MASTER_KEY=$(NewSecret)",
      "CF_IMAGE=${ImageRepo}:$tag",
      '# Address of the web interface. 0.0.0.0 = reachable from your network.',
      "CF_BIND=$bind",
      '# Set to true once ClusterForge runs behind a reverse proxy with TLS (https).',
      'CF_SECURE_COOKIES=false',
      "CF_DEFAULT_LANGUAGE=$lang",
      "TZ=$(IanaTimeZone)"
    )
    [IO.File]::WriteAllText($envFile, (($lines -join "`n") + "`n"), $utf8)
    # Only the current user may read it (the Windows version of chmod 600).
    $me = [Security.Principal.WindowsIdentity]::GetCurrent().Name
    & icacls $envFile /inheritance:r /grant:r "${me}:(R,W)" *> $null
    Ok "$envFile with new random secrets (only readable by $me)"
  } else {
    $img = EnvValue 'CF_IMAGE'
    if ($img -and -not $img.EndsWith(':latest')) {
      Warn "CF_IMAGE in .env is pinned to $img; set it to ${ImageRepo}:latest to follow new releases, or update in Settings > About & updates"
    }
    $pg = Dc ps -q --status running postgres 2>$null
    if ($pg) {
      Say 'Backing up the database'
      $bdir = Join-Path $Dir 'backups'
      New-Item -ItemType Directory -Force -Path $bdir | Out-Null
      $name = "$App-$(Get-Date -Format 'yyyyMMdd-HHmmss')-before-update.dump"
      DcOk exec -T postgres pg_dump -U clusterforge -Fc -f "/tmp/$name" clusterforge
      DcOk cp "postgres:/tmp/$name" (Join-Path $bdir $name)
      Dc exec -T postgres rm -f "/tmp/$name" | Out-Null
      Ok (Join-Path $bdir $name)
      Get-ChildItem $bdir -Filter '*-before-update.dump' | Sort-Object LastWriteTime -Descending | Select-Object -Skip 5 | Remove-Item -Force
    }
  }

  # --- Start --------------------------------------------------------------
  Say 'Pulling images'
  DcOk pull
  # Note the digest of the server image that now runs.
  $img = EnvValue 'CF_IMAGE'
  if (-not $img) { $img = "${ImageRepo}:latest" }
  $dg = (& docker image inspect -f '{{range .RepoDigests}}{{println .}}{{end}}' $img 2>$null) | Where-Object { $_ -like "$($img.Substring(0, $img.LastIndexOf(':')))@sha256:*" } | Select-Object -First 1
  if ($dg) {
    Add-Content -Path (Join-Path $Dir 'image-digests') -Value "$((Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')) $img $dg"
    Ok "image $dg"
  }
  Say 'Starting ClusterForge'
  DcOk up -d --remove-orphans

  $healthy = $false
  for ($i = 0; $i -lt 60; $i++) {
    $id = Dc ps -q server 2>$null
    if ($id) {
      $st = & docker inspect -f '{{.State.Health.Status}}' $id 2>$null
      if ($st -eq 'healthy') { $healthy = $true; break }
    }
    Start-Sleep -Seconds 5
  }
  if (-not $healthy) { Fail "ClusterForge did not become healthy within 5 minutes; see: cd $Dir; docker compose logs server" }
  Ok 'running'

  if ($fresh) {
    if ($NonInteractive) {
      Write-Host 'Create the first admin account:'
      Write-Host "  cd $Dir; docker compose exec server clusterforge-server admin create -username admin"
    } else {
      $user = Read-Host 'Create the first admin account now. Username [admin]'
      if (-not $user) { $user = 'admin' }
      Dc exec server clusterforge-server admin create -username $user
      if ($LASTEXITCODE -ne 0) { Warn "creating the account failed; run: cd $Dir; docker compose exec server clusterforge-server admin create -username admin" }
    }
  }

  $b = EnvValue 'CF_BIND'
  $hostPart = if (-not $b -or $b -eq '0.0.0.0' -or $b -eq '127.0.0.1') { 'localhost' } else { $b }
  $url = "http://${hostPart}:8080"
  Write-Host ''
  Write-Host "ClusterForge is ready: $url" -ForegroundColor Green
  Write-Host "Documentation: $Docs"
  Write-Host "Files: $Dir (compose.yaml, .env)"
  if ($fresh) { Write-Host "Keep a copy of $envFile outside this PC: it holds CF_MASTER_KEY." }
  Write-Host 'Update later with the same command, or in Settings > About & updates.'
  Start-Process $url
}
