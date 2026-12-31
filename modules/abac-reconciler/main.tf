# ----
# ABAC reconciler function (spec 004, native_grant method; plan Compute)
# ----

data "archive_file" "this" {
  type        = "zip"
  output_path = "${path.root}/.terraform/tmp/${var.name}.zip"

  source {
    filename = "reconciler.py"
    content  = file("${path.module}/src/reconciler.py")
  }

  source {
    filename = "desired.json"
    content  = jsonencode(var.desired_state)
  }
}

resource "aws_lambda_function" "this" {
  #checkov:skip=CKV_AWS_173:Environment variables hold no secrets (tenant name, account ID, file name); a customer key would need Lambda key grants for no gain (plan Compute, analysis S2)
  #checkov:skip=CKV_AWS_117:The function calls only AWS APIs and needs no VPC
  #checkov:skip=CKV_AWS_272:Code is packaged and applied by Terraform from the module source; code signing adds no control here
  #checkov:skip=CKV_AWS_50:X-Ray tracing is off by design (plan Compute)
  function_name                  = var.name
  description                    = "Lake Formation ABAC reconciler for tenant ${var.tenant}"
  role                           = aws_iam_role.this.arn
  runtime                        = "python3.13"
  architectures                  = ["arm64"]
  handler                        = "reconciler.handler"
  memory_size                    = 256
  timeout                        = 300
  reserved_concurrent_executions = 1
  filename                       = data.archive_file.this.output_path
  source_code_hash               = data.archive_file.this.output_base64sha256

  environment {
    variables = {
      TENANT      = var.tenant
      ACCOUNT_ID  = var.account_id
      CONFIG_PATH = "desired.json"
    }
  }

  logging_config {
    log_format = "Text"
    log_group  = aws_cloudwatch_log_group.this.name
  }

  dead_letter_config {
    target_arn = aws_sqs_queue.dlq.arn
  }

  tags = var.tags

  depends_on = [aws_iam_role_policy.this, aws_cloudwatch_log_group.this]
}

resource "aws_lambda_function_event_invoke_config" "this" {
  function_name          = aws_lambda_function.this.function_name
  maximum_retry_attempts = 2

  destination_config {
    on_failure {
      destination = aws_sqs_queue.dlq.arn
    }
  }
}

# Runs on every apply whose config changes the package hash or the scope grants. With
# lifecycle_scope = "CRUD", destroy invokes the function once more with tf.action = "delete",
# which the handler maps to revoke_all, before the function and its scope grants are removed.
resource "aws_lambda_invocation" "reconcile" {
  function_name   = aws_lambda_function.this.function_name
  lifecycle_scope = "CRUD"
  terraform_key   = "tf"
  input = jsonencode({
    action       = "reconcile"
    hash         = data.archive_file.this.output_base64sha256
    grants_ready = var.grants_ready
  })

  depends_on = [aws_iam_role_policy.this, aws_cloudwatch_log_group.this]
}
