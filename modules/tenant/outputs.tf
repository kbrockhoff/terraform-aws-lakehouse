output "namespaces" {
  description = "Tenant namespace (Lake Formation database name) per zone."
  value       = { for z, ns in aws_s3tables_namespace.this : z => ns.namespace }
}

output "catalog_ids" {
  description = "Lake Formation catalog ID (<account>:s3tablescatalog/<bucket>) holding the tenant database, per zone."
  value       = local.catalog_id
}

output "table_bucket_arns" {
  description = "Table bucket ARN holding the tenant namespace, per zone: dedicated buckets, or the shared zone buckets."
  value       = local.bucket_arn
}

output "tenant_tag_key" {
  description = "The tenant-owned LF-tag key; its single value is member."
  value       = aws_lakeformation_lf_tag.tenant.key
}

output "metadata_writer_tag_key" {
  description = "LF-tag key stewards set to \"yes\" on the tables metadata writers may alter and drop; null without metadata writers."
  value       = local.metadata_writer_tag_key
}

output "workgroup_name" {
  description = "Name of the tenant Athena workgroup."
  value       = aws_athena_workgroup.this.name
}

output "dml_workgroup_name" {
  description = "Name of the tenant DML workgroup for INSERT, UPDATE, DELETE, and MERGE, or null when dml_workgroup_enabled is off."
  value       = one(aws_athena_workgroup.dml[*].name)
}

output "query_results_location" {
  description = "S3 location of the tenant's query results."
  value       = "s3://${local.results.bucket_name}/${local.results.prefix}"
}

output "kms_key_arn" {
  description = "Key encrypting the tenant's tables and results: the tenant key when designated, otherwise the platform key."
  value       = local.kms_key_arn
}

output "persona_policy_json" {
  description = "Least-privilege IAM policy JSON per persona, keyed <steward|writer|reader>/<key>. Attach to the persona roles; the module does not."
  # Attribute roles (abac/) are attached by the module itself
  value = { for k, d in data.aws_iam_policy_document.persona : k => d.json if !startswith(k, "abac/") }
}

output "monthly_cost_estimate" {
  description = "Estimated idle monthly cost in USD of this tenant's resources."
  value       = module.cost_estimation.monthly_cost_estimate
}

output "compliance_monthly_cost" {
  description = "Portion of the monthly estimate caused by the compliance designation (the tenant key)."
  value       = module.cost_estimation.compliance_monthly_cost
}

output "shares" {
  description = "Cross-account shares, keyed by share name: the consumer account, and per shared zone the catalog ID and database, plus the table label expression. Consumers create resource links to these and grant locally."
  value = {
    for k, s in local.share_grants : k => {
      account_id  = s.account_id
      catalog_ids = { for z in s.zones : z => local.catalog_id[z] }
      databases   = { for z in s.zones : z => aws_s3tables_namespace.this[z].namespace }
      expression  = local.share_expressions[k]
    }
  }

  # Consumers create resource links and re-grant from this output, so it is ready only once the
  # producer grants exist
  depends_on = [aws_lakeformation_permissions.share_database, aws_lakeformation_permissions.share_table, aws_lakeformation_permissions.share_tag_describe]
}

output "attribute_mappings" {
  description = "Access review of the tenant's attribute mappings (spec 004 FR-016), keyed by mapping: source (configured or generated), session tag key, label, tag value translation, zones, eligible principals, method, required session tags, the static dimensions, the attribute role ARN per label value (attribute_role), and the reconciler function ARN (native_grant)."
  value = {
    for k, m in local.abac_mappings : k => {
      source               = m.source
      session_tag_key      = m.session_tag_key
      label                = m.label
      values               = m.values
      zones                = m.zones
      eligible_principals  = m.eligible_principals
      method               = m.method
      access               = m.access
      require_session_tags = m.require_session_tags
      static = {
        sensitivity_values = m.sensitivity_values
        regulations        = sort(tolist(m.regulations))
        domains            = m.domains
      }
      access_roles            = { for rk, r in aws_iam_role.abac : local.abac_role_entries[rk].label_value => r.arn if local.abac_role_entries[rk].mapping == k }
      reconciler_function_arn = m.method == "native_grant" ? one(module.abac_reconciler[*].function_arn) : null
    }
  }
}

output "abac_trust_statements" {
  description = <<-EOT
    Recommended trust-policy statements per eligible principal ARN (FR-013), as a JSON array to append
    to the principal's trust policy Statement list. Each element has the shape of
    verify/docs/persona-trust-statement.json ({"Sid", "Effect", "Principal", "Action", "Condition"}):
    AllowTagSessionFromTrustedSources (only when trusted_tag_sources is set), DenyMappedTagsFromOthers,
    NonTransitiveMappedTags, and DenyEligibilitySessionTag. The module never changes these principals.
  EOT
  value       = { for p, d in data.aws_iam_policy_document.eligible_trust_guidance : p => jsonencode(jsondecode(d.json).Statement) }
}

output "abac_eligibility_tag" {
  description = "IAM tag every native_grant eligible principal must carry (FR-007): its owner sets it on the role or user, never as a session tag."
  value       = local.abac_eligibility_tag
}
