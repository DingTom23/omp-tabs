#Requires -Version 7.0
param([Parameter(Mandatory)][string]$Omp, [switch]$Race)
$ErrorActionPreference = 'Stop'
$exe = (Get-Item -LiteralPath $Omp).FullName
if ([IO.Path]::GetExtension($exe) -ine '.exe') { throw 'Pass a standalone omp.exe.' }
$root = Split-Path -Parent $PSScriptRoot
Push-Location -LiteralPath $root
$previous = $env:OMP_TABS_TEST_OMP, $env:OMP_TABS_TEST_EXE, $env:OMP_TABS_TEST_CHIMES, $env:OMP_TABS_TEST_FOLDS
try {
    $lab = Join-Path $root 'dist/integration'
    $null = New-Item -Path $lab -ItemType Directory -Force
    foreach ($asset in 'omp-tabs-host.ts', 'omp-tabs-writes.ts', 'omp-tabs-progress.ts', 'omp-tabs-admin.ts', 'omp-tabs-library.ts', 'omp-tabs-look.ts', 'omp-tabs-views.ts', 'omp-tabs-terminals.ts', 'omp-tabs-subsessions.ts', 'omp-tabs-child.ts', 'omp-tabs-irc.ts', 'omp-tabs-tree.ts', 'omp-tabs-mesh.ts', 'omp-tabs-buddy.ts', 'omp-tabs-buddy-observe.ts', 'omp-tabs-buddy-search.ts', 'omp-tabs-buddy-memory.ts', 'omp-tabs-buddy-relay.ts', 'omp-tabs-buddy-proactive.ts', 'omp-tabs-buddy-triggers.ts', 'omp-tabs-buddy-compact.ts', 'omp-tabs-memory.ts', 'omp-tabs-mcp.ts', 'omp-tabs-workflow.ts', 'omp-tabs-ultra.ts', 'omp-tabs-waste.ts', 'omp-tabs-theme.ts', 'omp-tabs-thinking.ts', 'omp-tabs-statusline.ts', 'omp-tabs-girl.ts', 'omp-tabs-girl-art.ts', 'omp-tabs-girl-pet.ts', 'omp-tabs-girl-pet-art.ts') {
        Copy-Item -LiteralPath (Join-Path 'extension/src' $asset) -Destination $lab -Force
    }
    Copy-Item -LiteralPath 'extension/omp-tabs.yml' -Destination $lab -Force
    Copy-Item -LiteralPath 'extension/src/omp-tabs-folds.ts' -Destination (Join-Path $lab 'folds-under-test.ts') -Force
    Copy-Item -LiteralPath 'cmd/omp-tabs/testdata/copy-fixture.ts' -Destination (Join-Path $lab 'omp-tabs-folds.ts') -Force
    $env:OMP_TABS_TEST_OMP = $exe
    $env:OMP_TABS_TEST_EXE = Join-Path $lab 'test-launcher.exe'
    $opts = @()
    if ($Race) { $opts += '-race' }
    go test @opts -c -o $env:OMP_TABS_TEST_EXE ./cmd/omp-tabs
    if ($LASTEXITCODE -ne 0) { throw 'Test launcher build failed' }
    $env:OMP_TABS_TEST_CHIMES = '1'
    foreach ($folds in '1', '0') {
        $env:OMP_TABS_TEST_FOLDS = $folds
        go test @opts -count=1 -timeout 180s -run '^Test(ProjectTabs|ExtensionRows|AgentDock|ReopenProject|DoubleEscRewind|NativeKeys|RoleAndPromptLibrary|LiveLook|PromptInspector|WatchSession|CreateSessionExplicitModel|CreateSessionParallel|BuddyHookBackTriggerIntegration)$' ./cmd/omp-tabs
        if ($LASTEXITCODE -ne 0) { throw 'ConPTY integration failed' }
    }
    $env:OMP_TABS_TEST_FOLDS = '0'
    $env:OMP_TABS_TEST_OMP = $exe
    go test @opts -count=1 -timeout 360s -run '^TestSubsession' ./cmd/omp-tabs
    if ($LASTEXITCODE -ne 0) { throw 'Subsession integration failed' }
} finally {
    $env:OMP_TABS_TEST_OMP, $env:OMP_TABS_TEST_EXE, $env:OMP_TABS_TEST_CHIMES, $env:OMP_TABS_TEST_FOLDS = $previous
    Pop-Location
}
