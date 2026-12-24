$ErrorActionPreference = 'Stop'
$launcher = Join-Path $PSScriptRoot '..\start-backend.ps1'
& $launcher -AdminCommand seed-dev-admin -Username 'pos' -FullName 'POS Administrator' -EmailAddress 'pos@gmail.com'
