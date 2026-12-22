#Requires -Version 7.0
# Run from any directory. Only the allowlist below enters a release.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location -LiteralPath $root
try {
    if (-not $IsWindows -or (go env GOARCH) -ne 'amd64') {
        throw 'Build on 64-bit Windows with the amd64 Go toolchain.'
    }
    $version = [regex]::Match((Get-Content -Raw -LiteralPath 'main_windows.go'), 'const version = "(\d+\.\d+\.\d+)"').Groups[1].Value
    if (-not $version) { throw 'Missing version' }
    $dist = Join-Path $root 'dist'
    $null = New-Item -Path $dist -ItemType Directory -Force
    $exe = Join-Path $dist 'omp-tabs.exe'
    go build -trimpath -buildvcs=false -mod=readonly -ldflags="-s -w" -o $exe .
    if ($LASTEXITCODE -ne 0) { throw 'Go build failed' }
    $name = "omp-tabs-v$version-windows-amd64.zip"
    $out = Join-Path $dist $name
    $assets = @(
        'omp-tabs.yml', 'omp-tabs-host.ts', 'omp-tabs-folds.ts', 'omp-tabs-writes.ts', 'omp-tabs-progress.ts',
        'sounds/complete.wav', 'sounds/ask.wav', 'sounds/error.wav',
        'README.md', 'README.zh-CN.md', 'LICENSE', 'LICENSE-OpenCode.txt', 'THIRD_PARTY_NOTICES.txt'
    )
    $tmp = Join-Path $dist ([Guid]::NewGuid().ToString('N') + '.tmp')
    $zip = [IO.Compression.ZipFile]::Open($tmp, [IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($asset in @('omp-tabs.exe') + $assets) {
            $src = if ($asset -eq 'omp-tabs.exe') { $exe } else { Join-Path $root $asset }
            $entry = $zip.CreateEntry($asset)
            $entry.LastWriteTime = [DateTimeOffset]::new(2026, 1, 1, 0, 0, 0, [TimeSpan]::Zero)
            $stream = [IO.File]::OpenRead($src)
            try {
                $output = $entry.Open()
                try { $stream.CopyTo($output) } finally { $output.Dispose() }
            } finally { $stream.Dispose() }
        }
    } finally { $zip.Dispose() }
    [IO.File]::Move($tmp, $out, $true)
    $hash = (Get-FileHash -LiteralPath $out -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  $name" | Set-Content -LiteralPath "$out.sha256" -Encoding ascii
    Write-Output "$out ($hash)"
} finally { Pop-Location }
