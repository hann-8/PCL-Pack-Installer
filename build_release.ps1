param([string]$Go = 'go')

$ErrorActionPreference = 'Stop'
$Project = 'PCL-Pack-Installer'
$GoExe = (Get-Command $Go -CommandType Application -ErrorAction Stop).Source
$Dist = Join-Path $PSScriptRoot 'dist'
New-Item -ItemType Directory -Path $Dist -Force | Out-Null
$Dist = (Resolve-Path -LiteralPath $Dist).ProviderPath
$Stage = Join-Path $Dist ('.build-' + [Guid]::NewGuid().ToString('N'))
$Bundle = Join-Path $Stage $Project
New-Item -ItemType Directory -Path $Bundle | Out-Null
$Previous = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }

Push-Location -LiteralPath $PSScriptRoot
try {
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $Exe = Join-Path $Bundle "$Project.exe"
    & $GoExe build -trimpath -buildvcs=false -ldflags '-s -w' -o $Exe .
    if ($LASTEXITCODE -ne 0) { throw 'Go build failed.' }
    $Version = & $Exe --version
    if ($LASTEXITCODE -ne 0 -or $Version -notmatch '^PCL Pack Installer (\d+\.\d+\.\d+)$') {
        throw 'Could not determine the installer version.'
    }
    $Archive = Join-Path $Dist "$Project-v$($Matches[1])-windows-x64.zip"
    foreach ($File in @('Start.cmd', 'README.md', 'LICENSE')) {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot $File) -Destination $Bundle
    }
    $GoRoot = & $GoExe env GOROOT
    if ($LASTEXITCODE -ne 0) { throw 'Could not locate the Go license.' }
    Copy-Item -LiteralPath (Join-Path $GoRoot 'LICENSE') -Destination (Join-Path $Bundle 'LICENSE-Go.txt')
    Compress-Archive -LiteralPath $Bundle -DestinationPath $Archive -Force
    $Hash = (Get-FileHash -LiteralPath $Archive -Algorithm SHA256).Hash.ToLowerInvariant()
    [IO.File]::WriteAllText("$Archive.sha256", "$Hash  $([IO.Path]::GetFileName($Archive))" + [Environment]::NewLine, [Text.Encoding]::ASCII)
    Write-Output $Archive
    Write-Output $Hash
}
finally {
    Pop-Location
    foreach ($Key in $Previous.Keys) {
        [Environment]::SetEnvironmentVariable($Key, $Previous[$Key], 'Process')
    }
    $Resolved = (Resolve-Path -LiteralPath $Stage).ProviderPath
    $StageItem = Get-Item -LiteralPath $Resolved -Force
    if ($Resolved -ne $Stage -or [IO.Path]::GetDirectoryName($Resolved) -ne $Dist -or
        ($StageItem.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Unexpected build staging directory.'
    }
    Remove-Item -LiteralPath $Resolved -Recurse -Force
}
