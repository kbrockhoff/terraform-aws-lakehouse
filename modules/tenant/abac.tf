# ----
# Attribute roles (spec 004 FR-005, FR-008 to FR-010, FR-012; attribute_role method)
# ----

# One IAM role per (mapping, translated label value). Eligible sessions whose mapped tag
# translates to the role's value may assume it; the role then holds exactly the reader grants for
# that value (permissions.tf), so LF-TBAC keeps covering new tables and column labels.

# federated_providers stays empty: the sandbox could not confirm aws:FederatedProvider on the
# chained call, so tag provenance is enforced at the eligible principal (spec FR-012 note, D1)
module "abac_trust" {
  source   = "../abac-trust-policy"
  for_each = local.abac_role_entries

  eligible_principals = each.value.eligible_principals
  tag_key             = each.value.tag_key
  tag_values          = each.value.tag_values
  required_tags       = each.value.require_session_tags
  mapped_tag_keys     = local.abac_mapped_tag_keys
  federated_providers = []
}

resource "aws_iam_role" "abac" {
  for_each = local.abac_role_entries

  name        = local.abac_role_name[each.key]
  path        = "/lakehouse/abac/"
  description = "Attribute role for tenant ${var.name}, mapping ${each.value.mapping}, ${each.value.label} = ${each.value.label_value}"
  # The trust allows sts:SetSourceIdentity, so a source identity set at federation passes through
  # role chaining into this role and CloudTrail attributes access to the person (FR-015, plan R9)
  assume_role_policy   = module.abac_trust[each.key].json
  max_session_duration = local.effective.abac_session_duration_seconds
  permissions_boundary = local.effective.abac_permissions_boundary_arn != "" ? local.effective.abac_permissions_boundary_arn : null

  tags = merge(local.tags, {
    "lakehouse:tenant"      = var.name
    "lakehouse:mapping"     = each.value.mapping
    "lakehouse:label-value" = each.value.label_value
  })

  lifecycle {
    precondition {
      condition     = module.abac_trust[each.key].length <= local.effective.abac_trust_policy_max_chars
      error_message = "Tenant ${var.name}, mapping ${each.value.mapping}, ${each.value.label} = ${each.value.label_value}: the attribute-role trust policy is ${module.abac_trust[each.key].length} characters, above abac_config.trust_policy_max_chars (${local.effective.abac_trust_policy_max_chars}). Split the mapping, or raise the IAM role trust policy quota and abac_config.trust_policy_max_chars (up to 4096)."
    }
    # Per-tenant budget, which also covers standalone tenants; the root checks the account total
    precondition {
      condition     = length(local.abac_role_entries) <= local.effective.abac_role_budget
      error_message = "Tenant ${var.name}: ${length(local.abac_role_entries)} attribute roles exceed abac_config.role_budget (${local.effective.abac_role_budget}). Reduce attribute_role label values, use native_grant, or raise the IAM role quota and role_budget."
    }
  }
}

# Exactly the reader document (iam-documents.tf): no DML workgroup, no write, label, or grant actions
resource "aws_iam_role_policy" "abac" {
  for_each = local.abac_role_entries

  name   = "lakehouse-reader"
  role   = aws_iam_role.abac[each.key].id
  policy = data.aws_iam_policy_document.persona["abac/${each.key}"].json
}

# Lake Formation rejects grants to a role IAM has not propagated yet
resource "time_sleep" "abac_role_propagation" {
  count = length(local.abac_role_entries) > 0 ? 1 : 0

  create_duration = "15s"
  triggers = {
    role_arns = join(",", sort([for r in aws_iam_role.abac : r.arn]))
  }
}

# ----
# Reconciler (native_grant method; plan Compute, Security)
# ----

locals {
  abac_reconciler_name = "${local.name_prefix}-${var.name}-abac-reconciler"
  # DESCRIBE on every value of the LF-tag keys the reconciler reads to evaluate resource labels
  abac_reconciler_tag_values = merge(
    { (local.tenant_tag_key) = ["member"] },
    { (var.platform.lf_tags.zone.key) = var.platform.lf_tags.zone.values },
    { (var.platform.lf_tags.sensitivity.key) = var.platform.lf_tags.sensitivity.values },
    { (var.platform.lf_tags.domain.key) = var.platform.lf_tags.domain.values },
    { for r, key in var.platform.lf_tags.regulations : key => ["no", "yes"] },
  )
}

module "abac_reconciler" {
  source = "../abac-reconciler"
  count  = local.abac_native_enabled ? 1 : 0

  name                     = local.abac_reconciler_name
  tenant                   = var.name
  account_id               = local.account_id
  partition                = local.partition
  region                   = local.region
  desired_state            = local.abac_desired_state
  zone_catalog_ids         = local.catalog_id
  database_name            = var.name
  kms_key_arn              = var.platform.kms_key_arn
  log_retention_days       = local.effective.abac_reconciler_log_retention_days
  schedule_expression      = local.effective.abac_reconcile_schedule
  alarms_enabled           = local.effective.alarms_enabled
  alarm_sns_topic_arn      = var.platform.alarm_sns_topic_arn
  permissions_boundary_arn = local.effective.abac_permissions_boundary_arn
  tags                     = local.tags

  # The invocation input carries these IDs, so the reconcile runs after the scope grants, and the
  # destroy-time revoke_all runs before they are removed (plan, State Management)
  grants_ready = concat(
    aws_lakeformation_permissions.abac_reconciler_database[*].id,
    aws_lakeformation_permissions.abac_reconciler_table[*].id,
    [for g in aws_lakeformation_permissions.abac_reconciler_tag : g.id],
  )
}

# Bounded grantable scope (FR-009, sandbox S6): the reconciler can pass on only read access to this
# tenant's resources and is not a data-lake admin. The scope covers all tenant zones, not only the
# native mappings' zones: if it narrowed in place when a mapping dropped a zone, the reconciler would
# lose sight of its own grants there before the invocation runs (analysis G3). Terraform orders
# module internals per resource: the grants need only the role, and only the invocation waits for
# the grants, so there is no cycle.

# Lake Formation rejects grants to a role IAM has not propagated yet
resource "time_sleep" "abac_reconciler_role" {
  count = local.abac_native_enabled ? 1 : 0

  create_duration = "15s"
  triggers = {
    role_arn = module.abac_reconciler[0].role_arn
  }
}
resource "aws_lakeformation_permissions" "abac_reconciler_database" {
  count = local.abac_native_enabled ? 1 : 0

  principal                     = time_sleep.abac_reconciler_role[0].triggers.role_arn
  permissions                   = ["DESCRIBE"]
  permissions_with_grant_option = ["DESCRIBE"]

  lf_tag_policy {
    catalog_id    = local.account_id
    resource_type = "DATABASE"
    expression {
      key    = local.tenant_tag_key
      values = ["member"]
    }
    expression {
      key    = var.platform.lf_tags.zone.key
      values = sort(tolist(local.zones))
    }
  }

  depends_on = [aws_lakeformation_resource_lf_tags.database, aws_lakeformation_lf_tag.tenant, terraform_data.admin_guard]
}

resource "aws_lakeformation_permissions" "abac_reconciler_table" {
  count = local.abac_native_enabled ? 1 : 0

  principal                     = time_sleep.abac_reconciler_role[0].triggers.role_arn
  permissions                   = ["SELECT", "DESCRIBE"]
  permissions_with_grant_option = ["SELECT", "DESCRIBE"]

  lf_tag_policy {
    catalog_id    = local.account_id
    resource_type = "TABLE"
    expression {
      key    = local.tenant_tag_key
      values = ["member"]
    }
    expression {
      key    = var.platform.lf_tags.zone.key
      values = sort(tolist(local.zones))
    }
  }

  depends_on = [aws_lakeformation_resource_lf_tags.database, aws_lakeformation_lf_tag.tenant, terraform_data.admin_guard]
}

resource "aws_lakeformation_permissions" "abac_reconciler_tag" {
  for_each = local.abac_native_enabled ? local.abac_reconciler_tag_values : {}

  principal   = time_sleep.abac_reconciler_role[0].triggers.role_arn
  permissions = ["DESCRIBE"]

  lf_tag {
    catalog_id = local.account_id
    key        = each.key
    values     = each.value
  }

  depends_on = [aws_lakeformation_lf_tag.tenant, terraform_data.admin_guard]
}
