<#
.SYNOPSIS
    Synchronize Kurumi project version, commit, tag, and push to trigger GitHub Actions release.

.EXAMPLE
    .\scripts\release.ps1 0.1.1
    .\scripts\release.ps1 v0.1.2 -SkipTest
    .\scripts\release.ps1 0.2.0-beta.1 -DryRun
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [string]$Version,

    [switch]$SkipTest,
    [switch]$NoPush,
    [switch]$DryRun,
    [switch]$AllowDirty
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Invoke-Git {
    param([Parameter(Mandatory = $true)][string[]]$Args)
    & git @Args
    if ($LASTEXITCODE -ne 0) {
        throw "git $($Args -join ' ') failed with exit code $LASTEXITCODE"
    }
}

function Update-FileRegex {
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)][string]$Pattern,
        [Parameter(Mandatory = $true)][string]$Replacement,
        [Parameter(Mandatory = $true)][string]$Label
    )

    if (-not (Test-Path -LiteralPath $Path)) {
        throw "File not found: $Path"
    }

    $content = [System.IO.File]::ReadAllText($Path, [System.Text.UTF8Encoding]::new($false))
    if ($content -notmatch $Pattern) {
        throw "Pattern for $Label not found in $Path"
    }

    $updated = [System.Text.RegularExpressions.Regex]::Replace($content, $Pattern, $Replacement, 1)
    if ($updated -eq $content) {
        Write-Host "  [unchanged] $Label ($Path)"
        return
    }

    if ($DryRun) {
        Write-Host "  [dry-run]   would update $Label ($Path)"
        return
    }

    [System.IO.File]::WriteAllText($Path, $updated, [System.Text.UTF8Encoding]::new($false))
    Write-Host "  [updated]   $Label ($Path)"
}

$repoRoot = (& git rev-parse --show-toplevel 2>$null)
if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($repoRoot)) {
    throw "Not inside a git repository."
}
$repoRoot = $repoRoot.Trim()

Push-Location $repoRoot
try {
    $cleanVersion = $Version.Trim().TrimStart('v', 'V')
    if ($cleanVersion -notmatch '^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$') {
        throw "Invalid semantic version '$Version'. Expected format like 0.1.1 or v0.1.1 (or 0.2.0-beta.1)."
    }
    $tag = "v$cleanVersion"

    Write-Host "Preparing release $tag (version $cleanVersion)..."

    if (-not $AllowDirty) {
        $status = & git status --porcelain
        if ($LASTEXITCODE -ne 0) { throw "Failed to check git status." }
        if (-not [string]::IsNullOrWhiteSpace(($status -join ''))) {
            throw "Working tree is not clean. Commit or stash your changes first, or pass -AllowDirty."
        }
    }

    $existingLocalTag = (& git tag -l $tag)
    if (-not [string]::IsNullOrWhiteSpace(($existingLocalTag -join ''))) {
        throw "Local git tag '$tag' already exists."
    }

    if (-not $NoPush) {
        $existingRemoteTag = (& git ls-remote --tags origin "refs/tags/$tag" 2>$null)
        if ($LASTEXITCODE -eq 0 -and -not [string]::IsNullOrWhiteSpace(($existingRemoteTag -join ''))) {
            throw "Remote git tag '$tag' already exists on origin."
        }
    }

    $mygoPath = Join-Path $repoRoot 'mygo.json'
    $readmePath = Join-Path $repoRoot 'README.md'
    $controllerPath = Join-Path $repoRoot 'internal/app/controller.go'
    $mcpServerPath = Join-Path $repoRoot 'internal/mcpserver/server.go'

    $badgeVersion = $cleanVersion -replace '-', '--'

    Write-Host "Synchronizing project version files..."
    Update-FileRegex `
        -Path $mygoPath `
        -Pattern '"version"\s*:\s*"[^"]+"' `
        -Replacement "`"version`": `"$cleanVersion`"" `
        -Label 'mygo.json version'

    Update-FileRegex `
        -Path $readmePath `
        -Pattern 'https://img\.shields\.io/badge/version-[^"]+-24292f" alt="版本 [^"]+"' `
        -Replacement "https://img.shields.io/badge/version-$badgeVersion-24292f`" alt=`"版本 $cleanVersion`"" `
        -Label 'README.md version badge'

    Update-FileRegex `
        -Path $controllerPath `
        -Pattern 'var defaultAppVersion = "[^"]+"' `
        -Replacement "var defaultAppVersion = `"$cleanVersion`"" `
        -Label 'controller.go defaultAppVersion'

    Update-FileRegex `
        -Path $mcpServerPath `
        -Pattern 'appVersion = "[^"]+"' `
        -Replacement "appVersion = `"$cleanVersion`"" `
        -Label 'mcpserver/server.go fallback version'

    if (-not $SkipTest) {
        if ($DryRun) {
            Write-Host "[dry-run] Would run: GOFLAGS=-tags=mygo_nowebview go test ./... -count=1"
        } else {
            Write-Host "Running tests..."
            $prevGoFlags = $env:GOFLAGS
            try {
                $env:GOFLAGS = '-tags=mygo_nowebview'
                & go test ./... -count=1
                if ($LASTEXITCODE -ne 0) {
                    throw "Tests failed with exit code $LASTEXITCODE"
                }
            } finally {
                $env:GOFLAGS = $prevGoFlags
            }
        }
    }

    $versionFiles = @(
        'mygo.json',
        'README.md',
        'internal/app/controller.go',
        'internal/mcpserver/server.go'
    )

    if ($DryRun) {
        Write-Host "[dry-run] Would run: git add $($versionFiles -join ' ')"
        Write-Host "[dry-run] Would run: git commit -m `"chore(release): $tag`""
        Write-Host "[dry-run] Would run: git tag -a $tag -m `"Release $tag`""
        if (-not $NoPush) {
            Write-Host "[dry-run] Would run: git push origin HEAD"
            Write-Host "[dry-run] Would run: git push origin $tag"
        }
        return
    }

    Invoke-Git -Args (@('add') + $versionFiles)

    $staged = & git diff --cached --name-only
    if ([string]::IsNullOrWhiteSpace(($staged -join ''))) {
        Write-Host "No version file changes to commit; tagging current HEAD as $tag."
    } else {
        Invoke-Git -Args @('commit', '-m', "chore(release): $tag")
    }

    Invoke-Git -Args @('tag', '-a', $tag, '-m', "Release $tag")

    if ($NoPush) {
        Write-Host "Release $tag committed and tagged locally (-NoPush specified)."
        Write-Host "Push manually with: git push origin HEAD; git push origin $tag"
    } else {
        Write-Host "Pushing commit and tag $tag to origin..."
        Invoke-Git -Args @('push', 'origin', 'HEAD')
        Invoke-Git -Args @('push', 'origin', $tag)
        Write-Host "Done! GitHub Actions will now build and publish release $tag."
    }
} finally {
    Pop-Location
}
