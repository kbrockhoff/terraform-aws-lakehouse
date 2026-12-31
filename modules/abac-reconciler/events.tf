# ----
# Triggers (plan Compute, R8)
# ----

# Field paths recorded from CloudTrail in sandbox S5 (sandbox-results.md):
# - glue CreateTable through the Iceberg REST API (Athena): requestParameters.namespace (and prefix);
#   classic Glue API calls: requestParameters.databaseName;
# - s3tables CreateTable / DeleteTable: requestParameters.namespace (and tableBucketARN);
# - lakeformation Add/RemoveLFTagsToResource: requestParameters.resource.{table|tableWithColumns}.databaseName,
#   or resource.database.name.
# The tenant's namespace is its database name in every zone, so matching on it is enough; an event
# for another catalog with the same namespace only triggers an idempotent reconcile.
resource "aws_cloudwatch_event_rule" "catalog_changes" {
  name        = "${var.name}-changes"
  description = "Catalog and LF-tag changes in tenant ${var.tenant}"
  event_pattern = jsonencode({
    source        = ["aws.glue", "aws.lakeformation", "aws.s3tables"]
    "detail-type" = ["AWS API Call via CloudTrail"]
    detail = {
      eventName = ["CreateTable", "UpdateTable", "DeleteTable", "AddLFTagsToResource", "RemoveLFTagsFromResource"]
      "$or" = [
        { requestParameters = { namespace = [var.database_name] } },
        { requestParameters = { databaseName = [var.database_name] } },
        { requestParameters = { resource = { table = { databaseName = [var.database_name] } } } },
        { requestParameters = { resource = { tableWithColumns = { databaseName = [var.database_name] } } } },
        { requestParameters = { resource = { database = { name = [var.database_name] } } } },
      ]
    }
  })
  tags = var.tags
}

resource "aws_cloudwatch_event_rule" "schedule" {
  name                = "${var.name}-schedule"
  description         = "Safety-net reconcile for tenant ${var.tenant}"
  schedule_expression = var.schedule_expression
  tags                = var.tags
}

resource "aws_cloudwatch_event_target" "catalog_changes" {
  rule = aws_cloudwatch_event_rule.catalog_changes.name
  arn  = aws_lambda_function.this.arn
}

resource "aws_cloudwatch_event_target" "schedule" {
  rule  = aws_cloudwatch_event_rule.schedule.name
  arn   = aws_lambda_function.this.arn
  input = jsonencode({ action = "reconcile" })
}

resource "aws_lambda_permission" "catalog_changes" {
  statement_id  = "AllowCatalogChanges"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.this.function_name
  principal     = "events.amazonaws.com"
  source_arn    = aws_cloudwatch_event_rule.catalog_changes.arn
}

resource "aws_lambda_permission" "schedule" {
  statement_id  = "AllowSchedule"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.this.function_name
  principal     = "events.amazonaws.com"
  source_arn    = aws_cloudwatch_event_rule.schedule.arn
}
