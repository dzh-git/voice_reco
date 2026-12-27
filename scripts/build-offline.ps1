[CmdletBinding()]
param([switch]$SkipTests)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$tools = Join-Path $root '.build-tools'
$go = Join-Path $tools 'go/bin/go.exe'
$gcc = Join-Path $tools 'w64devkit/bin/gcc.exe'
if (!(Test-Path -LiteralPath $go) -or !(Test-Path -LiteralPath $gcc)) {
    throw 'Run python scripts/prepare-build.py and extract w64devkit into .build-tools first.'
}
$env:GOPATH = Join-Path $tools 'gopath'
$env:GOCACHE = Join-Path $tools 'gocache'
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
$env:GOSUMDB = 'off'
$env:CGO_ENABLED = '1'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CC = $gcc
$project = Join-Path $root 'VoiceSnapWin7'
$out = Join-Path $root 'dist/VoiceSnap-Offline'
$null = New-Item -ItemType Directory -Force $out
$runtime = Get-ChildItem -LiteralPath (Join-Path $tools 'sherpa-cuda') -Recurse -Filter sherpa-onnx-c-api.dll | Select-Object -First 1
if (!$runtime) { throw 'Extract sherpa-cuda.tar.bz2 into .build-tools/sherpa-cuda first.' }
$runtimeFiles = @('sherpa-onnx-c-api.dll','sherpa-onnx-cxx-api.dll','onnxruntime.dll','onnxruntime_providers_shared.dll','onnxruntime_providers_cuda.dll')
foreach ($dll in $runtimeFiles) {
    Copy-Item -LiteralPath (Join-Path $runtime.DirectoryName $dll) -Destination $out
}
$env:PATH = "$out;$(Join-Path $tools 'w64devkit/bin');$env:PATH"
Push-Location $project
try {
    & (Join-Path $tools 'w64devkit/bin/windres.exe') voicesnap.rc -o voicesnap.syso
    if ($LASTEXITCODE) { throw 'Resource compilation failed' }
    if (!$SkipTests) {
        $env:VOICESNAP_RUNTIME_DIR = $out
        & $go test -count=1 -exec (Join-Path $PSScriptRoot 'run-go-test.cmd') ./...
        if ($LASTEXITCODE) { throw 'Go tests failed' }
    }
    $deps = & $go list -deps .
    if ($LASTEXITCODE) { throw 'Dependency inspection failed' }
    if ($deps | Where-Object { $_ -match '^net($|/)' }) { throw 'Unexpected networking dependency' }
    & $go build -trimpath -ldflags '-H windowsgui -s -w' -o (Join-Path $out 'voicesnap-offline.exe') .
    if ($LASTEXITCODE) { throw 'Application build failed' }
} finally { Pop-Location }
$modelRoot = Get-ChildItem -LiteralPath (Join-Path $tools 'sensevoice') -Directory | Select-Object -First 1
$modelOut = Join-Path $out 'models/sensevoice'
$null = New-Item -ItemType Directory -Force $modelOut
$modelFiles = @('tokens.txt','model.int8.onnx','model.onnx')
foreach ($file in $modelFiles) {
    Copy-Item -LiteralPath (Join-Path $modelRoot.FullName $file) -Destination $modelOut
}
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'block-outbound.ps1') -Destination $out
Copy-Item -LiteralPath (Join-Path $root 'docs/OFFLINE-USAGE.zh-CN.md') -Destination (Join-Path $out '使用说明.md')
Copy-Item -LiteralPath (Join-Path $root 'docs/VERIFICATION.zh-CN.md') -Destination (Join-Path $out '验证报告.md')
Copy-Item -LiteralPath (Join-Path $root 'LICENSE') -Destination $out
$notices = Join-Path $out 'licenses'
$null = New-Item -ItemType Directory -Force $notices
Copy-Item -Force -LiteralPath (Join-Path $env:GOPATH 'pkg/mod/github.com/k2-fsa/sherpa-onnx-go-windows@v1.12.24/LICENSE') -Destination (Join-Path $notices 'sherpa-onnx.txt')
Copy-Item -Force -LiteralPath (Join-Path $env:GOPATH 'pkg/mod/github.com/gen2brain/malgo@v0.11.22/LICENSE') -Destination (Join-Path $notices 'malgo.txt')
Copy-Item -Force -LiteralPath (Join-Path $modelRoot.FullName 'LICENSE') -Destination (Join-Path $notices 'sensevoice-model.txt')
Copy-Item -Force -LiteralPath (Join-Path $tools 'onnxruntime-LICENSE.txt') -Destination (Join-Path $notices 'onnxruntime.txt')
# Never package extra files from a live installation, including personal notes.
$releaseFiles = $runtimeFiles + @(
    'voicesnap-offline.exe','使用说明.md','验证报告.md','LICENSE','block-outbound.ps1',
    'licenses\sherpa-onnx.txt','licenses\malgo.txt','licenses\sensevoice-model.txt','licenses\onnxruntime.txt'
) + @($modelFiles | ForEach-Object { "models\sensevoice\$_" })
$manifest = foreach ($relative in $releaseFiles) {
    '{0}  {1}' -f (Get-FileHash -LiteralPath (Join-Path $out $relative) -Algorithm SHA256).Hash.ToLowerInvariant(),$relative
}
$manifest | Set-Content -LiteralPath (Join-Path $out 'SHA256SUMS.txt') -Encoding utf8
Write-Output "Built: $out"
