#!/bin/bash

# NHN RDBMS Charset Configuration Test Script
#
# PREREQUISITE: this instance must have the "Direct Control" option (DB schema & user control) enabled
# in the NHN console before running this test. NHN's native API has no charset/collation field, so
# CB-Spider falls back to a plain SQL CREATE DATABASE whenever Charset/Collation is requested (see
# RDBMSManager.go's rdbmsDatabaseSQLFallbackEligible) -- but NHN blocks that for the master account
# by default. CB-Spider cannot check or enable Direct Control itself; if it isn't on, this test
# will fail with a SQL permission error (e.g. "command denied") rather than CB-Spider's own
# "not supported" message, since the error comes straight from the MySQL/MariaDB engine. See
# NHN Cloud's RDS documentation for how to enable Direct Control, and ../charset-test/README.md
# (if listed there) for the tradeoffs -- enabling it grants broad privileges to all existing users
# on this instance.
export CSP_NAME="NHN"
export CONNECTION_NAME="nhn-korea-pangyo1-config"
export RDBMS_NAME="cb-spider-mysql-test"
export MASTER_USER_NAME="myadmin"
export MASTER_USER_PASSWORD="Password123!"
export RESULT_FILE="${RESULT_DIR:-/tmp/rdbms_charset_results}/result_nhn.txt"

if [[ "${NHN_DIRECT_CONTROL_ENABLED:-false}" != "true" ]]; then
    echo "[${CSP_NAME}] SKIP: NHN Direct Control is console-only and not confirmed for this instance; enable it in the NHN console and set NHN_DIRECT_CONTROL_ENABLED=true to run this test"
    mkdir -p "$(dirname "${RESULT_FILE}")"
    echo "${CSP_NAME}|SKIP|SKIP|SKIP|SKIP|SKIP|SKIP|0s" > "${RESULT_FILE}"
    exit 0
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
"${SCRIPT_DIR}/common-charset-test.sh"
