param(
    [switch]$MigrateOnly,
    [switch]$Worker,
    [ValidateSet('bootstrap', 'admin-add', 'admin-status', 'seed-dev-admin')]
    [string]$AdminCommand,
    [string]$Username,
    [string]$FullName,
    [string]$EmailAddress,
    [ValidateSet('active', 'locked', 'disabled')]
    [string]$Status
)

$ErrorActionPreference = 'Stop'
if ($AdminCommand -and ($MigrateOnly -or -not $Username)) {
    throw 'Use -AdminCommand with -Username to run one administrator maintenance command.'
}
if ($Worker -and ($MigrateOnly -or $AdminCommand)) {
    throw 'Run -Worker separately after migration and reconciliation.'
}
if ($AdminCommand -eq 'admin-status' -and -not $Status) {
    throw 'Supply -Status when setting an administrator status.'
}
if ($AdminCommand -in @('bootstrap', 'admin-add', 'seed-dev-admin') -and -not $FullName) {
    throw 'Supply -FullName when provisioning an administrator.'
}
if ($AdminCommand -eq 'seed-dev-admin' -and -not $EmailAddress) {
    throw 'Supply -EmailAddress when seeding a development administrator.'
}
Push-Location $PSScriptRoot
try {
    if (-not (Test-Path -LiteralPath .env)) {
        @(
            "SUPERPOS_MIGRATION_PASSWORD=$([guid]::NewGuid().ToString('N'))"
            "SUPERPOS_RUNTIME_PASSWORD=$([guid]::NewGuid().ToString('N'))"
        ) | Set-Content -LiteralPath .env -Encoding ascii
    }

    $composeJson = docker compose config --format json db
    if ($LASTEXITCODE -ne 0) { throw 'Could not read the Docker Compose configuration.' }
    $databaseConfig = (($composeJson -join [Environment]::NewLine) | ConvertFrom-Json).services.db.environment

    docker compose up -d --wait db
    if ($LASTEXITCODE -ne 0) { throw 'Could not start PostgreSQL. Check Docker Desktop and the Compose output.' }

    $address = docker compose port db 5432
    if ($LASTEXITCODE -ne 0 -or -not $address) { throw 'PostgreSQL has no published port.' }
    $migrationPassword = [Uri]::EscapeDataString($databaseConfig.POSTGRES_PASSWORD)
    $runtimePassword = [Uri]::EscapeDataString($databaseConfig.SUPERPOS_RUNTIME_PASSWORD)

    $originalMigrationUrl = $env:SUPERPOS_MIGRATION_URL
    try {
        $env:SUPERPOS_MIGRATION_URL = "postgres://superpos_migrator:$migrationPassword@$address/superpos_dev?sslmode=disable"
        go run ./cmd/superpos migrate
        if ($LASTEXITCODE -ne 0) { throw 'Database migration failed.' }
        if ($AdminCommand -eq 'admin-status') {
            go run ./cmd/superpos admin-status $Username $Status
            if ($LASTEXITCODE -ne 0) { throw 'Could not update the administrator status.' }
            return
        }
        if ($AdminCommand) {
            $goArguments = @('run', './cmd/superpos', $AdminCommand, $Username, $FullName)
            if ($AdminCommand -eq 'seed-dev-admin') {
                $goArguments = @('run', './dev/seed-admin.go', $Username, $FullName, $EmailAddress)
            }
            $secret = Read-Host 'Administrator password' -AsSecureString
            $secretHandle = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secret)
            $originalOutputEncoding = $OutputEncoding
            try {
                $OutputEncoding = [System.Text.UTF8Encoding]::new($false)
                [Runtime.InteropServices.Marshal]::PtrToStringBSTR($secretHandle) |
                    go @goArguments
                if ($LASTEXITCODE -ne 0) { throw 'Could not provision the administrator.' }
            } finally {
                $OutputEncoding = $originalOutputEncoding
                [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($secretHandle)
                $secret.Dispose()
            }
            return
        }
    } finally {
        $env:SUPERPOS_MIGRATION_URL = $originalMigrationUrl
    }

    if ($MigrateOnly) {
        $env:SUPERPOS_TEST_DATABASE_URL = "postgres://superpos_migrator:$migrationPassword@$address/superpos_test?sslmode=disable"
        return
    }

    $originalDatabaseUrl = $env:SUPERPOS_DATABASE_URL
    $originalOrigin = $env:SUPERPOS_APP_ORIGIN
    $originalAllowLocal = $env:SUPERPOS_ALLOW_LOCAL_HTTP
    $originalDevelopmentSales = $env:SUPERPOS_ENABLE_DEVELOPMENT_SALES
    try {
        $env:SUPERPOS_DATABASE_URL = "postgres://superpos_app:$runtimePassword@$address/superpos_dev?sslmode=disable"
        if ($Worker) {
            go run ./cmd/superpos worker
            exit $LASTEXITCODE
        }
        if (-not $env:SUPERPOS_APP_ORIGIN) {
            $env:SUPERPOS_APP_ORIGIN = 'http://localhost:4200'
            $env:SUPERPOS_ALLOW_LOCAL_HTTP = '1'
        }
        if (-not (Test-Path Env:SUPERPOS_ENABLE_DEVELOPMENT_SALES) -and
            $env:SUPERPOS_ALLOW_LOCAL_HTTP -eq '1' -and $env:SUPERPOS_APP_ORIGIN.StartsWith('http://')) {
            $env:SUPERPOS_ENABLE_DEVELOPMENT_SALES = '1'
        }
        go run ./cmd/superpos serve
        exit $LASTEXITCODE
    } finally {
        $env:SUPERPOS_DATABASE_URL = $originalDatabaseUrl
        $env:SUPERPOS_APP_ORIGIN = $originalOrigin
        $env:SUPERPOS_ALLOW_LOCAL_HTTP = $originalAllowLocal
        $env:SUPERPOS_ENABLE_DEVELOPMENT_SALES = $originalDevelopmentSales
    }
} finally {
    Pop-Location
}
