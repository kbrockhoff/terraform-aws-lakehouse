output "json" {
  description = "The rendered trust policy document."
  value       = data.aws_iam_policy_document.this.json
}

output "length" {
  description = "Length of the rendered trust policy in characters, compared with the IAM trust policy quota."
  value       = length(data.aws_iam_policy_document.this.json)
}
