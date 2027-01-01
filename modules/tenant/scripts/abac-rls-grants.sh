#!/usr/bin/env bash
# Grants or revokes the Lake Formation rights the ABAC reconciler needs for row-filter (RLS)
# policies (spec 004, T055 probes 2027-01-01):
#   - CREATE_RLS_POLICY on the catalog, to create the policies. The creator then holds ALTER, DROP,
#     DESCRIBE, and ASSOCIATE on its own policies, so update, delete, and attach need nothing more.
#   - MANAGE_TAG_POLICY on each LF-tag value of the attachment expression, to attach by LF-tag.
#
# Run by terraform_data.abac_reconciler_rls: ACTION=grant at create, ACTION=revoke at destroy.
# Neither hashicorp/aws nor awscc can express these grants: both reject CREATE_RLS_POLICY, and the
# provider cannot revoke an LF-tag grant held by a read-only admin (awslkhs-33w4.2, awslkhs-33w4.3).
#
# Every input arrives as an environment variable built by Terraform, so no value is interpolated
# into a command string:
#   ACTION         grant or revoke
#   ACCOUNT_ID     account the deployment targets; the credentials must belong to it
#   REGION         Region of the catalog
#   PRINCIPAL_ARN  the reconciler execution role
#   GRANTS         one grant per line: <permission><TAB><--resource JSON>
set -euo pipefail

: "${ACTION:?}" "${ACCOUNT_ID:?}" "${REGION:?}" "${PRINCIPAL_ARN:?}" "${GRANTS:?}"
export AWS_PAGER=""

log() { printf 'abac-rls-grants: %s\n' "$*" >&2; }

case "$ACTION" in
  grant | revoke) ;;
  *)
    log "ACTION must be grant or revoke, not ${ACTION}"
    exit 1
    ;;
esac

# The AWS CLI uses the environment's credentials, not Terraform's provider configuration, so
# refuse to act in any other account
caller=$(aws sts get-caller-identity --region "$REGION" --query Account --output text)
if [ "$caller" != "$ACCOUNT_ID" ]; then
  log "the AWS CLI credentials belong to account ${caller}, not ${ACCOUNT_ID}; refusing to act"
  exit 1
fi

principal="DataLakePrincipalIdentifier=${PRINCIPAL_ARN}"

while IFS=$'\t' read -r permission resource; do
  [ -n "$permission" ] || continue
  if [ "$ACTION" = "grant" ]; then
    # Granting a permission the principal already holds succeeds, so a re-run is harmless
    aws lakeformation grant-permissions --region "$REGION" --catalog-id "$ACCOUNT_ID" \
      --principal "$principal" --permissions "$permission" --resource "$resource" >/dev/null
    log "granted ${permission} on ${resource}"
    continue
  fi
  # Revoke tolerates a grant that is already gone (removed by hand, or with a deleted LF-tag), so
  # destroy converges; any other error fails it
  if err=$(aws lakeformation revoke-permissions --region "$REGION" --catalog-id "$ACCOUNT_ID" \
    --principal "$principal" --permissions "$permission" --resource "$resource" 2>&1 >/dev/null); then
    log "revoked ${permission} on ${resource}"
    continue
  fi
  case "$err" in
    *"No permissions revoked"* | *EntityNotFoundException*)
      log "nothing to revoke: ${permission} on ${resource}"
      ;;
    *)
      log "revoke of ${permission} on ${resource} failed: ${err}"
      exit 1
      ;;
  esac
done <<<"$GRANTS"
