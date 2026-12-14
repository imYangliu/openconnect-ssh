# Build from a checkout or from the source directory inside a release archive.
[CmdletBinding()]
param(
    [switch] $Check,
    [switch] $Package,
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$')]
    [string] $Version
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$before = @{}
foreach ($name in 'GOOS','GOARCH','CGO_ENABLED','GOWORK','TUNLESS_TEST_EXE') {
    $before[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
function Invoke-TunlessTool {
    param([string] $Program, [string[]] $Arguments)
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$Program failed ($LASTEXITCODE)."
    }
}
function Build-TunlessTray {
    param([string] $Directory, [string] $Mode)
    $tray = Join-Path $Directory 'tunless-tray.exe'
    Invoke-TunlessTool go @('build', $Mode, '-trimpath', '-buildvcs=false', '-ldflags=-H=windowsgui', '-o', $tray, './cmd/tunless-tray')
    $child = Start-Process -FilePath $tray -ArgumentList '--self-test' -WindowStyle Hidden -PassThru -Wait
    if ($child.ExitCode -ne 0) { throw "Tray self-test failed ($($child.ExitCode))." }
}
Push-Location -LiteralPath $root
try {
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $env:GOWORK = 'off'
    $env:TUNLESS_TEST_EXE = Join-Path $root 'build\bin\tunless.exe'
    $mode = '-mod=readonly'
    if (Test-Path -LiteralPath 'vendor\modules.txt') { $mode = '-mod=vendor' }
    Invoke-TunlessTool go @('version')
    Invoke-TunlessTool go @('build', $mode, '-trimpath', '-buildvcs=false', '-o', $env:TUNLESS_TEST_EXE, './cmd/tunless')
    Build-TunlessTray (Split-Path -Parent $env:TUNLESS_TEST_EXE) $mode
    if ($Check) {
        Invoke-TunlessTool go @('vet', $mode, './...')
        Invoke-TunlessTool go @('test', $mode, '-count=1', '-timeout=180s', './...')
        if ($mode -eq '-mod=readonly') {
            # go mod vendor excludes dependency test files.
            Invoke-TunlessTool go @('test', $mode, '-count=1', '-timeout=180s', 'github.com/mythologyli/zju-connect/...', 'github.com/sagernet/sing-openconnect')
        }
    } else {
        Invoke-TunlessTool go @('test', $mode, '-count=1', '-v', './tests/smoke')
    }
    if ($Package) {
        $cliVersion = (& $env:TUNLESS_TEST_EXE --version).Split(' ')[1]
        if ($LASTEXITCODE -ne 0 -or !$cliVersion) { throw 'Cannot read Tunless version.' }
        if (!$Version) { $Version = "$cliVersion-local" }
        if ($Version -ne 'ci' -and $Version -ne "$cliVersion-local" -and $Version -cne $cliVersion) {
            throw 'Package version differs from the compiled Tunless version.'
        }
        # Archive the staged tree, including newly added files, without shipping .git or local credentials.
        Invoke-TunlessTool git @('diff', '--quiet', '--')
        $tree = git write-tree
        if ($LASTEXITCODE -ne 0 -or !$tree) { throw 'Packaging needs a Git checkout with all source changes staged.' }
        $packageName = "tunless-$Version-windows-x86_64"
        $stage = Join-Path $root ("build\package-" + [guid]::NewGuid().ToString('N'))
        $bundle = Join-Path $stage $packageName
        $source = Join-Path $bundle 'source'
        $dist = Join-Path $root 'dist'
        foreach ($dir in $source, "$bundle\bin", "$bundle\examples", $dist) {
            New-Item -ItemType Directory -Force -Path $dir | Out-Null
        }
        $archive = Join-Path $stage 'source.tar'
        Invoke-TunlessTool git @('archive', '--format=tar', "--output=$archive", $tree)
        Invoke-TunlessTool tar.exe @('-xf', $archive, '-C', $source)
        Invoke-TunlessTool go @('mod', 'vendor', '-o', "$source\vendor")
        # Build from the exact archived bytes. Go records different module
        # metadata when compiling from the module cache versus vendor/.
        Push-Location -LiteralPath $source
        try {
            $env:TUNLESS_TEST_EXE = Join-Path $bundle 'bin\tunless.exe'
            Invoke-TunlessTool go @('build', '-mod=vendor', '-trimpath', '-buildvcs=false', '-o', $env:TUNLESS_TEST_EXE, './cmd/tunless')
            Build-TunlessTray (Join-Path $bundle 'bin') '-mod=vendor'
            Invoke-TunlessTool go @('test', '-mod=vendor', '-count=1', './tests/smoke')
            Copy-Item -LiteralPath "$bundle\bin\tunless-tray.exe" -Destination "$root\build\bin\tunless-tray.exe" -Force
            Copy-Item -LiteralPath $env:TUNLESS_TEST_EXE -Destination "$root\build\bin\tunless.exe" -Force
        } finally {
            Pop-Location
        }
        Copy-Item -LiteralPath 'examples\config.yaml','examples\ssh_config.example' -Destination "$bundle\examples"
        Copy-Item -LiteralPath 'LICENSE','THIRD_PARTY_NOTICES.md','docs\windows.md','docs\desktop.md' -Destination $bundle
        $zip = Join-Path $dist "$packageName.zip"
        Invoke-TunlessTool tar.exe @('-a', '-cf', $zip, '-C', $stage, $packageName)
        $hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
        "$hash  $packageName.zip" | Set-Content -Encoding ascii -LiteralPath "$zip.sha256"
        Write-Output "Package: $zip"
    }
    Get-FileHash -Algorithm SHA256 -LiteralPath $env:TUNLESS_TEST_EXE
} finally {
    Pop-Location
    foreach ($name in $before.Keys) {
        [Environment]::SetEnvironmentVariable($name, $before[$name], 'Process')
    }
}
