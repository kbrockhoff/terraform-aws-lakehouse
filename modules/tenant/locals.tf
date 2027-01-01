locals {
  name_prefix = var.platform.name_prefix
  account_id  = var.platform.account_id
  partition   = var.platform.partition
  region      = var.platform.region
  effective   = var.platform.effective

  zones      = toset(coalesce(var.tenant.zones, keys(var.platform.zones)))
  designated = length(var.tenant.compliance_frameworks) > 0
  dedicated  = var.tenant.dedicated_storage || local.designated
  domain     = coalesce(var.tenant.domain, var.platform.lf_tags.domain.values[0])

  tenant_tag_key = "${var.platform.lf_tags.tenant_key_prefix}${var.name}"

  # Storage per zone: dedicated buckets, or the tenant namespace in the shared zone bucket
  dedicated_bucket_names = local.dedicated ? { for z in local.zones : z => "${local.name_prefix}-${z}-${var.name}" } : {}
  bucket_name = {
    for z in local.zones : z => local.dedicated ? local.dedicated_bucket_names[z] : var.platform.zones[z].bucket_name
  }
  bucket_arn = {
    for z in local.zones : z => local.dedicated ? aws_s3tables_table_bucket.dedicated[z].arn : var.platform.zones[z].bucket_arn
  }
  catalog_id = {
    for z in local.zones : z => "${local.account_id}:s3tablescatalog/${local.bucket_name[z]}"
  }

  kms_key_arn = local.designated ? aws_kms_key.this[0].arn : var.platform.kms_key_arn

  # A designated tenant's own Athena results bucket; its key policy limits results key use to it
  results_bucket_name = "${local.name_prefix}-${var.name}-athena-results-${local.account_id}"

  # The tenant key's administrators are the platform's, so platform operators keep control of it
  # whichever pipeline applies the tenant (aws_kms_key.this checks the applying role is listed)
  key_administrator_arns = var.platform.key_administrator_arns

  results = local.designated ? {
    bucket_arn  = aws_s3_bucket.results[0].arn
    bucket_name = aws_s3_bucket.results[0].bucket
    prefix      = ""
    } : {
    bucket_arn  = var.platform.query_results.bucket_arn
    bucket_name = var.platform.query_results.bucket_name
    prefix      = "${var.name}/"
  }

  # A reader with a row filter must not also hold the tag-based table grant on the filtered
  # table: Lake Formation unions a principal's grants, so the all-rows tag grant would prevail
  # over the filter (awslkhs-fysh). Expressions cannot exclude, so each such reader gets a
  # tenant-owned key: databases carry "no" (inherited by every table), filtered tables carry
  # "yes", and the reader's table grant requires "no".
  row_filter_tag_key = {
    for r in distinct([for f in values(var.tenant.row_filters) : f.reader]) : r => "${local.tenant_tag_key}-rf-${r}"
  }
  # Fields come from each filter, not from parsing the key: reader keys may contain "/"
  row_filtered_tables = {
    for k, fs in {
      for f in values(var.tenant.row_filters) : "${f.reader}/${f.zone}/${f.table}" => { reader = f.reader, zone = f.zone, table = f.table }...
    } : k => fs[0]
  }
  # Grants are unioned per principal, so every reader entry of a principal carries the exclusion
  # keys of all row-filtered entries of that principal
  # Attribute roles are never row-filter readers, and no eligible principal is row-filtered
  # (variables.tf rule 14), so their entries carry no exclusion keys
  reader_row_filter_keys = merge(
    {
      for k, r in var.tenant.readers : k => [
        for fr, key in local.row_filter_tag_key : key if var.tenant.readers[fr].principal_arn == r.principal_arn
      ]
    },
    { for k in keys(local.abac_role_entries) : "abac/${k}" => [] },
  )

  # Database labels: the tenant's most restrictive values, so unlabeled tables fail closed
  database_labels = merge(
    { (local.tenant_tag_key) = "member" },
    { for r, key in local.row_filter_tag_key : key => "no" },
    { (var.platform.lf_tags.sensitivity.key) = var.tenant.sensitivity },
    { for r, key in var.platform.lf_tags.regulations : key => contains(var.tenant.regulations, r) ? "yes" : "no" },
    { (var.platform.lf_tags.domain.key) = local.domain },
  )

  # L(T): the label values writers and stewards may associate within this tenant
  sensitivity_rank = index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity)
  label_scope = merge(
    { (var.platform.lf_tags.sensitivity.key) = slice(var.platform.lf_tags.sensitivity.values, 0, local.sensitivity_rank + 1) },
    { for r, key in var.platform.lf_tags.regulations : key => contains(var.tenant.regulations, r) ? ["no", "yes"] : ["no"] },
    { (var.platform.lf_tags.domain.key) = var.platform.lf_tags.domain.values },
  )
  # Stewards also decide which tables metadata writers may alter (writers may not)
  steward_label_scope = merge(
    local.label_scope,
    local.metadata_writer_tag_key == null ? {} : { (local.metadata_writer_tag_key) = ["yes"] },
  )

  # Persona grants: one account-level grant per persona, limited to its zones by the zone tag
  # (Lake Formation rejects LF-tag policy grants scoped to a bucket catalog)
  steward_grants = {
    for arn in var.tenant.stewards : arn => {
      principal_arn = arn
      zones         = sort(tolist(local.zones))
    }
  }
  writer_grants = {
    for k, w in var.tenant.writers : k => {
      principal_arn = w.principal_arn
      zones         = sort(coalesce(w.zones, tolist(local.zones)))
    }
  }
  static_reader_grants = {
    for k, r in var.tenant.readers : k => {
      principal_arn      = r.principal_arn
      zones              = sort(coalesce(r.zones, tolist(local.zones)))
      sensitivity_values = r.sensitivity_values
      regulations        = r.regulations
      domains            = r.domains
      describe_only      = false
    }
  }
  # Attribute roles reuse the reader grant resources under "abac/" keys, which come from config,
  # so for_each stays known at plan. With no mappings the static reader addresses are unchanged.
  # access = "describe" mappings get DESCRIBE only on tables (T077).
  reader_grants = merge(local.static_reader_grants, {
    for k, e in local.abac_role_entries : "abac/${k}" => {
      principal_arn      = aws_iam_role.abac[k].arn
      zones              = e.zones
      sensitivity_values = e.sensitivity_values
      regulations        = e.regulations
      domains            = e.domains
      describe_only      = e.access == "describe"
    }
  })
  row_filters = var.tenant.row_filters

  # Metadata personas (FR-012): schema access without data. Metadata writers alter and drop only
  # tables that stewards tag with the tenant's metadata-writer key; tables they create are theirs
  # through Lake Formation's creator permissions.
  metadata_reader_grants = {
    for k, m in var.tenant.metadata_readers : k => {
      principal_arn = m.principal_arn
      zones         = sort(coalesce(m.zones, tolist(local.zones)))
    }
  }
  metadata_writer_grants = {
    for k, m in var.tenant.metadata_writers : k => {
      principal_arn = m.principal_arn
      zones         = sort(coalesce(m.zones, tolist(local.zones)))
    }
  }
  metadata_writer_tag_key = length(var.tenant.metadata_writers) > 0 ? "${local.tenant_tag_key}-meta" : null

  bytes_scanned_cutoff_per_query = coalesce(var.tenant.bytes_scanned_cutoff_per_query, local.effective.bytes_scanned_cutoff_per_query)
  scanned_bytes_alarm_threshold  = coalesce(var.tenant.scanned_bytes_alarm_threshold, local.effective.scanned_bytes_alarm_threshold)
  dml_workgroup_enabled          = coalesce(var.tenant.dml_workgroup_enabled, local.effective.dml_workgroup_enabled)
  workgroup_count                = local.dml_workgroup_enabled ? 2 : 1

  # Failed-query alarms sum these Athena query types (UTILITY, such as SHOW, is left out)
  alarmed_query_types = ["DML", "DDL"]

  tags      = merge(var.platform.common_tags, var.tags)
  data_tags = merge(local.tags, var.platform.data_tags)
}

# ----
# Attribute mappings (spec 004): normalized locals read by every ABAC resource
# ----

locals {
  # Configured and generated mappings together; variables.tf validates both and refuses a name in
  # both maps (FR-001)
  abac_generated_mappings = try(var.abac_attribute_mappings[var.name], {})
  abac_all_mappings       = merge(var.tenant.attribute_mappings, local.abac_generated_mappings)

  abac_mappings = {
    for k, m in local.abac_all_mappings : k => {
      source               = contains(keys(local.abac_generated_mappings), k) ? "generated" : "configured"
      session_tag_key      = m.session_tag_key
      label                = m.label
      values               = m.values
      zones                = sort(coalesce(m.zones, tolist(local.zones)))
      eligible_principals  = sort(distinct(m.eligible_principals))
      method               = m.method
      access               = m.access
      sensitivity_values   = m.label == "sensitivity" ? null : m.sensitivity_values
      regulations          = m.regulations
      domains              = m.domains
      trusted_tag_sources  = m.trusted_tag_sources
      require_session_tags = m.require_session_tags
      row_filter           = m.row_filter
      # The platform LF-tag key the label selects; each regulation has its own key, so null there
      label_key = (
        m.label == "domain" ? var.platform.lf_tags.domain.key :
        m.label == "sensitivity" ? var.platform.lf_tags.sensitivity.key : null
      )
      # Session tag keys a row filter reads (${context.iam.<key>}); trust fragments protect them
      row_filter_keys = m.row_filter == null ? [] : distinct(flatten(regexall("\\$\\{context\\.iam\\.([^}]+)\\}", m.row_filter.expression)))
    }
  }

  abac_label_values = { for k, m in local.abac_mappings : k => sort(distinct(flatten(values(m.values)))) }

  # "<mapping>/<label value>" => the tag values whose translation contains that label value
  abac_tag_values_for = merge([
    for k, m in local.abac_mappings : {
      for lv in local.abac_label_values[k] : "${k}/${lv}" => sort([for tv, lvs in m.values : tv if contains(lvs, lv)])
    }
  ]...)

  # attribute_role mappings: one role per (mapping, label value), with reader-shaped dimensions
  abac_role_entries = merge([
    for k, m in local.abac_mappings : {
      for lv in local.abac_label_values[k] : "${k}/${lv}" => {
        mapping              = k
        label                = m.label
        label_value          = lv
        zones                = m.zones
        access               = m.access
        tag_key              = m.session_tag_key
        tag_values           = local.abac_tag_values_for["${k}/${lv}"]
        require_session_tags = m.require_session_tags
        eligible_principals  = m.eligible_principals
        trusted_tag_sources  = m.trusted_tag_sources
        sensitivity_values   = m.label == "sensitivity" ? [lv] : m.sensitivity_values
        regulations          = m.label == "regulation" ? setunion(m.regulations, [lv]) : m.regulations
        domains              = m.label == "domain" ? [lv] : m.domains
      }
    } if m.method == "attribute_role"
  ]...)

  abac_native_mappings = { for k, m in local.abac_mappings : k => m if m.method == "native_grant" }
  abac_native_enabled  = length(local.abac_native_mappings) > 0

  # Every session tag key the tenant's mappings read: mapped, required, and row-filter keys
  abac_mapped_tag_keys = sort(distinct(flatten([
    for m in values(local.abac_mappings) : concat([m.session_tag_key], keys(m.require_session_tags), m.row_filter_keys)
  ])))

  # Rendered to desired.json for the reconciler (native_grant only). Maps are sorted by key in
  # jsonencode, so the package hash changes only when the config does. Every tenant zone is listed,
  # so grants in a zone a mapping drops are still found and revoked (analysis G3).
  abac_desired_state = {
    version         = 1
    tenant          = var.name
    account_id      = local.account_id
    name_prefix     = local.name_prefix
    tenant_tag      = { key = local.tenant_tag_key, value = "member" }
    eligibility_tag = "lakehouse:abac-eligible:${var.name}"
    zone_key        = var.platform.lf_tags.zone.key
    zones           = { for z in local.zones : z => { catalog_id = local.catalog_id[z], database = var.name } }
    lf_keys = {
      sensitivity = var.platform.lf_tags.sensitivity.key
      domain      = var.platform.lf_tags.domain.key
      regulations = var.platform.lf_tags.regulations
    }
    sensitivity_order = var.platform.lf_tags.sensitivity.values
    mappings = {
      for k, m in local.abac_native_mappings : k => {
        session_tag_key      = m.session_tag_key
        label                = m.label
        values               = m.values
        zones                = m.zones
        eligible_principals  = m.eligible_principals
        sensitivity_values   = m.sensitivity_values
        regulations          = sort(tolist(m.regulations))
        domains              = m.domains
        require_session_tags = m.require_session_tags
        row_filter           = m.row_filter
      }
    }
  }

  # Role names fit IAM's 64 characters: names over 55 are cut, and names whose label value changed
  # in normalization (a_b and a-b both become a-b) get a hash of the entry key, so they stay unique
  abac_role_base = {
    for key, e in local.abac_role_entries : key => "${local.name_prefix}-${var.name}-abac-${e.mapping}-${replace(lower(e.label_value), "/[^a-z0-9-]/", "-")}"
  }
  abac_role_name = {
    for key, e in local.abac_role_entries : key => (
      length(local.abac_role_base[key]) > 55 || replace(lower(e.label_value), "/[^a-z0-9-]/", "-") != e.label_value
      ? "${substr(local.abac_role_base[key], 0, min(55, length(local.abac_role_base[key])))}-${substr(md5(key), 0, 8)}"
      : local.abac_role_base[key]
    )
  }
}
