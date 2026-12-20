[CmdletBinding(SupportsShouldProcess)]
param()

$ErrorActionPreference = 'Stop'
$project = Get-Item -LiteralPath (Split-Path -Parent $PSScriptRoot) -Force
$prefix = $project.FullName.TrimEnd('\') + '\'

function Assert-LocalItem($item) {
    if (!$item.FullName.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase) -or
        ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "Refusing to clean a link or a path outside the project: $($item.FullName)"
    }
}

function Assert-LocalTree($item) {
    Assert-LocalItem $item
    if ($item.PSIsContainer) {
        foreach ($child in Get-ChildItem -LiteralPath $item.FullName -Force) {
            Assert-LocalItem $child
            if ($child.PSIsContainer) { Assert-LocalTree $child }
        }
    }
}

if ($project.Attributes -band [IO.FileAttributes]::ReparsePoint) {
    throw "Refusing to clean through a project link: $($project.FullName)"
}

$targets = @(
    Get-ChildItem -LiteralPath $project.FullName -Force | Where-Object {
        ($_.PSIsContainer -and $_.Name -in '.gocache', '.mdn-build', '.raptor-build', '.toolchain', 'dist') -or
        (!$_.PSIsContainer -and $_.Name -match '^raptor_icon_windows_(amd64|arm64)\.syso$')
    }
    $packages = Get-Item -LiteralPath (Join-Path $project.FullName 'Extension-Packages') -Force -ErrorAction SilentlyContinue
    if ($packages) {
        Assert-LocalItem $packages
        Get-ChildItem -LiteralPath $packages.FullName -Force | Where-Object {
            ($_.PSIsContainer -and $_.Name -in 'chrome', 'firefox') -or
            (!$_.PSIsContainer -and $_.Name -match '^Raptor-(chrome|firefox)-.+\.zip$')
        }
    }
)

foreach ($item in $targets) { Assert-LocalTree $item }
foreach ($item in $targets) {
    if ($PSCmdlet.ShouldProcess($item.FullName, 'Remove generated build output')) {
        Remove-Item -LiteralPath $item.FullName -Recurse -Force
        Write-Host "Removed: $($item.FullName)"
    }
}
if (!$WhatIfPreference) { Write-Host 'Build cleanup complete.' }
