output "monthly_cost_estimate" {
  description = "Estimated idle monthly cost in USD of the platform and its tenants"
  value       = module.main.monthly_cost_estimate
}

output "platform_contract" {
  description = "Platform contract for standalone tenants"
  value       = module.main.platform_contract
}

output "lf_tag_vocabulary" {
  description = "LF-tag keys and values for pipeline labeling"
  value       = module.main.lf_tag_vocabulary
}

output "tenants" {
  description = "Platform-applied tenant outputs"
  value       = module.main.tenants
}

output "required_kms_key_policy_json" {
  description = "Key policy statements the platform key needs"
  value       = module.main.required_kms_key_policy_json
}

output "identity_center_application_arn" {
  description = "ARN of the Identity Center application for the Lake Formation integration; empty when off"
  value       = module.main.identity_center_application_arn
}

output "attribute_mappings" {
  description = "Access review of the attribute mappings (spec 004 FR-016)"
  value       = module.main.attribute_mappings
}

output "abac_trust_statements" {
  description = "Recommended trust-policy statements per eligible principal (spec 004 FR-013)"
  value       = module.main.abac_trust_statements
}
