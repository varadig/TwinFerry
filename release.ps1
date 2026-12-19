<#
.SYNOPSIS
    Publishes a release: tags the current commit and pushes the tag. GitHub
    Actions then builds every platform and attaches the downloads.
.EXAMPLE
    .\release.ps1 -Version 0.2.0
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [ValidatePattern('^\d+\.\d+\.\d+$')]
    [string] $Version
)

$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

function Invoke-Git {
    & git @args
    if ($LASTEXITCODE -ne 0) { throw "git $args failed." }
}

if (Invoke-Git status --porcelain) { throw 'Commit or stash your changes first.' }
if ((Invoke-Git rev-parse --abbrev-ref HEAD) -ne 'main') { throw 'Releases are made from main.' }
Invoke-Git fetch origin main --tags
if ((Invoke-Git rev-parse HEAD) -ne (Invoke-Git rev-parse origin/main)) { throw 'Push or pull first: HEAD differs from origin/main.' }
if (Invoke-Git tag --list "v$Version") { throw "Tag v$Version exists already." }

Invoke-Git tag -a "v$Version" -m "TwinFerry $Version"
Invoke-Git push origin "v$Version"
Write-Host "Tag v$Version pushed. Progress: https://github.com/varadig/TwinFerry/actions"
