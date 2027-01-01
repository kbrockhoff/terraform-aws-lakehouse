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
  # The reconciler reads LF-tags as a Lake Formation read-only admin, which needs no tag grants
  # (T055 probe 2027-01-01). Row filters need the RLS rights below: the tenant tag value and the
  # zones of the row-filter mappings make up each attachment expression.
  abac_rls_zones = sort(distinct(flatten([for m in values(local.abac_native_mappings) : m.zones if m.row_filter != null])))
  # One "<permission><TAB><resource JSON>" line per grant, the script's input format
  abac_rls_grants = length(local.abac_rls_zones) == 0 ? [] : [
    "CREATE_RLS_POLICY\t${jsonencode({ Catalog = {} })}",
    "MANAGE_TAG_POLICY\t${jsonencode({ LFTag = { CatalogId = local.account_id, TagKey = local.tenant_tag_key, TagValues = ["member"] } })}",
    "MANAGE_TAG_POLICY\t${jsonencode({ LFTag = { CatalogId = local.account_id, TagKey = var.platform.lf_tags.zone.key, TagValues = local.abac_rls_zones } })}",
  ]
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
  role_name                = var.abac_reconciler_role_name
  tags                     = local.tags

  # The invocation input carries these IDs, so the reconcile runs after the scope grants, and the
  # destroy-time revoke_all runs before they are removed (plan, State Management)
  grants_ready = concat(
    aws_lakeformation_permissions.abac_reconciler_database[*].id,
    aws_lakeformation_permissions.abac_reconciler_table[*].id,
    terraform_data.abac_reconciler_rls[*].id,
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

# Row-filter (RLS) rights, granted through the AWS CLI: hashicorp/aws and awscc both reject
# CREATE_RLS_POLICY, and the provider cannot revoke an LF-tag grant held by a read-only admin
# (awslkhs-33w4.2, awslkhs-33w4.3). The step runs with the environment's credentials, which must be
# the deployer's (a data-lake admin) in this account; the script refuses any other account. A
# changed zone set replaces it: the old rights are revoked, then the new ones granted. Destroy
# revokes after the reconciler's revoke_all, which waits on this step through grants_ready.
resource "terraform_data" "abac_reconciler_rls" {
  count = local.abac_native_enabled && length(local.abac_rls_grants) > 0 ? 1 : 0

  triggers_replace = {
    account_id = local.account_id
    region     = local.region
    principal  = time_sleep.abac_reconciler_role[0].triggers.role_arn
    grants     = join("\n", local.abac_rls_grants)
    script     = "${path.module}/scripts/abac-rls-grants.sh"
  }

  provisioner "local-exec" {
    command     = self.triggers_replace.script
    interpreter = ["bash"]
    environment = {
      ACTION        = "grant"
      ACCOUNT_ID    = self.triggers_replace.account_id
      REGION        = self.triggers_replace.region
      PRINCIPAL_ARN = self.triggers_replace.principal
      GRANTS        = self.triggers_replace.grants
    }
  }

  provisioner "local-exec" {
    when        = destroy
    command     = self.triggers_replace.script
    interpreter = ["bash"]
    environment = {
      ACTION        = "revoke"
      ACCOUNT_ID    = self.triggers_replace.account_id
      REGION        = self.triggers_replace.region
      PRINCIPAL_ARN = self.triggers_replace.principal
      GRANTS        = self.triggers_replace.grants
    }
  }

  depends_on = [aws_lakeformation_lf_tag.tenant, terraform_data.admin_guard]
}


# ----
# Trust guidance for operator-owned eligible principals (FR-013; T034, T070, T078)
# ----

locals {
  # Session tag keys each mapping reads: mapped, required, and row-filter keys
  abac_mapping_keys = {
    for k, m in local.abac_mappings : k => distinct(concat([m.session_tag_key], keys(m.require_session_tags), m.row_filter_keys))
  }
  # Native eligibility is tenant-wide (FR-007): a principal carrying the tenant's eligibility tag
  # satisfies every native mapping's grants, so its sessions must not set any native mapping's keys
  abac_native_principals = distinct(flatten([for m in values(local.abac_mappings) : m.eligible_principals if m.method == "native_grant"]))
  abac_guarded_mappings = {
    for p in distinct(flatten([for m in values(local.abac_mappings) : m.eligible_principals])) : p => sort([
      for k, m in local.abac_mappings : k
      if contains(m.eligible_principals, p) || (m.method == "native_grant" && contains(local.abac_native_principals, p))
    ])
  }
  # Each key keeps the sources its own mappings declare, so a source trusted for one key cannot set
  # another (keys are grouped by identical source sets, one allow and one deny statement per group)
  abac_key_sources = {
    for p, ks in local.abac_guarded_mappings : p => {
      for key in distinct(flatten([for k in ks : local.abac_mapping_keys[k]])) : key => sort(distinct(flatten([
        for k in ks : local.abac_mappings[k].trusted_tag_sources if contains(local.abac_mapping_keys[k], key)
      ])))
    }
  }
  abac_eligible_guidance = {
    for p, ks in local.abac_guarded_mappings : p => {
      # Mappings that name the principal (check messages, eligibility tag)
      mappings = sort([for k in ks : k if contains(local.abac_mappings[k].eligible_principals, p)])
      tag_keys = sort(keys(local.abac_key_sources[p]))
      sources  = sort(distinct(flatten(values(local.abac_key_sources[p]))))
      groups = [
        for sig, keys in { for key, srcs in local.abac_key_sources[p] : join(" ", srcs) => key... } : {
          tag_keys = sort(keys)
          sources  = local.abac_key_sources[p][keys[0]]
        }
      ]
    }
  }
  abac_eligibility_tag = { key = "lakehouse:abac-eligible:${var.name}", value = "true" }
}

# Statements for the trust policy of each eligible principal. The module never writes an operator's
# trust policy; it publishes these fragments and warns (abac-eligible-check) when a role drifts.
data "aws_iam_policy_document" "eligible_trust_guidance" {
  for_each = local.abac_eligible_guidance

  # Only declared sources may tag sessions with each key; one statement per group of keys that
  # share their sources (suffixed 1, 2, ... when there is more than one group)
  dynamic "statement" {
    for_each = [for g in each.value.groups : g if length(g.sources) > 0]

    content {
      sid     = length([for g in each.value.groups : g if length(g.sources) > 0]) == 1 ? "AllowTagSessionFromTrustedSources" : "AllowTagSessionFromTrustedSources${statement.key + 1}"
      effect  = "Allow"
      actions = ["sts:TagSession"]

      dynamic "principals" {
        for_each = { for kind, arns in {
          Federated = [for s in statement.value.sources : s if can(regex(":(saml|oidc)-provider/", s))]
          AWS       = [for s in statement.value.sources : s if can(regex(":role/", s))]
        } : kind => arns if length(arns) > 0 }

        content {
          type        = principals.key
          identifiers = principals.value
        }
      }

      condition {
        test     = "ForAnyValue:StringEquals"
        variable = "aws:TagKeys"
        values   = statement.value.tag_keys
      }
    }
  }

  # IfExists: a federated call has no aws:PrincipalArn and a role call no aws:FederatedProvider,
  # so each condition only tests the kind of caller it names
  dynamic "statement" {
    for_each = each.value.groups

    content {
      sid     = length(each.value.groups) == 1 ? "DenyMappedTagsFromOthers" : "DenyMappedTagsFromOthers${statement.key + 1}"
      effect  = "Deny"
      actions = ["sts:TagSession"]

      principals {
        type        = "AWS"
        identifiers = ["*"]
      }

      condition {
        test     = "ForAnyValue:StringEquals"
        variable = "aws:TagKeys"
        values   = statement.value.tag_keys
      }

      dynamic "condition" {
        for_each = length([for s in statement.value.sources : s if can(regex(":role/", s))]) > 0 ? [1] : []

        content {
          test     = "ArnNotEqualsIfExists"
          variable = "aws:PrincipalArn"
          values   = [for s in statement.value.sources : s if can(regex(":role/", s))]
        }
      }

      dynamic "condition" {
        for_each = length([for s in statement.value.sources : s if can(regex(":(saml|oidc)-provider/", s))]) > 0 ? [1] : []

        content {
          test     = "StringNotEqualsIfExists"
          variable = "aws:FederatedProvider"
          values   = [for s in statement.value.sources : s if can(regex(":(saml|oidc)-provider/", s))]
        }
      }
    }
  }

  # A mapped tag must not follow the session into roles it assumes next
  statement {
    sid     = "NonTransitiveMappedTags"
    effect  = "Deny"
    actions = ["sts:TagSession"]

    principals {
      type        = "AWS"
      identifiers = ["*"]
    }

    condition {
      test     = "ForAnyValue:StringEquals"
      variable = "sts:TransitiveTagKeys"
      values   = each.value.tag_keys
    }
  }

  # Eligibility is an IAM tag on the principal set by its owner, never a session tag (FR-007, T078)
  statement {
    sid     = "DenyEligibilitySessionTag"
    effect  = "Deny"
    actions = ["sts:TagSession"]

    principals {
      type        = "AWS"
      identifiers = ["*"]
    }

    condition {
      test     = "ForAnyValue:StringLike"
      variable = "aws:TagKeys"
      values   = ["lakehouse:abac-eligible:*"]
    }
  }
}

# One check per eligible role (users are skipped): the role name is the last path segment of the
# ARN. This is the module's one parse of an input ARN; it is needed because aws_iam_role reads by
# name (dependencies.tf records the scoped lookup as the exception to centralized lookups).
module "abac_eligible_check" {
  source = "../abac-eligible-check"
  for_each = {
    for p, g in local.abac_eligible_guidance : element(split("/", p), length(split("/", p)) - 1) => merge(g, { arn = p })
    # abac_config.eligible_trust_check: a caller's depends_on on the module cycles with the check
    if can(regex("^arn:[^:]+:iam::[0-9]{12}:role/", p)) && local.effective.abac_eligible_trust_check
  }

  tenant              = var.name
  role_name           = each.key
  role_arn            = each.value.arn
  mappings            = each.value.mappings
  trusted_tag_sources = each.value.sources
  eligibility_tag     = anytrue([for k in each.value.mappings : local.abac_mappings[k].method == "native_grant"]) ? local.abac_eligibility_tag : null
}
