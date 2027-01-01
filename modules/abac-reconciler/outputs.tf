output "function_arn" {
  description = "Reconciler function ARN."
  value       = aws_lambda_function.this.arn
}

output "role_arn" {
  description = "Reconciler execution role ARN. Add it to governance_config.read_only_admin_principal_arns so the reconciler can list its own grants (sandbox S6)."
  value       = local.role_arn
}

output "trust_policy_json" {
  description = "Trust policy of the execution role, for a caller that creates the role itself (role_name)."
  value       = data.aws_iam_policy_document.trust.json
}

output "log_group_name" {
  description = "Reconciler log group."
  value       = aws_cloudwatch_log_group.this.name
}

output "dlq_arn" {
  description = "Reconciler dead-letter queue ARN."
  value       = aws_sqs_queue.dlq.arn
}
