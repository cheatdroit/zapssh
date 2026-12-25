# Installs velosh for the current user on Windows, without administrator rights.
#   $env:VELOSH_VERSION = 'v0.1.0'   installs that version instead of the latest

function Install-Velosh {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads slow
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($cpu) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "velosh has no build for this processor: $cpu" }
    }
    $url = 'https://github.com/@REPO@/releases/latest/download'
    if ($env:VELOSH_VERSION) { $url = "https://github.com/@REPO@/releases/download/$env:VELOSH_VERSION" }
    if ($env:VELOSH_DOWNLOAD) { $url = $env:VELOSH_DOWNLOAD } # for testing
    $dir = Join-Path $env:LOCALAPPDATA 'Programs\velosh'
    $file = "velosh_windows_$arch.zip"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
    New-Item -ItemType Directory $tmp | Out-Null
    try {
        $zip = Join-Path $tmp $file
        $sums = Join-Path $tmp 'checksums.txt'
        Invoke-WebRequest -UseBasicParsing "$url/$file" -OutFile $zip
        Invoke-WebRequest -UseBasicParsing "$url/checksums.txt" -OutFile $sums
        $want = Get-Content $sums | ForEach-Object { $hash, $name = $_ -split '\s+', 2; if ($name -eq $file) { $hash } }
        if (-not $want -or (Get-FileHash $zip -Algorithm SHA256).Hash -ne $want) {
            throw 'The download is damaged: its checksum does not match. Nothing was installed.'
        }
        Expand-Archive $zip (Join-Path $tmp 'files')
        New-Item -ItemType Directory -Force $dir | Out-Null
        Copy-Item -Force (Join-Path $tmp 'files/velosh.exe') $dir
    } finally {
        Remove-Item -Recurse -Force $tmp
    }
    Write-Host "Installed $(& (Join-Path $dir 'velosh.exe') --version) in $dir"

    # Read and write PATH in the registry unexpanded. The simpler .NET call
    # would replace entries such as %USERPROFILE% with their current value.
    $key = Get-Item 'HKCU:\Environment'
    $path = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    if (($path -split ';') -notcontains $dir) {
        $new = (@($path.TrimEnd(';'), $dir) | Where-Object { $_ }) -join ';'
        Set-ItemProperty 'HKCU:\Environment' Path $new -Type ExpandString
        # Setting any variable this way tells running programs about the change.
        [Environment]::SetEnvironmentVariable('VELOSH_INSTALLER', $null, 'User')
        Write-Host 'Open a new terminal to run it by name: velosh'
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path += ";$dir" }

    if (-not (Test-Path "$env:SystemRoot\System32\OpenSSH\ssh.exe") -and -not (Get-Command ssh -ErrorAction SilentlyContinue)) {
        Write-Host 'velosh also needs OpenSSH: Settings > System > Optional features > Add > OpenSSH Client.'
    }
}

Install-Velosh
