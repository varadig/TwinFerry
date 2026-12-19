<#
.SYNOPSIS
    Builds TwinFerry (window) and twinferry-sh (terminal) into dist\.
.DESCRIPTION
    twinferry-sh builds for every target. The window needs a C compiler and is built
    for Windows x86/x64 only, with w64devkit under %USERPROFILE%\sdk.
.EXAMPLE
    .\build.ps1
.EXAMPLE
    .\build.ps1 -Target linux/amd64,windows/amd64
#>
[CmdletBinding()]
param(
    [ValidateSet('windows/386', 'windows/amd64', 'windows/arm64', 'linux/amd64', 'linux/arm64')]
    [string[]] $Target = @('windows/386', 'windows/amd64', 'windows/arm64', 'linux/amd64', 'linux/arm64'),
    [string] $Version = 'dev'
)

$ErrorActionPreference = 'Stop'

$go = (Get-Command go -ErrorAction SilentlyContinue).Source
if (-not $go) {
    $go = Join-Path $env:USERPROFILE 'sdk\go\bin\go.exe'
    if (-not (Test-Path $go)) { throw 'Go not found: add it to PATH or install it under %USERPROFILE%\sdk\go.' }
}

$dist = Join-Path $PSScriptRoot 'dist'
$saved = @{ CGO_ENABLED = $env:CGO_ENABLED; GOOS = $env:GOOS; GOARCH = $env:GOARCH; CC = $env:CC; PATH = $env:PATH }
$compilers = @{ 'windows/amd64' = 'w64devkit-x64'; 'windows/386' = 'w64devkit-x86' }
Push-Location $PSScriptRoot
try {
    $sums = foreach ($t in $Target) {
        $env:GOOS, $env:GOARCH = $t -split '/'
        $suffix = if ($env:GOOS -eq 'windows') { '.exe' } else { '' }
        $folder = "$($env:GOOS)-$($env:GOARCH)"
        $programs = @(@{ name = "twinferry-sh$suffix"; package = './cmd/twinferry-sh'; cgo = '0'; flags = '-s -w' })

        $gcc = if ($compilers[$t]) { Join-Path $env:USERPROFILE "sdk\$($compilers[$t])\w64devkit\bin" }
        if ($gcc -and (Test-Path (Join-Path $gcc 'gcc.exe'))) {
            # windowsgui: no console window opens beside the program.
            $programs += @{ name = 'TwinFerry.exe'; package = './cmd/twinferry'; cgo = '1'; flags = '-s -w -H windowsgui' }
        }
        else {
            Write-Warning "$t : window version skipped (no C compiler for this target)."
        }

        foreach ($p in $programs) {
            $env:CGO_ENABLED = $p.cgo
            $env:CC = if ($p.cgo -eq '1') { Join-Path $gcc 'gcc.exe' } else { $saved.CC }
            $env:PATH = if ($p.cgo -eq '1') { "$gcc;$($saved.PATH)" } else { $saved.PATH }
            $relative = "$folder/$($p.name)"
            $out = Join-Path $dist $relative

            Write-Host "Building $relative ..."
            & $go build -trimpath -ldflags "$($p.flags) -X main.version=$Version" -o $out $p.package
            if ($LASTEXITCODE -ne 0) { throw "Build failed for $relative." }

            "$((Get-FileHash $out -Algorithm SHA256).Hash.ToLower())  $relative"
        }
    }
    # LF line endings so that "sha256sum -c" works on Linux.
    [IO.File]::WriteAllText((Join-Path $dist 'SHA256SUMS.txt'), ($sums -join "`n") + "`n")
}
finally {
    foreach ($key in $saved.Keys) { [Environment]::SetEnvironmentVariable($key, $saved[$key]) }
    Pop-Location
}

Get-ChildItem $dist -Recurse -File -Exclude 'SHA256SUMS.txt' |
    Select-Object @{ n = 'File'; e = { $_.FullName.Substring($dist.Length + 1) } },
                  @{ n = 'MB'; e = { [math]::Round($_.Length / 1MB, 1) } } |
    Format-Table -AutoSize
