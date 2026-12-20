param([Parameter(Mandatory)][ValidateSet('preflight','verify')][string]$Mode)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

if ([string]::IsNullOrWhiteSpace($env:WINDOWS_SIGNER_SUBJECT)) { throw 'Expected publisher subject missing' }
if ($Mode -eq 'preflight') {
    foreach ($id in @($env:AZURE_TENANT_ID, $env:AZURE_CLIENT_ID, $env:AZURE_SUBSCRIPTION_ID)) {
        if ($id -cnotmatch '\A[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\z') {
            throw 'Expected Azure GUID missing or invalid'
        }
    }
    if ($env:SIGNING_ENDPOINT -cnotmatch '\Ahttps://[a-z0-9]+\.codesigning\.azure\.net\z') {
        throw 'Use the regional Azure Artifact Signing endpoint without a trailing slash'
    }
    foreach ($name in @($env:SIGNING_ACCOUNT, $env:SIGNING_PROFILE)) {
        if ($name -cnotmatch '\A[A-Za-z0-9][A-Za-z0-9-]*\z') { throw 'Missing or invalid signing resource name' }
    }
    return
}

$bin = "${env:ProgramFiles(x86)}\Windows Kits\10\bin"
$tool = Get-ChildItem "$bin\10.*\x64\signtool.exe" -File |
    Sort-Object { [version]$_.Directory.Parent.Name } -Descending | Select-Object -First 1
if (!$tool) { throw 'Windows SDK SignTool missing' }
foreach ($arch in 'amd64','arm64') {
    $path = (Resolve-Path "verified\$arch\wheretoken.exe").Path
    & $tool.FullName verify /pa /all /tw /v $path
    if ($LASTEXITCODE -ne 0) { throw 'SignTool verification failed or warned' }
    $signature = Get-AuthenticodeSignature -LiteralPath $path
    if ($signature.Status -ne 'Valid' -or $signature.SignatureType -ne 'Authenticode' -or
        !$signature.TimeStamperCertificate -or $signature.SignerCertificate.Subject -cne $env:WINDOWS_SIGNER_SUBJECT) {
        throw 'Invalid Authenticode signature, timestamp or publisher'
    }
}
