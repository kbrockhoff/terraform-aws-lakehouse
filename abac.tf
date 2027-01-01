# ----
# ABAC reconciler execution roles (spec 004)
# ----

# The native_grant reconciler lists its own grants, which Lake Formation shows a non-admin grantor
# only as a read-only admin (sandbox S6). The account settings must therefore name its role, and
# Lake Formation rejects a principal that does not exist yet (sandbox run 6cc59a). The tenant
# module cannot create the role first: everything in it waits for the platform contract, which
# waits for the settings. So the root creates the role, the settings list it, and the tenant's
# reconciler attaches its policy to it. Standalone tenants create their own.

data "aws_iam_policy_document" "abac_reconciler_trust" {
  for_each = var.enabled ? toset(local.abac_reconciler_tenants) : toset([])

  statement {
    effect  = "Allow"
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }

    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [local.account_id]
    }

    # The function, which the tenant creates later, has the role's name
    condition {
      test     = "ArnLike"
      variable = "aws:SourceArn"
      values   = ["arn:${local.partition}:lambda:${local.region}:${local.account_id}:function:${local.name_prefix}-${each.key}-abac-reconciler"]
    }
  }
}

resource "aws_iam_role" "abac_reconciler" {
  for_each = data.aws_iam_policy_document.abac_reconciler_trust

  name                 = "${local.name_prefix}-${each.key}-abac-reconciler"
  description          = "Lake Formation ABAC reconciler for tenant ${each.key}"
  assume_role_policy   = each.value.json
  permissions_boundary = var.account_settings_config.permissions_boundary_arn != "" ? var.account_settings_config.permissions_boundary_arn : null
  tags                 = local.common_tags
}

# Lake Formation rejects a principal IAM has not propagated yet
resource "time_sleep" "abac_reconciler_role" {
  for_each = aws_iam_role.abac_reconciler

  create_duration = "15s"
  triggers = {
    role_arn = each.value.arn
  }
}
