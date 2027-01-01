# ----
# Execution role (plan Security, Reconciler IAM)
# ----

locals {
  function_arn = "arn:${var.partition}:lambda:${var.region}:${var.account_id}:function:${var.name}"
  log_group    = "arn:${var.partition}:logs:${var.region}:${var.account_id}:log-group:/aws/lambda/${var.name}"
  glue_arns = concat(
    [
      "arn:${var.partition}:glue:${var.region}:${var.account_id}:catalog",
      "arn:${var.partition}:glue:${var.region}:${var.account_id}:catalog/s3tablescatalog",
    ],
    flatten([
      for z, catalog_id in var.zone_catalog_ids : [
        "arn:${var.partition}:glue:${var.region}:${var.account_id}:catalog/${replace(catalog_id, "${var.account_id}:", "")}",
        "arn:${var.partition}:glue:${var.region}:${var.account_id}:database/${replace(catalog_id, "${var.account_id}:", "")}/${var.database_name}",
        "arn:${var.partition}:glue:${var.region}:${var.account_id}:table/${replace(catalog_id, "${var.account_id}:", "")}/${var.database_name}/*",
      ]
    ]),
  )
}

# The function ARN is built from inputs, because the function depends on this role
data "aws_iam_policy_document" "trust" {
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
      values   = [var.account_id]
    }
    condition {
      test     = "ArnLike"
      variable = "aws:SourceArn"
      values   = [local.function_arn]
    }
  }
}

resource "aws_iam_role" "this" {
  count = var.role_name == "" ? 1 : 0

  name                 = var.name
  description          = "Lake Formation ABAC reconciler for tenant ${var.tenant}"
  assume_role_policy   = data.aws_iam_policy_document.trust.json
  permissions_boundary = var.permissions_boundary_arn != "" ? var.permissions_boundary_arn : null
  tags                 = var.tags
}

data "aws_iam_policy_document" "this" {
  #checkov:skip=CKV_AWS_356:Lake Formation has no resource-level permissions; Lake Formation itself limits the reconciler to its tenant scope (FR-009)
  #checkov:skip=CKV_AWS_111:Lake Formation has no resource-level permissions; Lake Formation itself limits the reconciler to its tenant scope (FR-009)
  statement {
    sid    = "LakeFormationGrants"
    effect = "Allow"
    actions = [
      "lakeformation:GrantPermissions",
      "lakeformation:RevokePermissions",
      "lakeformation:BatchGrantPermissions",
      "lakeformation:BatchRevokePermissions",
      "lakeformation:ListPermissions",
      "lakeformation:GetResourceLFTags",
      # S3 Tables federation vends credentials even for Glue metadata calls (sandbox S6)
      "lakeformation:GetDataAccess",
      # Row filters (plan Compute step 4a)
      "lakeformation:CreateRLSPolicy",
      "lakeformation:UpdateRLSPolicy",
      "lakeformation:DeleteRLSPolicy",
      "lakeformation:GetRLSPolicy",
      "lakeformation:ListRLSPolicies",
      "lakeformation:AttachRLSPolicy",
      "lakeformation:DetachRLSPolicy",
      "lakeformation:ListRLSPolicyAttachments",
    ]
    resources = ["*"]
  }

  statement {
    sid       = "TenantCatalogRead"
    effect    = "Allow"
    actions   = ["glue:GetCatalog", "glue:GetDatabase", "glue:GetTables", "glue:GetTable"]
    resources = local.glue_arns
  }

  statement {
    sid       = "Logs"
    effect    = "Allow"
    actions   = ["logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["${local.log_group}:*"]
  }

  statement {
    sid       = "DeadLetterQueue"
    effect    = "Allow"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.dlq.arn]
  }

  # The log group is encrypted by the Logs service principal, so only SQS needs key use here
  statement {
    sid       = "DeadLetterQueueKey"
    effect    = "Allow"
    actions   = ["kms:GenerateDataKey", "kms:Decrypt"]
    resources = [var.kms_key_arn]
    condition {
      test     = "StringEquals"
      variable = "kms:ViaService"
      values   = ["sqs.${var.region}.amazonaws.com"]
    }
  }
}

# Spec 004 T055: the role became optional (role_name)
moved {
  from = aws_iam_role.this
  to   = aws_iam_role.this[0]
}

locals {
  role_name = var.role_name != "" ? var.role_name : aws_iam_role.this[0].name
  role_arn  = var.role_name != "" ? "arn:${var.partition}:iam::${var.account_id}:role/${var.role_name}" : aws_iam_role.this[0].arn
}

resource "aws_iam_role_policy" "this" {
  name   = "abac-reconciler"
  role   = local.role_name
  policy = data.aws_iam_policy_document.this.json
}
