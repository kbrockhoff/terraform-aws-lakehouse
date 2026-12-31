# ----
# Attribute-role trust policy (spec 004 FR-005, FR-012; plan Security, R6)
# ----

# Pure data: the tenant module and the verification fixture both render the trust from here, so
# the harness tests the shipped document, not a copy (FR-017).
data "aws_iam_policy_document" "this" {
  # Eligible sessions whose mapped tag translates to this role's label value, and whose required
  # tags all match. IAM ANDs condition blocks.
  statement {
    sid     = "AllowEligibleWithMappedTag"
    effect  = "Allow"
    actions = ["sts:AssumeRole", "sts:SetSourceIdentity"]
    principals {
      type        = "AWS"
      identifiers = var.eligible_principals
    }
    condition {
      test     = "StringEquals"
      variable = "aws:PrincipalTag/${var.tag_key}"
      values   = var.tag_values
    }
    dynamic "condition" {
      for_each = var.required_tags
      content {
        test     = "StringEquals"
        variable = "aws:PrincipalTag/${condition.key}"
        values   = condition.value
      }
    }
    dynamic "condition" {
      for_each = length(var.federated_providers) > 0 ? [1] : []
      content {
        test     = "StringEquals"
        variable = "aws:FederatedProvider"
        values   = var.federated_providers
      }
    }
  }

  # No session may bring, override, or pass through a mapped key. A transitive mapped tag makes
  # the chained call a TagSession, so this also denies it (sandbox S7, case C).
  statement {
    sid     = "DenyMappedSessionTags"
    effect  = "Deny"
    actions = ["sts:TagSession"]
    principals {
      type        = "AWS"
      identifiers = var.eligible_principals
    }
    condition {
      test     = "ForAnyValue:StringEquals"
      variable = "aws:TagKeys"
      values   = distinct(concat(var.mapped_tag_keys, [var.tag_key], keys(var.required_tags)))
    }
  }

  # Defense in depth: one Null deny per key, because conditions in one statement are ANDed
  dynamic "statement" {
    for_each = merge({ (var.tag_key) = "DenyWithoutMappedTag" }, { for k in keys(var.required_tags) : k => "DenyWithoutRequiredTag${substr(md5(k), 0, 8)}" })
    content {
      sid     = statement.value
      effect  = "Deny"
      actions = ["sts:AssumeRole"]
      principals {
        type        = "AWS"
        identifiers = var.eligible_principals
      }
      condition {
        test     = "Null"
        variable = "aws:PrincipalTag/${statement.key}"
        values   = ["true"]
      }
    }
  }
}
