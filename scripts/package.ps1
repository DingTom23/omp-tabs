#Requires -Version 7.0
# Run from any directory. Only the allowlist below enters a release.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location -LiteralPath $root
try {
    if (-not $IsWindows -or (go env GOARCH) -ne 'amd64') {
        throw 'Build on 64-bit Windows with the amd64 Go toolchain.'
    }
    $version = [regex]::Match((Get-Content -Raw -LiteralPath 'cmd/omp-tabs/main.go'), 'const version = "(\d+\.\d+\.\d+)"').Groups[1].Value
    if (-not $version) { throw 'Missing version' }
    $dist = Join-Path $root 'dist'
    $null = New-Item -Path $dist -ItemType Directory -Force
    $exe = Join-Path $dist 'omp-tabs.exe'
    $env:CGO_ENABLED = '0'
    go build -trimpath -buildvcs=false -mod=readonly -ldflags="-s -w" -o $exe ./cmd/omp-tabs
    if ($LASTEXITCODE -ne 0) { throw 'Go build failed' }
    $name = "omp-tabs-v$version-windows-amd64.zip"
    $out = Join-Path $dist $name
    $assets = @(
        'extension/omp-tabs.yml', 'extension/src/omp-tabs-host.ts', 'extension/src/omp-tabs-folds.ts',
        'extension/src/omp-tabs-writes.ts', 'extension/src/omp-tabs-progress.ts', 'extension/src/omp-tabs-admin.ts', 'extension/src/omp-tabs-library.ts', 'extension/src/omp-tabs-look.ts', 'extension/src/omp-tabs-views.ts', 'extension/src/omp-tabs-terminals.ts', 'extension/src/omp-tabs-subsessions.ts', 'extension/src/omp-tabs-child.ts', 'extension/src/omp-tabs-irc.ts', 'extension/src/omp-tabs-tree.ts', 'extension/src/omp-tabs-mesh.ts', 'extension/src/omp-tabs-buddy.ts', 'extension/src/omp-tabs-buddy-observe.ts', 'extension/src/omp-tabs-buddy-search.ts', 'extension/src/omp-tabs-buddy-memory.ts', 'extension/src/omp-tabs-buddy-relay.ts', 'extension/src/omp-tabs-buddy-proactive.ts', 'extension/src/omp-tabs-buddy-triggers.ts', 'extension/src/omp-tabs-buddy-compact.ts', 'extension/src/omp-tabs-memory.ts', 'extension/src/omp-tabs-mcp.ts', 'extension/src/omp-tabs-workflow.ts', 'extension/src/omp-tabs-ultra.ts', 'extension/src/omp-tabs-waste.ts', 'extension/src/omp-tabs-theme.ts', 'extension/src/omp-tabs-thinking.ts', 'extension/src/omp-tabs-statusline.ts', 'extension/src/omp-tabs-girl.ts', 'extension/src/omp-tabs-girl-art.ts', 'extension/src/omp-tabs-girl-pet.ts', 'extension/src/omp-tabs-girl-pet-art.ts',
        'sounds/complete.wav', 'sounds/ask.wav', 'sounds/error.wav',
        'README.md', 'README.zh-CN.md', 'docs/configuration.md', 'docs/configuration.zh-CN.md', 'LICENSE', 'licenses/LICENSE-OpenCode.txt', 'licenses/THIRD_PARTY_NOTICES.txt'
    )
    $tmp = Join-Path $dist ([Guid]::NewGuid().ToString('N') + '.tmp')
    $zip = [IO.Compression.ZipFile]::Open($tmp, [IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($asset in @('omp-tabs.exe') + $assets) {
            $src = if ($asset -eq 'omp-tabs.exe') { $exe } else { Join-Path $root $asset }
            # Preserve the portable layout next to omp-tabs.exe, including sounds/.
            # Extension sources live in extension/src/ but ship flat, as the
            # launcher, OMP and the child bridge resolve them beside the exe.
            $entry = $zip.CreateEntry(($asset -replace '^(extension/src/|extension/|licenses/)', ''))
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
