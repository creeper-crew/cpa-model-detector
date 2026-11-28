param(
  [ValidateSet('linux','windows')][string]$TargetOS='linux',
  [string]$Go='go',
  [string]$Zig='',
  [string]$Output=''
)
$ErrorActionPreference='Stop'
$repoPath=Split-Path -Parent $PSScriptRoot
Push-Location $repoPath
try {
  if (!$Output) { $extension=if($TargetOS -eq 'linux'){'so'}else{'dll'}; $Output="dist/cpa-model-detector-$TargetOS-amd64.$extension" }
  New-Item -ItemType Directory -Force -Path (Split-Path -Parent $Output) | Out-Null
  $env:GOOS=$TargetOS; $env:GOARCH='amd64'; $env:CGO_ENABLED='1'
  if ($Zig) {
    $zigPath=(Resolve-Path -LiteralPath $Zig).Path
    $compilerTarget=if($TargetOS -eq 'linux'){'x86_64-linux-gnu'}else{'x86_64-windows-gnu'}
    New-Item -ItemType Directory -Force -Path '.tools' | Out-Null
    $wrapperPath=Join-Path $repoPath ".tools/zig-build-$TargetOS.cmd"
    [IO.File]::WriteAllText($wrapperPath,"@echo off`r`n`"$zigPath`" cc -target $compilerTarget %*`r`n",[Text.Encoding]::ASCII)
    $env:CC=$wrapperPath
  }
  & $Go build -trimpath -buildmode=c-shared -ldflags='-s -w' -o $Output ./cmd/plugin
  if ($LASTEXITCODE -ne 0) { throw 'Plugin build failed' }
  Get-FileHash -Algorithm SHA256 -LiteralPath $Output
} finally { Pop-Location }
