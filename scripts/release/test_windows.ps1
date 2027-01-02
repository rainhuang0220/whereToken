# Linux/macOS only. Simulate the SDK exit status and certificate metadata.
$ErrorActionPreference = 'Stop'
if ($IsWindows) { throw 'Use a non-Windows preview runner' }
$env:AZURE_CLIENT_ID = $env:AZURE_TENANT_ID = $env:AZURE_SUBSCRIPTION_ID = [guid]::Empty.ToString()
$env:WINDOWS_SIGNER_SUBJECT = 'CN=Example'
$env:SIGNING_ENDPOINT = 'https://eus.codesigning.azure.net'
$env:SIGNING_ACCOUNT = $env:SIGNING_PROFILE = 'example'
& "$PSScriptRoot/windows.ps1" preflight

function Assert-Blocked([string]$Mode, [string]$Reason) {
    try {
        & "$PSScriptRoot/windows.ps1" $Mode
    } catch {
        if ($_.Exception.Message -like "*$Reason*") { return }
        throw
    }
    throw "Expected failure for $Reason"
}

$env:SIGNING_ENDPOINT += '.example.org'
Assert-Blocked preflight 'regional Azure'
$global:toolPath = '/usr/bin/true'
$global:signature = [pscustomobject]@{
    Status = 'Valid'
    SignatureType = 'Authenticode'
    TimeStamperCertificate = 'example'
    SignerCertificate = [pscustomobject]@{Subject = 'CN=Example'}
}
function Get-ChildItem {
    [pscustomobject]@{
        FullName = $global:toolPath
        Directory = @{ Parent = @{ Name = '10.0.1.2' } }
    }
}
function Resolve-Path { [pscustomobject]@{Path = 'example'} }
function Get-AuthenticodeSignature { $global:signature }
& "$PSScriptRoot/windows.ps1" verify
$global:signature.SignerCertificate.Subject = 'CN=Other'
Assert-Blocked verify 'Invalid Authenticode'
$global:signature.SignerCertificate.Subject = 'CN=Example'
$global:signature.TimeStamperCertificate = $null
Assert-Blocked verify 'Invalid Authenticode'
$global:toolPath = '/usr/bin/false'
Assert-Blocked verify 'SignTool verification'
