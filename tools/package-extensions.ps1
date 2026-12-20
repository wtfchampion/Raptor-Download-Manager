$ErrorActionPreference = 'Stop'
$project = Split-Path -Parent $PSScriptRoot
$packages = Join-Path $project 'Extension-Packages'

foreach ($browser in 'chrome', 'firefox') {
    $source = Join-Path $project 'extensions'
    $manifest = Join-Path $source "$browser\manifest.json"
    $version = (Get-Content -LiteralPath $manifest -Raw | ConvertFrom-Json).version
    $folder = Join-Path $packages $browser
    New-Item -ItemType Directory -Path $folder -Force | Out-Null
    $assets = @(
        (Join-Path $source 'background.js')
        (Join-Path $source 'selection.js')
        (Join-Path $project 'ui\logo.png')
    )
    Copy-Item -LiteralPath $assets -Destination (Split-Path -Parent $manifest) -Force
    $files = @($manifest) + $assets
    Copy-Item -LiteralPath $files -Destination $folder -Force
    $archive = Join-Path $packages "Raptor-$browser-$version.zip"
    Compress-Archive -LiteralPath @($files | ForEach-Object { Join-Path $folder (Split-Path -Leaf $_) }) -DestinationPath $archive -Force
    Write-Host "Packaged: $archive"
}
