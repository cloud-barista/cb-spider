#!/bin/bash

# NCP RDBMS TLS Connection Test Script
export CSP_NAME="NCP"
export CONNECTION_NAME="ncp-korea1-config"
export RDBMS_NAME="cb-spider-mysql-test"
export MASTER_USER_NAME="myadmin"
export MASTER_USER_PASSWORD="Password123!"
export RESULT_FILE="${RESULT_DIR:-/tmp/rdbms_tls_results}/result_ncp.txt"

if true; then
    echo "[${CSP_NAME}] SKIP: NCP RDBMS supports only Private Mode (PublicAccess=false); a live TLS connection from outside the VPC is not possible (see the RDBMS Management Guide, NCP NCPAutoOpenACG option)"
    mkdir -p "$(dirname "${RESULT_FILE}")"
    echo "${CSP_NAME}|N/A|N/A|SKIP|SKIP|SKIP|SKIP|0s" > "${RESULT_FILE}"
    exit 0
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
"${SCRIPT_DIR}/common-tls-test.sh"
