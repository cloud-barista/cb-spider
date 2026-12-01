#!/bin/bash

# NCP RDBMS Collation Configuration Test Script
# Note: NCP has no native charset/collation field; CB-Spider always routes through NCP's
# documented `sys.ncp_create_db('name','charset','collation')` stored procedure over direct SQL
# whenever Charset/Collation is requested (see RDBMSManager.go's rdbmsDatabaseSQLStatementBuilder),
# which is why MASTER_USER_NAME/PASSWORD are required here.
export CSP_NAME="NCP"
export CONNECTION_NAME="ncp-korea1-config"
export RDBMS_NAME="cb-spider-mysql-test"
export MASTER_USER_NAME="myadmin"
export MASTER_USER_PASSWORD="Password123!"
export RESULT_FILE="${RESULT_DIR:-/tmp/rdbms_collation_results}/result_ncp.txt"

if true; then
    echo "[${CSP_NAME}] SKIP: NCP RDBMS supports only Private Mode (PublicAccess=false); charset/collation options and direct SQL access are not available (see the RDBMS Management Guide, NCP NCPAutoOpenACG option)"
    mkdir -p "$(dirname "${RESULT_FILE}")"
    echo "${CSP_NAME}|SKIP|SKIP|SKIP|SKIP|SKIP|SKIP|0s" > "${RESULT_FILE}"
    exit 0
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
"${SCRIPT_DIR}/common-collation-test.sh"
