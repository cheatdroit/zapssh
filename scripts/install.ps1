# Installs zapssh for the current user on Windows, without administrator rights.
#   $env:ZAPSSH_VERSION = 'v0.1.0'   installs that version instead of the latest

function Install-Zapssh {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads slow
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $cpu = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    $arch = switch ($cpu) {
        'AMD64' { 'amd64' }
        'ARM64' { 'arm64' }
        default { throw "zapssh has no build for this processor: $cpu" }
    }
    $url = 'https://github.com/@REPO@/releases/latest/download'
    if ($env:ZAPSSH_VERSION) { $url = "https://github.com/@REPO@/releases/download/$env:ZAPSSH_VERSION" }
    if ($env:ZAPSSH_DOWNLOAD) { $url = $env:ZAPSSH_DOWNLOAD } # for testing
    $dir = Join-Path $env:LOCALAPPDATA 'Programs\zapssh'
    $file = "zapssh_windows_$arch.zip"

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
        Get-ChildItem $dir -Filter '*.old' | Remove-Item -Force -ErrorAction SilentlyContinue
        foreach ($exe in 'zapssh.exe', 'zapssh-desktop.exe') {
            $new = Join-Path $tmp "files/$exe"
            $old = Join-Path $dir $exe
            if (-not (Test-Path $new)) { continue } # versions before the app
            # Windows can't replace a program that is running, but can rename it.
            if (Test-Path $old) { Move-Item $old "$old.$([Guid]::NewGuid()).old" }
            Copy-Item $new $dir
        }
        Get-ChildItem $dir -Filter '*.old' | Remove-Item -Force -ErrorAction SilentlyContinue
    } finally {
        Remove-Item -Recurse -Force $tmp
    }
    Write-Host "Installed $(& (Join-Path $dir 'zapssh.exe') --version) in $dir"

    $app = Join-Path $dir 'zapssh-desktop.exe'
    if (Test-Path $app) {
        $link = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path ([Environment]::GetFolderPath('Programs')) 'zapssh.lnk'))
        $link.TargetPath = $app
        $link.Description = 'Fast SSH for teams that keep access in Vault or OpenBao'
        $link.Save()
        Write-Host 'The app is in your Start menu: zapssh'
    }

    # Read and write PATH in the registry unexpanded. The simpler .NET call
    # would replace entries such as %USERPROFILE% with their current value.
    $key = Get-Item 'HKCU:\Environment'
    $path = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    if (($path -split ';') -notcontains $dir) {
        $new = (@($path.TrimEnd(';'), $dir) | Where-Object { $_ }) -join ';'
        Set-ItemProperty 'HKCU:\Environment' Path $new -Type ExpandString
        # Setting any variable this way tells running programs about the change.
        [Environment]::SetEnvironmentVariable('ZAPSSH_INSTALLER', $null, 'User')
        Write-Host 'To use it in a terminal, open a new one and run: zapssh'
    }
    if (($env:Path -split ';') -notcontains $dir) { $env:Path += ";$dir" }

    if (-not (Test-Path "$env:SystemRoot\System32\OpenSSH\ssh.exe") -and -not (Get-Command ssh -ErrorAction SilentlyContinue)) {
        Write-Host 'zapssh also needs OpenSSH: Settings > System > Optional features > Add > OpenSSH Client.'
    }
}

Install-Zapssh
