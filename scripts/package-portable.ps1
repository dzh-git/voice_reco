[CmdletBinding()]
param(
    [string]$SevenZip = 'D:/Program Files/7-Zip/7z.exe',
    [string]$SfxModule = 'D:/Program Files/7-Zip/7z.sfx'
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$source = Join-Path $root 'dist/VoiceSnap-Offline'
$stageRoot = Join-Path $root ('.build-tools/portable-stage-' + [guid]::NewGuid().ToString('N'))
$stage = Join-Path $stageRoot 'VoiceSnap-Offline'
$out = Join-Path $root 'dist/VoiceSnap-Offline-Portable-x64.exe'
$archive = Join-Path $stageRoot 'VoiceSnap-Offline-Portable-x64.exe'
foreach ($path in @($SevenZip,$SfxModule,(Join-Path $source 'SHA256SUMS.txt'))) {
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing packaging input: $path" }
}
$null = New-Item -ItemType Directory -Force $stage
$sourcePrefix = [IO.Path]::GetFullPath($source) + [IO.Path]::DirectorySeparatorChar

# Use the release allowlist, never a wildcard copy of the user's live folder.
# config.json, errors.log, history files and other personal files stay excluded.
foreach ($line in Get-Content -LiteralPath (Join-Path $source 'SHA256SUMS.txt') -Encoding utf8) {
    if ($line -notmatch '^([a-fA-F0-9]{64})  (.+)$') { throw 'Invalid release manifest' }
    $expected = $Matches[1]
    $relative = $Matches[2]
    $inputPath = [IO.Path]::GetFullPath((Join-Path $source $relative))
    if (!$inputPath.StartsWith($sourcePrefix,[StringComparison]::OrdinalIgnoreCase)) { throw 'Manifest path escapes release folder' }
    if ((Get-FileHash -LiteralPath $inputPath -Algorithm SHA256).Hash -ne $expected) { throw "Release hash mismatch: $relative" }
    $dest = Join-Path $stage $relative
    $null = New-Item -ItemType Directory -Force (Split-Path $dest -Parent)
    Copy-Item -LiteralPath $inputPath -Destination $dest
}

# App-local VC runtime avoids depending on another PC's global installation.
# These are the matching, signed Microsoft x64 runtime binaries on this host.
$runtimeNames = @('vcruntime140.dll','vcruntime140_1.dll','msvcp140.dll','msvcp140_1.dll','msvcp140_2.dll','concrt140.dll','vcruntime140_threads.dll')
$runtimeInfo = foreach ($name in $runtimeNames) {
    $inputPath = Join-Path ([Environment]::SystemDirectory) $name
    $sig = Get-AuthenticodeSignature -LiteralPath $inputPath
    if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.Subject -notmatch 'O=Microsoft Corporation') { throw "Unverified VC runtime: $name" }
    Copy-Item -LiteralPath $inputPath -Destination $stage
    "$name  $((Get-Item -LiteralPath $inputPath).VersionInfo.FileVersion)  Microsoft signature verified"
}
$runtimeInfo | Set-Content -LiteralPath (Join-Path $stage 'licenses/Microsoft-runtime-info.txt') -Encoding utf8
Copy-Item -LiteralPath (Join-Path (Split-Path $SevenZip -Parent) 'License.txt') -Destination (Join-Path $stage 'licenses/7zip.txt')
@'
VoiceSnap Offline 便携版（Windows 10/11，64 位）

1. 把 VoiceSnap-Offline-Portable-x64.exe 复制到另一台电脑。
2. 双击它，选择解压位置。目标电脑不需要安装 7-Zip。
3. 打开解压出来的 VoiceSnap-Offline 文件夹，双击 voicesnap-offline.exe。
4. 等待就绪，在目标输入框放好光标，按一下右 Ctrl 开始说话，再按一下结束。

首次解压需要约 1.6 GB 可用空间。以后直接运行解压文件夹中的主程序即可。
请保留完整文件夹。不要只复制里面的主程序 EXE。

已经包含本地模型、识别引擎和基础 Microsoft C++ 运行库。
CPU 识别不需要额外下载模型、安装 Go、Python 或 7-Zip。
NVIDIA GPU 加速仍需要目标电脑已有驱动及 CUDA 12/cuDNN 9 配套依赖；否则使用 CPU。

不包含本机配置、录音、识别历史或日志。首次运行会生成默认设置。
手动输入默认保存文字到 %LOCALAPPDATA%\VoiceSnap\Daily，右键托盘可关闭“保存手动输入记录”。
如需自动采集，右键托盘勾选“后台持续记录”。此功能默认关闭，开启后记住设置。
后台转写保存到 %LOCALAPPDATA%\VoiceSnap\Background，音频临时保存在同级 Pending 目录。
自动会议记录默认开启，启动后缓冲麦克风和默认播放设备上所有应用的声音，保留最近约 60 秒。
电脑在 10 秒内累计出声约 2 秒时保存，双方安静约 10 分钟后转写。音乐、视频也可能触发。
会议软件静音时请另选“暂停会议麦克风”。右键托盘可关闭自动会议记录或打开会议记录。
自解压包不自动启动应用、不修改注册表、不设置开机启动、不自动修改防火墙。
如需防火墙出站阻止，请按使用说明执行解压目录中的 block-outbound.ps1。
将来移动程序目录后，请为新路径重新设置防火墙规则。

本包已在当前电脑的新目录验证解压和离线 CPU 推理；其他电脑的硬件和目标应用兼容性仍需实际测试。
完整限制和已有验证结果见 使用说明.md、验证报告.md。
'@ | Set-Content -LiteralPath (Join-Path $stage '先看这里.txt') -Encoding utf8

$manifest = Get-ChildItem -LiteralPath $stage -Recurse -File | ForEach-Object {
    '{0}  {1}' -f (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant(),[IO.Path]::GetRelativePath($stage,$_.FullName)
}
$manifest | Set-Content -LiteralPath (Join-Path $stage 'SHA256SUMS.txt') -Encoding utf8
Write-Output 'Compressing the complete offline portable package...'
Push-Location $stageRoot
try {
    & $SevenZip a -t7z -mx=3 -m0=LZMA2 -md=32m -mmt=2 -ms=64m -bsp0 "-sfx$SfxModule" $archive 'VoiceSnap-Offline'
    if ($LASTEXITCODE) { throw 'Self-extracting archive creation failed' }
    & $SevenZip t -bsp0 $archive
    if ($LASTEXITCODE) { throw 'Archive integrity test failed' }
} finally { Pop-Location }
Move-Item -LiteralPath $archive -Destination $out -Force
$digest = (Get-FileHash -LiteralPath $out -Algorithm SHA256).Hash.ToLowerInvariant()
"$digest  $([IO.Path]::GetFileName($out))" | Set-Content -LiteralPath ($out + '.sha256') -Encoding ascii
Write-Output "Package: $out"
Write-Output "Stage retained for verification: $stageRoot"
