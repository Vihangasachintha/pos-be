param(
    [switch]$MigrateOnly
)

$ErrorActionPreference = 'Stop'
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
    } finally {
        $env:SUPERPOS_MIGRATION_URL = $originalMigrationUrl
    }

    if ($MigrateOnly) {
        $env:SUPERPOS_TEST_DATABASE_URL = "postgres://superpos_migrator:$migrationPassword@$address/superpos_test?sslmode=disable"
        return
    }

    $originalDatabaseUrl = $env:SUPERPOS_DATABASE_URL
    try {
        $env:SUPERPOS_DATABASE_URL = "postgres://superpos_app:$runtimePassword@$address/superpos_dev?sslmode=disable"
        go run ./cmd/superpos serve
        exit $LASTEXITCODE
    } finally {
        $env:SUPERPOS_DATABASE_URL = $originalDatabaseUrl
    }
} finally {
    Pop-Location
}
