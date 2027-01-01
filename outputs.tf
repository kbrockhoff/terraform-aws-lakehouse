# ----
# Storage and catalog
# ----

output "zone_table_bucket_arns" {
  description = "ARN of the shared table bucket per zone."
  value       = { for z, b in aws_s3tables_table_bucket.zone : z => b.arn }
}

output "catalog_name" {
  description = "Name of the federated S3 Tables Glue catalog, which every deployment in the account and Region shares. The account-settings owner creates it when missing and never deletes it. Empty when enabled = false."
  value       = var.enabled ? "s3tablescatalog" : ""
}

output "data_access_role_arn" {
  description = "Lake Formation data-access role for S3 Tables. Secondary deployments pass this as catalog_integration_config.data_access_role_arn."
  value       = var.enabled ? local.data_access_role_arn : ""
}

output "account_settings_owner" {
  description = "Whether this deployment owns the account- and Region-wide Lake Formation and Glue Data Catalog settings."
  value       = var.enabled && local.settings_owner
}

output "identity_center_application_arn" {
  description = "ARN of the Identity Center application created by the Lake Formation Identity Center integration (FR-032). Empty when the integration is off or this deployment does not own the account settings."
  value       = var.enabled && local.settings_owner ? module.account_settings[0].identity_center_application_arn : ""
}

output "catalog_encryption_role_arn" {
  description = "ARN of the Glue catalog-encryption role. Empty when this deployment does not own the account settings or uses per_caller mode."
  value       = var.enabled && local.settings_owner ? module.account_settings[0].catalog_encryption_role_arn : ""
}

output "catalog_encryption_mode" {
  description = "Glue Data Catalog encryption mode set by this deployment (SSE-KMS-WITH-SERVICE-ROLE or SSE-KMS). Empty when it does not own the account settings."
  value       = var.enabled && local.settings_owner ? module.account_settings[0].catalog_encryption_mode : ""
}

output "studio_integration_principal_arns" {
  description = "SageMaker Unified Studio integration principals made data-lake admins. Integration principals, not platform deployers (FR-007)."
  value       = var.enabled && var.studio_config.enabled ? var.studio_config.integration_principal_arns : []
}

output "query_results_bucket_arn" {
  description = "ARN of the shared Athena query results bucket."
  value       = var.enabled ? aws_s3_bucket.query_results[0].arn : ""
}

# ----
# Governance
# ----

output "platform_contract" {
  description = "Versioned public interface consumed by modules/tenant, both platform-applied and standalone: identifiers and effective settings only. Adding a field is a minor change; removing or renaming one is a major change. Null when enabled = false."
  value       = local.platform_contract
}

output "lf_tag_vocabulary" {
  description = "LF-tag keys and allowed values for pipeline labeling: sensitivity (ordered least to most sensitive), one yes/no key per regulation, domain, and the tenant key prefix. Null when enabled = false."
  value = var.enabled ? {
    sensitivity = {
      key    = aws_lakeformation_lf_tag.sensitivity[0].key
      values = local.sensitivity_values
      order  = "least to most sensitive"
    }
    regulations = {
      for r, t in aws_lakeformation_lf_tag.regulation : r => {
        key    = t.key
        values = ["no", "yes"]
      }
    }
    domain = {
      key    = aws_lakeformation_lf_tag.domain[0].key
      values = local.domain_values
    }
    zone = {
      key    = aws_lakeformation_lf_tag.zone[0].key
      values = aws_lakeformation_lf_tag.zone[0].values
      note   = "set by the platform on tenant databases; pipelines must not relabel it"
    }
    tenant_key_prefix = "${local.name_prefix}-tenant-"
  } : null
}

output "tenants" {
  description = "Outputs of each platform-applied tenant, keyed by tenant name."
  value = {
    for name, t in module.tenant : name => {
      namespaces              = t.namespaces
      catalog_ids             = t.catalog_ids
      table_bucket_arns       = t.table_bucket_arns
      tenant_tag_key          = t.tenant_tag_key
      metadata_writer_tag_key = t.metadata_writer_tag_key
      workgroup_name          = t.workgroup_name
      dml_workgroup_name      = t.dml_workgroup_name
      query_results_location  = t.query_results_location
      kms_key_arn             = t.kms_key_arn
      persona_policy_json     = t.persona_policy_json
      monthly_cost_estimate   = t.monthly_cost_estimate
      compliance_monthly_cost = t.compliance_monthly_cost
      shares                  = t.shares
    }
  }

  # Consumers act on shares only once the platform tag grants exist too (FR-024)
  depends_on = [aws_lakeformation_permissions.consumer_tag_describe]
}

# ----
# Attribute-based access (spec 004)
# ----

output "attribute_mappings" {
  description = "Access review of each platform-applied tenant's attribute mappings (FR-016), keyed by tenant, then mapping. Empty when enabled = false."
  value       = { for t, m in module.tenant : t => m.attribute_mappings }
}

output "abac_trust_statements" {
  description = "Recommended trust-policy statements per eligible principal ARN (FR-013), keyed by tenant: a JSON array to append to the principal's trust policy. Empty when enabled = false."
  value       = { for t, m in module.tenant : t => m.abac_trust_statements }
}

output "abac_eligibility_tags" {
  description = "IAM tag ({ key, value }) each tenant's native_grant eligible principals must carry (FR-007), keyed by tenant. Empty when enabled = false."
  value       = { for t, m in module.tenant : t => m.abac_eligibility_tag }
}

output "abac_reconciler_role_arns" {
  description = "Reconciler roles the deployment adds to Lake Formation read-only admins. Where another deployment owns the account settings, add these to its governance_config.read_only_admin_principal_arns."
  value       = var.enabled ? local.abac_reconciler_role_arns : []
}

# ----
# Encryption
# ----

output "kms_key_id" {
  description = "ID of the KMS key used for encryption"
  value       = var.enabled && var.encryption_config.create_kms_key ? aws_kms_key.main[0].key_id : ""
}

output "kms_key_arn" {
  description = "ARN of the platform KMS key"
  value       = local.kms_key_arn
}

output "kms_alias_name" {
  description = "Name of the KMS key alias"
  value       = var.enabled && var.encryption_config.create_kms_key ? aws_kms_alias.main[0].name : ""
}

output "required_kms_key_policy_json" {
  description = "Key policy statements the platform key needs (S3 Tables maintenance, Lake Formation data access, Athena results). Covers the platform key only; the catalog key has its own (required_catalog_kms_key_policy_json). Merge them into a consumer-supplied key's policy. Empty when enabled = false."
  value       = var.enabled ? data.aws_iam_policy_document.required_kms_statements[0].json : ""
}

output "catalog_kms_key_arn" {
  description = "ARN of the dedicated Glue Data Catalog metadata key, created by this deployment or supplied. Empty when this deployment does not own the account settings."
  value       = var.enabled && local.settings_owner ? module.account_settings[0].catalog_kms_key_arn : ""

  # A supplied catalog key must not be a designated tenant's key (FR-009). The platform key is
  # checked inside modules/account-settings.
  precondition {
    condition     = !(var.enabled && local.settings_owner && local.supplied_catalog_kms_key_arn != "") || !contains([for t in values(module.tenant) : t.kms_key_arn], local.supplied_catalog_kms_key_arn)
    error_message = "account_settings_config.catalog_encryption.kms_key_arn is a tenant key. The catalog needs a dedicated key."
  }
}

output "required_catalog_kms_key_policy_json" {
  description = "Key policy statements a consumer-supplied catalog key needs (Glue grant creation, plus the catalog-encryption role or per-caller key users, plus deletion protection). Account-root access is the key owner's own responsibility. Empty when this deployment does not own the account settings."
  value       = var.enabled && local.settings_owner ? module.account_settings[0].required_catalog_kms_key_policy_json : ""
}

# ----
# Monitoring
# ----

output "alarm_sns_topic_arn" {
  description = "ARN of the SNS topic used for alarm notifications"
  value       = local.alarm_sns_topic_arn
}

output "alarm_sns_topic_name" {
  description = "Name of the SNS topic used for alarm notifications"
  value       = var.enabled && local.effective_config.alarms_enabled && var.alarms_config.create_sns_topic ? aws_sns_topic.alarms[0].name : ""
}

# ----
# Pricing
# ----

output "monthly_cost_estimate" {
  description = "Estimated idle monthly cost in USD of the platform plus every platform-applied tenant. Standalone tenants report their own estimate."
  value       = local.total_monthly_cost_estimate
}

output "cost_breakdown" {
  description = "Breakdown of the platform's own monthly cost by service; tenant estimates are in the tenants output"
  value       = module.pricing.cost_breakdown
}

output "usage_rates" {
  description = "Usage-based list prices in USD (S3 Tables storage and maintenance, Athena per TB scanned, S3 Standard storage) for estimating data-dependent costs"
  value       = module.pricing.usage_rates
}
