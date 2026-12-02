#!/usr/bin/env bash
# usage: run.sh <csp> <phase> [flags]
#   csp:   aws azure gcp alibaba tencent ibm openstack ncp nhn kt ktclassic
#   phase: read | keypair | vm | cleanup | images
# Loads $CRED_DIR/.<csp>-credential (default ~/.cb-spider) into SL_* env vars of the verifier
# process only: nothing is written or printed. The verifier binary is built into a temp dir.
set -euo pipefail
CSP="$1"; PHASE="$2"; shift 2
DIR="$(cd "$(dirname "$0")" && pwd)"
CRED_DIR="${CRED_DIR:-$HOME/.cb-spider}"
BIN="${TMPDIR:-/tmp}/spiderlib-csp-verify"
(cd "$DIR" && go build -o "$BIN" .)
(
  set +x
  # shellcheck disable=SC1090
  source "$CRED_DIR/.${CSP}-credential"
  case "$CSP" in
    aws)       export SL_ClientId="$aws_access_key_id" SL_ClientSecret="$aws_secret_access_key" ;;
    azure)     export SL_ClientId="$azure_client_id" SL_ClientSecret="$azure_client_secret" SL_TenantId="$azure_tenant_id" SL_SubscriptionId="$azure_subscription_id" ;;
    gcp)       export SL_PrivateKey="$gcp_private_key" SL_ProjectID="$gcp_project_id" SL_ClientEmail="$gcp_client_email" ;;
    alibaba)   export SL_ClientId="$alibaba_client_id" SL_ClientSecret="$alibaba_client_secret" ;;
    tencent)   export SL_ClientId="$tencent_secret_id" SL_ClientSecret="$tencent_secret_key" ;;
    ibm)       export SL_ApiKey="$ibm_api_key" ;;
    openstack) export SL_IdentityEndpoint="$openstack_identity_endpoint" SL_Username="$openstack_username" SL_Password="$openstack_password" SL_DomainName="$openstack_domain_name" SL_ProjectID="$openstack_project_id" ;;
    nhn)       EP="${nhn_identity_endpoint%/}"; [[ "$EP" == */2.0 ]] && EP="${EP%/2.0}/v2.0"   # in-memory fix of the "/2.0" typo
               export SL_IdentityEndpoint="$EP" SL_Username="$nhn_username" SL_Password="$nhn_password" SL_DomainName="$nhn_domain_name" SL_TenantId="$nhn_tenant_id" ;;
    ncp)       export SL_ClientId="$ncp_client_id" SL_ClientSecret="$ncp_client_secret" ;;
    kt)        export SL_IdentityEndpoint="$kt_identity_endpoint" SL_Username="$kt_username" SL_Password="$kt_password" SL_DomainName="$kt_domain_name" SL_ProjectID="$kt_project_id" ;;
    ktclassic) export SL_ClientId="$ktclassic_client_id" SL_ClientSecret="$ktclassic_client_secret" ;;
    *) echo "unknown csp"; exit 2 ;;
  esac
  unset CBSPIDER_ROOT CBLOG_ROOT
  exec "$BIN" -csp "$CSP" -phase "$PHASE" "$@"
)
