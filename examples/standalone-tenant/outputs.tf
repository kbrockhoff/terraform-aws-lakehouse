output "monthly_cost_estimate" {
  description = "Estimated idle monthly cost in USD of this tenant"
  value       = module.tenant.monthly_cost_estimate
}

output "namespaces" {
  description = "Tenant namespace per zone"
  value       = module.tenant.namespaces
}

output "workgroup_name" {
  description = "Tenant Athena workgroup"
  value       = module.tenant.workgroup_name
}

output "attribute_mappings" {
  description = "Access review of the attribute mappings (spec 004 FR-016)"
  value       = module.tenant.attribute_mappings
}

output "abac_trust_statements" {
  description = "Recommended trust-policy statements per eligible principal (spec 004 FR-013)"
  value       = module.tenant.abac_trust_statements
}
