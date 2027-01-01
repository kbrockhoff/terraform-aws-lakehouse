# ----
# Attribute-based access from session tags (spec 004, FR-017)
# ----

# Tenant alpha's attribute mappings go through the module itself (platform.tf), so the harness
# exercises the shipped attribute roles, reconciler, and trust guidance rather than a copy. The
# fixture adds the identities around them:
#
#   - abac_idp   the trusted tag source. The runner assumes it, and it assumes the eligible roles
#                with session tags, as a federation provider would.
#   - abac_ar    eligible for the attribute_role mappings (dept_ar, dept_describe).
#   - abac_ng    eligible for the native_grant mappings (dept_ng, emp_rows); it carries the
#                eligibility IAM tag (FR-007).
#   - abac_other not eligible: same tags, no eligibility, so it must gain nothing.
#
# The mappings exist only at stage 2. An attribute role's trust policy names the eligible roles,
# and IAM rejects a principal that does not exist yet, so the eligible roles are created at
# stage 1 and the mappings follow once they exist.

locals {
  abac_tenant  = "alpha"
  abac_enabled = var.stage == 2

  abac_role_name = {
    abac_idp   = "${local.prefix}-abac-idp-sim"
    abac_ar    = "${local.prefix}-abac-eligible-ar"
    abac_ng    = "${local.prefix}-abac-eligible-ng"
    abac_other = "${local.prefix}-abac-other"
  }

  # ARNs from names only: the module's mappings name these principals and the eligible roles take
  # the module's trust guidance, so a reference to the role resources here would be a cycle
  abac_role_arn = { for k, n in local.abac_role_name : k => "arn:${local.partition}:iam::${local.account_id}:role/${n}" }

  abac_eligible = ["abac_ar", "abac_ng"]

  abac_department  = { Finance = ["finance"], FinOps = ["finance", "operations"] }
  abac_sensitivity = ["public", "internal", "confidential"]

  # A for expression, not a conditional: the mappings differ in shape, so a conditional against {}
  # has no single result type
  abac_mappings = { for k, m in local.abac_mapping_defs : k => m if local.abac_enabled }

  abac_mapping_defs = {
    # Cases 1-9 for the attribute_role method
    dept_ar = {
      session_tag_key     = "Department"
      label               = "domain"
      values              = local.abac_department
      zones               = ["curated"]
      eligible_principals = [local.abac_role_arn["abac_ar"]]
      method              = "attribute_role"
      sensitivity_values  = local.abac_sensitivity
      trusted_tag_sources = [local.abac_role_arn["abac_idp"]]
    }
    # Cases 1-9 for the native_grant method, with a required session tag (T072)
    dept_ng = {
      session_tag_key      = "Department"
      label                = "domain"
      values               = local.abac_department
      zones                = ["curated"]
      eligible_principals  = [local.abac_role_arn["abac_ng"]]
      method               = "native_grant"
      sensitivity_values   = local.abac_sensitivity
      trusted_tag_sources  = [local.abac_role_arn["abac_idp"]]
      require_session_tags = { Employment = ["Employee"] }
    }
    # Row filter from a session tag (T079). The raw zone keeps it apart from dept_ng, because Lake
    # Formation unions grants and an unfiltered grant on the same tables would bypass the filter.
    emp_rows = {
      session_tag_key     = "Department"
      label               = "domain"
      values              = { Finance = ["finance"] }
      zones               = ["raw"]
      eligible_principals = [local.abac_role_arn["abac_ng"]]
      method              = "native_grant"
      sensitivity_values  = local.abac_sensitivity
      trusted_tag_sources = [local.abac_role_arn["abac_idp"]]
      row_filter = {
        expression = "employee_id = $${context.iam.EmployeeId}"
        columns    = { employee_id = "string" }
      }
    }
    # Describe-only access (T079): attribute_role, because a conditioned DESCRIBE on a named table
    # is rejected (sandbox S3)
    dept_describe = {
      session_tag_key     = "Department"
      label               = "domain"
      values              = { Finance = ["finance"] }
      zones               = ["raw"]
      eligible_principals = [local.abac_role_arn["abac_ar"]]
      method              = "attribute_role"
      access              = "describe"
      sensitivity_values  = local.abac_sensitivity
      trusted_tag_sources = [local.abac_role_arn["abac_idp"]]
    }
  }

  # ABAC tables, created by lfverify seed only where abac_placements puts them. fin_orders holds a
  # column above the mappings' sensitivity limit (ssn) and one under a regulation no mapping
  # designates (gdpr_note); emp_hours carries the row-filter column and team_notes lacks it.
  abac_tables = {
    fin_orders = {
      columns = [
        { name = "order_id", type = "bigint" },
        { name = "region", type = "string" },
        { name = "amount", type = "decimal(12,2)" },
        { name = "ssn", type = "string" },
        { name = "gdpr_note", type = "string" },
      ]
      partition_column  = null
      restricted_column = "ssn"
      regulated_column  = "gdpr_note"
      map_column        = null
      rows              = 20
      domain            = "finance"
    }
    ops_metrics = {
      columns = [
        { name = "metric_id", type = "bigint" },
        { name = "metric", type = "string" },
        { name = "value", type = "double" },
      ]
      partition_column  = null
      restricted_column = null
      regulated_column  = null
      map_column        = null
      rows              = 10
      domain            = "operations"
    }
    mkt_leads = {
      columns = [
        { name = "lead_id", type = "bigint" },
        { name = "source", type = "string" },
      ]
      partition_column  = null
      restricted_column = null
      regulated_column  = null
      map_column        = null
      rows              = 10
      domain            = "marketing"
    }
    emp_hours = {
      columns = [
        { name = "employee_id", type = "string" },
        { name = "hours", type = "int" },
      ]
      partition_column  = null
      restricted_column = null
      regulated_column  = null
      map_column        = null
      rows              = 6
      domain            = "finance"
    }
    team_notes = {
      columns = [
        { name = "note_id", type = "bigint" },
        { name = "note", type = "string" },
      ]
      partition_column  = null
      restricted_column = null
      regulated_column  = null
      map_column        = null
      rows              = 4
      domain            = "finance"
    }
  }

  # Label namespace => ABAC tables seeded there. beta/fin_orders is the isolation target (FR-009).
  abac_placements = {
    "alpha/curated" = ["fin_orders", "ops_metrics", "mkt_leads"]
    "alpha/raw"     = ["emp_hours", "team_notes"]
    "beta/curated"  = ["fin_orders"]
  }

  abac_labeled = var.stage == 2 ? merge([
    for ns, tables in local.abac_placements : {
      for t in tables : "${ns}/${t}" => merge(local.abac_tables[t], {
        table     = t
        namespace = local.label_namespaces[ns]
      })
    }
  ]...) : {}

  domain_tag_key = module.lakehouse.lf_tag_vocabulary.domain.key
}

# ----
# Identities
# ----

# The tag source reuses persona_trust (personas.tf): only the runner may assume it, with a
# run-scoped session name.
data "aws_iam_policy_document" "abac_eligible_base" {
  for_each = toset(local.abac_eligible)

  # Account root plus an exact principal list: IAM refuses a role that names itself as principal
  # before it exists. The eligible role itself and abac_other may assume it and tag the session,
  # so it is the module's trust guidance below, not a missing allow, that must deny their mapped
  # tags (FR-013).
  statement {
    sid     = "TagSourcesAndAttackers"
    effect  = "Allow"
    actions = ["sts:AssumeRole", "sts:TagSession", "sts:SetSourceIdentity"]

    principals {
      type        = "AWS"
      identifiers = ["arn:${local.partition}:iam::${local.account_id}:root"]
    }

    condition {
      test     = "ArnEquals"
      variable = "aws:PrincipalArn"
      values   = [local.abac_role_arn["abac_idp"], local.abac_role_arn["abac_other"], local.abac_role_arn[each.key]]
    }

    condition {
      test     = "StringLike"
      variable = "sts:RoleSessionName"
      values   = ["lfverify-${var.run_id}-*"]
    }
  }
}

data "aws_iam_policy_document" "abac_other_trust" {
  # sts:TagSession carries no sts:RoleSessionName, so it gets its own statement without the session
  # name condition (T055 run e834cf)
  statement {
    sid     = "TagSession"
    effect  = "Allow"
    actions = ["sts:TagSession"]

    principals {
      type        = "AWS"
      identifiers = ["arn:${local.partition}:iam::${local.account_id}:root"]
    }

    condition {
      test     = "ArnEquals"
      variable = "aws:PrincipalArn"
      values   = [local.abac_role_arn["abac_idp"]]
    }
  }

  statement {
    sid     = "TagSource"
    effect  = "Allow"
    actions = ["sts:AssumeRole"]

    principals {
      type        = "AWS"
      identifiers = ["arn:${local.partition}:iam::${local.account_id}:root"]
    }

    condition {
      test     = "ArnEquals"
      variable = "aws:PrincipalArn"
      values   = [local.abac_role_arn["abac_idp"]]
    }

    condition {
      test     = "StringLike"
      variable = "sts:RoleSessionName"
      values   = ["lfverify-${var.run_id}-*"]
    }
  }
}

locals {
  # An eligible role's trust is the fixture's allow plus, once the mappings exist, the module's
  # recommended statements for it (abac_trust_statements), exactly as an operator appends them
  abac_trust = merge(
    { abac_idp = data.aws_iam_policy_document.persona_trust.json },
    { abac_other = data.aws_iam_policy_document.abac_other_trust.json },
    { for k in local.abac_eligible : k => jsonencode({
      Version = "2012-10-17"
      Statement = concat(
        jsondecode(data.aws_iam_policy_document.abac_eligible_base[k].json).Statement,
        # A list of the one JSON array, not a conditional on decoded statements, whose shapes differ
        flatten([for j in(local.abac_enabled ? [module.lakehouse.abac_trust_statements[local.abac_tenant][local.abac_role_arn[k]]] : []) : jsondecode(j)]),
      )
    }) },
  )
}

resource "aws_iam_role" "abac_persona" {
  for_each = local.abac_role_name

  name                 = each.value
  description          = "lfverify ABAC persona ${each.key} for run ${var.run_id}"
  assume_role_policy   = local.abac_trust[each.key]
  max_session_duration = 3600

  # The eligibility tag is the owner's statement that the role may use native grants (FR-007)
  tags = each.key == "abac_ng" ? { "lakehouse:abac-eligible:${local.abac_tenant}" = "true" } : {}
}

# The tag source assumes the eligible roles and abac_other, setting session tags
data "aws_iam_policy_document" "abac_idp" {
  statement {
    sid       = "AssumeWithTags"
    effect    = "Allow"
    actions   = ["sts:AssumeRole", "sts:TagSession"]
    resources = [for k in ["abac_ar", "abac_ng", "abac_other"] : local.abac_role_arn[k]]
  }
}

# Each eligible role and abac_other may try every attribute role and every eligible role,
# including itself, so the trust policies alone decide those attempts (cases 7 and 9)
data "aws_iam_policy_document" "abac_chain" {
  statement {
    sid     = "TryRoles"
    effect  = "Allow"
    actions = ["sts:AssumeRole", "sts:TagSession", "sts:SetSourceIdentity"]
    resources = concat(
      ["arn:${local.partition}:iam::${local.account_id}:role/lakehouse/abac/${local.prefix}-*"],
      [for k in local.abac_eligible : local.abac_role_arn[k]],
    )
  }
}

resource "aws_iam_role_policy" "abac_idp" {
  name   = "tag-source"
  role   = aws_iam_role.abac_persona["abac_idp"].id
  policy = data.aws_iam_policy_document.abac_idp.json
}

resource "aws_iam_role_policy" "abac_chain" {
  for_each = toset(["abac_ar", "abac_ng", "abac_other"])

  name   = "try-roles"
  role   = aws_iam_role.abac_persona[each.key].id
  policy = data.aws_iam_policy_document.abac_chain.json
}

# Query reachability for the roles that read directly: abac_ng (native grants) and abac_other
# (which must gain nothing). The documents are the tenants' reader documents, so Lake Formation
# alone decides what they see. beta's document lets the isolation case reach Lake Formation.
resource "aws_iam_role_policy" "abac_reader" {
  for_each = {
    "abac_ng/alpha"    = { persona = "abac_ng", tenant = "alpha", doc = "reader/reader_single" }
    "abac_ng/beta"     = { persona = "abac_ng", tenant = "beta", doc = "reader/reader_multi" }
    "abac_other/alpha" = { persona = "abac_other", tenant = "alpha", doc = "reader/reader_single" }
  }

  name   = "tenant-${each.value.tenant}"
  role   = aws_iam_role.abac_persona[each.value.persona].id
  policy = module.lakehouse.tenants[each.value.tenant].persona_policy_json[each.value.doc]
}

# ----
# ABAC table labels (stage 2, after lfverify seed creates the tables)
# ----

# Like orders: the table rolls up to its most sensitive column, its other columns are internal,
# and the domain label is what the mappings select on

resource "aws_lakeformation_resource_lf_tag" "abac_table_sensitivity" {
  for_each = local.abac_labeled

  table {
    catalog_id    = each.value.namespace.catalog_id
    database_name = each.value.namespace.database
    name          = each.value.table
  }

  lf_tag {
    key   = local.sensitivity_tag_key
    value = each.value.restricted_column != null ? "restricted" : "internal"
  }

  # The runner becomes a data-lake admin inside the module; nothing here may run before that
  depends_on = [module.lakehouse]
}

resource "aws_lakeformation_resource_lf_tag" "abac_table_domain" {
  for_each = local.abac_labeled

  table {
    catalog_id    = each.value.namespace.catalog_id
    database_name = each.value.namespace.database
    name          = each.value.table
  }

  lf_tag {
    key   = local.domain_tag_key
    value = each.value.domain
  }

  depends_on = [module.lakehouse, aws_lakeformation_resource_lf_tag.abac_table_sensitivity]
}

resource "aws_lakeformation_resource_lf_tag" "abac_internal_columns" {
  for_each = { for k, v in local.abac_labeled : k => v if v.restricted_column != null }

  table_with_columns {
    catalog_id    = each.value.namespace.catalog_id
    database_name = each.value.namespace.database
    name          = each.value.table
    column_names  = [for c in each.value.columns : c.name if c.name != each.value.restricted_column]
  }

  lf_tag {
    key   = local.sensitivity_tag_key
    value = "internal"
  }

  depends_on = [module.lakehouse, aws_lakeformation_resource_lf_tag.abac_table_domain]
}

resource "aws_lakeformation_resource_lf_tag" "abac_restricted_columns" {
  for_each = { for k, v in local.abac_labeled : k => v if v.restricted_column != null }

  table_with_columns {
    catalog_id    = each.value.namespace.catalog_id
    database_name = each.value.namespace.database
    name          = each.value.table
    column_names  = [each.value.restricted_column]
  }

  lf_tag {
    key   = local.sensitivity_tag_key
    value = "restricted"
  }

  depends_on = [module.lakehouse, aws_lakeformation_resource_lf_tag.abac_internal_columns]
}

# Regulated, and no mapping designates the regulation, so no attribute reaches it
resource "aws_lakeformation_resource_lf_tag" "abac_regulated_columns" {
  for_each = { for k, v in local.abac_labeled : k => v if v.regulated_column != null }

  table_with_columns {
    catalog_id    = each.value.namespace.catalog_id
    database_name = each.value.namespace.database
    name          = each.value.table
    column_names  = [each.value.regulated_column]
  }

  lf_tag {
    key   = module.lakehouse.lf_tag_vocabulary.regulations["gdpr"].key
    value = "yes"
  }

  depends_on = [module.lakehouse, aws_lakeformation_resource_lf_tag.abac_restricted_columns]
}
