#!/usr/bin/env bash
set -euo pipefail
psql --no-psqlrc --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" --set ON_ERROR_STOP=1 <<'SQL'
\getenv runtime_password SUPERPOS_RUNTIME_PASSWORD
CREATE ROLE superpos_app LOGIN PASSWORD :'runtime_password';
REVOKE CONNECT ON DATABASE superpos_dev FROM PUBLIC;
GRANT CONNECT ON DATABASE superpos_dev TO superpos_app;
CREATE DATABASE superpos_test;
REVOKE CONNECT ON DATABASE superpos_test FROM PUBLIC;
SQL
