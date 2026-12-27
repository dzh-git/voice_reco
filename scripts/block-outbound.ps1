#Requires -RunAsAdministrator
[CmdletBinding()]
param([string]$ExecutablePath = (Join-Path $PSScriptRoot 'voicesnap-offline.exe'))
$ErrorActionPreference = 'Stop'
$resolved = (Resolve-Path -LiteralPath $ExecutablePath).ProviderPath
if ([IO.Path]::GetExtension($resolved) -ne '.exe') { throw 'Provide the application EXE path.' }
$sha = [Security.Cryptography.SHA256]::Create()
try { $hash = ([BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($resolved.ToLowerInvariant()))) -replace '-','').Substring(0,12) }
finally { $sha.Dispose() }
$ruleName = "VoiceSnapOffline-Out-$hash"
$existing = Get-NetFirewallRule -Name $ruleName -ErrorAction SilentlyContinue
if ($existing) {
    $existing | Set-NetFirewallRule -Enabled True -Direction Outbound -Action Block -Profile Any
    $existing | Get-NetFirewallApplicationFilter | Set-NetFirewallApplicationFilter -Program $resolved
} else {
    New-NetFirewallRule -Name $ruleName -DisplayName 'VoiceSnap Offline - Block outbound' -Group 'VoiceSnap Offline' -Direction Outbound -Action Block -Program $resolved -Enabled True -Profile Any -Protocol Any | Out-Null
}
Get-NetFirewallRule -Name $ruleName | Format-Table Name,Enabled,Direction,Action,Profile
Write-Output 'Rule is bound to this absolute EXE path. Re-run after moving the program.'
