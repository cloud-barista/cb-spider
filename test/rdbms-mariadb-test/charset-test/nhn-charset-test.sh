#!/bin/bash

# NHN RDBMS Charset Configuration Test Script (MariaDB)
#
# PREREQUISITE: this instance must have the "Direct Control" option (DB schema & user control) enabled
# in the NHN console before running this test -- see
# ../../rdbms-mysql-test/charset-test/nhn-charset-test.sh for the full explanation. Without it,
# this test will fail with a SQL permission error from the MariaDB engine itself, not a CB-Spider
# "not supported" message.
export CSP_NAME="NHN"
export CONNECTION_NAME="nhn-korea-pangyo1-config"
export RDBMS_NAME="cb-spider-mariadb-test"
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
