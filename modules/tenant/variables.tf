# All tenant validation lives here, so platform-applied and standalone tenants are validated
# identically. Error messages name the tenant because the root applies many instances.

variable "platform" {
  description = "The platform_contract output of the root lakehouse module, from remote state, a decoded SSM parameter, or the root itself."
  type = object({
    name_prefix          = string
    account_id           = string
    partition            = string
    region               = string
    environment_type     = string
    baseline_environment = bool
    effective = object({
      bytes_scanned_cutoff_per_query = number
      query_results_expiration_days  = number
      unreferenced_days              = number
      non_current_days               = number
      force_destroy                  = bool
      writer_drop_enabled            = bool
      monitoring_enabled             = bool
      alarms_enabled                 = bool
      scanned_bytes_alarm_threshold  = number
      kms_key_deletion_window_days   = number
      table_storage_class            = string
      # Optional so contracts published before this field still parse
      dml_workgroup_enabled = optional(bool, false)
      # ABAC (spec 004), optional with Baseline defaults so v0.5.0 contracts still parse
      abac_session_duration_seconds      = optional(number, 43200)
      abac_reconciler_log_retention_days = optional(number, 30)
      abac_reconcile_schedule            = optional(string, "rate(15 minutes)")
      abac_permissions_boundary_arn      = optional(string, "")
      abac_role_budget                   = optional(number, 1000)
      abac_trust_policy_max_chars        = optional(number, 2048)
      abac_eligible_trust_check          = optional(bool, true)
    })
    shared_storage_classification = string
    zones = map(object({
      bucket_name = string
      bucket_arn  = string
      catalog_id  = string
    }))
    lf_tags = object({
      sensitivity = object({
        key    = string
        values = list(string)
      })
      regulations = map(string)
      domain = object({
        key    = string
        values = list(string)
      })
      zone = object({
        key    = string
        values = list(string)
      })
      tenant_key_prefix = string
    })
    regulation_designation  = map(string)
    kms_key_arn             = string
    data_access_role_arn    = string
    query_results           = object({ bucket_name = string, bucket_arn = string })
    alarm_sns_topic_arn     = string
    cost_estimation_enabled = bool
    common_tags             = map(string)
    data_tags               = map(string)
    # Optional so contracts published before these fields still parse
    sharing = optional(object({
      consumer_accounts = map(object({
        purpose              = string
        outside_organization = optional(bool, false)
      }))
    }), { consumer_accounts = {} })
    direct_access = optional(object({
      exempt_principal_arns = list(string)
    }), { exempt_principal_arns = [] })
    key_administrator_arns = optional(list(string), [])
  })

  validation {
    condition     = length(var.platform.zones) > 0 && length(var.platform.lf_tags.sensitivity.values) > 0 && length(var.platform.lf_tags.domain.values) > 0
    error_message = "platform must have zones and LF-tag vocabularies; pass the root module's platform_contract output (it is null when the platform has enabled = false)."
  }

  # A standalone tenant takes the contract from remote state or SSM, so the KMS principals it puts
  # in the tenant key policy are checked here too, not only by the root. Empty lists (contracts
  # published before these fields) stay valid.
  validation {
    condition = alltrue([
      for a in var.platform.key_administrator_arns :
      can(regex("^arn:aws[a-z-]*:iam::${var.platform.account_id}:(role|user)/[^*?]+$", a))
    ])
    error_message = "platform.key_administrator_arns entries must be IAM role or user ARNs without wildcards, in the platform account."
  }

  validation {
    condition = alltrue([
      for a in var.platform.direct_access.exempt_principal_arns :
      can(regex("^arn:aws[a-z-]*:iam::[0-9]{12}:(role|user)/[^*?]+$", a))
    ])
    error_message = "platform.direct_access.exempt_principal_arns entries must be IAM role or user ARNs without wildcards."
  }
}

variable "name" {
  description = "Tenant name. It becomes the S3 Tables namespace and part of bucket, workgroup, and LF-tag names."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9]{1,31}$", var.name))
    error_message = "Tenant name must match ^[a-z][a-z0-9]{1,31}$ (valid as both a namespace and part of a bucket name)."
  }
}

# Source of truth: the root var.tenants value type (tasks.md T006). Keep the two identical so one
# tenant definition works in both entry points.
variable "tenant" {
  description = "Tenant definition: owner, sensitivity ceiling, regulations, domain, zones, compliance designation, personas, row filters, query limits, and cross-account shares."
  type = object({
    owner                 = string
    sensitivity           = string
    regulations           = optional(set(string), [])
    domain                = optional(string)
    zones                 = optional(list(string))
    compliance_frameworks = optional(set(string), [])
    stewards              = optional(list(string), [])
    writers = optional(map(object({
      principal_arn = string
      zones         = optional(list(string))
    })), {})
    readers = optional(map(object({
      principal_arn      = string
      zones              = optional(list(string))
      sensitivity_values = list(string)
      regulations        = optional(set(string), [])
      domains            = optional(list(string))
    })), {})
    metadata_readers = optional(map(object({
      principal_arn = string
      zones         = optional(list(string))
    })), {})
    metadata_writers = optional(map(object({
      principal_arn = string
      zones         = optional(list(string))
    })), {})
    row_filters = optional(map(object({
      reader                = string
      zone                  = string
      table                 = string
      row_filter_expression = string
      column_names          = optional(list(string))
    })), {})
    bytes_scanned_cutoff_per_query = optional(number)
    scanned_bytes_alarm_threshold  = optional(number)
    dedicated_storage              = optional(bool, false)
    dml_workgroup_enabled          = optional(bool)
    shares = optional(map(object({
      account_id              = string
      zones                   = optional(list(string), ["consumption"])
      sensitivity_values      = list(string)
      regulations             = optional(set(string), [])
      domains                 = optional(list(string))
      compliance_acknowledged = optional(bool, false)
    })), {})
    # Attribute mappings (spec 004): session tag values that select label values. The tenant
    # module validates them (FR-004).
    attribute_mappings = optional(map(object({
      session_tag_key      = string
      label                = string
      values               = map(list(string))
      zones                = optional(list(string))
      eligible_principals  = list(string)
      method               = optional(string, "native_grant")
      sensitivity_values   = optional(list(string))
      regulations          = optional(set(string), [])
      domains              = optional(list(string))
      trusted_tag_sources  = optional(list(string), [])
      require_session_tags = optional(map(list(string)), {})
      access               = optional(string, "read")
      row_filter = optional(object({
        expression = string
        columns    = map(string)
      }))
    })), {})
  })

  validation {
    condition = alltrue([
      for z in concat(
        coalesce(var.tenant.zones, keys(var.platform.zones)),
        flatten([for w in values(var.tenant.writers) : coalesce(w.zones, [])]),
        flatten([for r in values(var.tenant.readers) : coalesce(r.zones, [])]),
        flatten([for m in values(var.tenant.metadata_readers) : coalesce(m.zones, [])]),
        flatten([for m in values(var.tenant.metadata_writers) : coalesce(m.zones, [])]),
      ) : contains(keys(var.platform.zones), z)
    ])
    error_message = "Tenant ${var.name}: every tenant and persona zone must be a platform zone (${join(", ", keys(var.platform.zones))})."
  }

  validation {
    condition = alltrue([
      for z in concat(
        flatten([for w in values(var.tenant.writers) : coalesce(w.zones, [])]),
        flatten([for r in values(var.tenant.readers) : coalesce(r.zones, [])]),
        flatten([for m in values(var.tenant.metadata_readers) : coalesce(m.zones, [])]),
        flatten([for m in values(var.tenant.metadata_writers) : coalesce(m.zones, [])]),
      ) : contains(coalesce(var.tenant.zones, keys(var.platform.zones)), z)
    ])
    error_message = "Tenant ${var.name}: writer, reader, and metadata persona zones must be among the tenant's zones."
  }

  validation {
    condition = alltrue([
      for a in concat(
        var.tenant.stewards,
        [for w in values(var.tenant.writers) : w.principal_arn],
        [for r in values(var.tenant.readers) : r.principal_arn],
        [for m in values(var.tenant.metadata_readers) : m.principal_arn],
        [for m in values(var.tenant.metadata_writers) : m.principal_arn],
      ) : can(regex("^arn:aws[a-z-]*:iam::[0-9]{12}:(role|user)/.+$", a))
    ])
    error_message = "Tenant ${var.name}: every steward, writer, reader, and metadata persona principal must be an IAM role or user ARN."
  }

  validation {
    condition     = contains(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity)
    error_message = "Tenant ${var.name}: sensitivity must be one of ${join(", ", var.platform.lf_tags.sensitivity.values)}."
  }

  validation {
    condition = alltrue(flatten([
      for r in values(var.tenant.readers) : [
        for s in r.sensitivity_values : (
          contains(var.platform.lf_tags.sensitivity.values, s) &&
          contains(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity) &&
          try(index(var.platform.lf_tags.sensitivity.values, s) <= index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity), false)
        )
      ]
    ]))
    error_message = "Tenant ${var.name}: reader sensitivity_values must be platform sensitivity values at or below the tenant ceiling (${var.tenant.sensitivity})."
  }

  validation {
    condition     = alltrue([for r in var.tenant.regulations : contains(keys(var.platform.lf_tags.regulations), r)])
    error_message = "Tenant ${var.name}: regulations must be platform regulation values (${join(", ", keys(var.platform.lf_tags.regulations))})."
  }

  validation {
    condition = alltrue([
      for r in var.tenant.regulations : contains(var.tenant.compliance_frameworks, var.platform.regulation_designation[r])
      if contains(keys(var.platform.regulation_designation), r)
    ])
    error_message = "Tenant ${var.name}: regulations hipaa and pci_dss require the matching compliance_frameworks designation (HIPAA, PCI_DSS)."
  }

  validation {
    condition     = alltrue([for r in values(var.tenant.readers) : length(setsubtract(r.regulations, var.tenant.regulations)) == 0])
    error_message = "Tenant ${var.name}: reader regulations must be a subset of the tenant's regulations."
  }

  validation {
    condition = alltrue([
      for d in concat(
        var.tenant.domain == null ? [] : [var.tenant.domain],
        flatten([for r in values(var.tenant.readers) : coalesce(r.domains, [])]),
      ) : contains(var.platform.lf_tags.domain.values, d)
    ])
    error_message = "Tenant ${var.name}: domain and reader domains must be platform domain values (${join(", ", var.platform.lf_tags.domain.values)})."
  }

  validation {
    condition = alltrue([
      for f in values(var.tenant.row_filters) :
      contains(keys(var.tenant.readers), f.reader) && contains(coalesce(var.tenant.zones, keys(var.platform.zones)), f.zone)
    ])
    error_message = "Tenant ${var.name}: each row filter's reader must be a declared reader and its zone one of the tenant's zones."
  }

  # Writers and stewards hold SELECT on every table they reach, and Lake Formation unions grants
  # per principal, so a row-filtered principal in either role would bypass the filter
  validation {
    condition = length(setintersection(
      toset([for f in values(var.tenant.row_filters) : try(var.tenant.readers[f.reader].principal_arn, "")]),
      toset(concat(var.tenant.stewards, [for w in values(var.tenant.writers) : w.principal_arn])),
    )) == 0
    error_message = "Tenant ${var.name}: a row-filtered reader's principal must not also be a writer or steward of the tenant, because their unfiltered SELECT would bypass the filter."
  }

  # Cross-account shares (spec 003, FR-023 and FR-024). Approval, current-account, and compliance
  # acknowledgement checks need the platform contract and live settings, so they are preconditions
  # in main.tf.
  validation {
    condition     = alltrue([for sh in values(var.tenant.shares) : can(regex("^[0-9]{12}$", sh.account_id))])
    error_message = "Tenant ${var.name}: every share account_id must be a 12-digit AWS account ID."
  }

  validation {
    condition = alltrue(flatten([
      for sh in values(var.tenant.shares) : concat([length(sh.sensitivity_values) > 0], [
        for s in sh.sensitivity_values : (
          contains(var.platform.lf_tags.sensitivity.values, s) &&
          contains(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity) &&
          try(index(var.platform.lf_tags.sensitivity.values, s) <= index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity), false)
        )
      ])
    ]))
    error_message = "Tenant ${var.name}: share sensitivity_values must be non-empty platform sensitivity values at or below the tenant ceiling (${var.tenant.sensitivity})."
  }

  validation {
    condition     = alltrue([for sh in values(var.tenant.shares) : length(setsubtract(sh.regulations, var.tenant.regulations)) == 0])
    error_message = "Tenant ${var.name}: share regulations must be a subset of the tenant's regulations."
  }

  validation {
    condition = alltrue([
      for d in flatten([for sh in values(var.tenant.shares) : coalesce(sh.domains, [])]) :
      contains(var.platform.lf_tags.domain.values, d)
    ])
    error_message = "Tenant ${var.name}: share domains must be platform domain values (${join(", ", var.platform.lf_tags.domain.values)})."
  }

  validation {
    condition = alltrue([
      for z in flatten([for sh in values(var.tenant.shares) : sh.zones]) :
      contains(coalesce(var.tenant.zones, keys(var.platform.zones)), z)
    ])
    error_message = "Tenant ${var.name}: share zones must be among the tenant's zones (shares default to the consumption zone)."
  }

  # Grants are keyed by expression in Lake Formation, so two shares to one account could hold the
  # same grant, and removing either would revoke it for both. Widen the one share instead.
  validation {
    condition     = length(distinct([for sh in values(var.tenant.shares) : sh.account_id])) == length(var.tenant.shares)
    error_message = "Tenant ${var.name}: at most one share per consumer account; combine shares to the same account into one."
  }

  validation {
    condition     = length(setsubtract(var.tenant.compliance_frameworks, ["SOC2", "HIPAA", "PCI_DSS"])) == 0
    error_message = "Tenant ${var.name}: compliance_frameworks may contain only SOC2, HIPAA, and PCI_DSS."
  }

  validation {
    condition     = var.tenant.bytes_scanned_cutoff_per_query == null || coalesce(var.tenant.bytes_scanned_cutoff_per_query, 0) >= 10485760
    error_message = "Tenant ${var.name}: bytes_scanned_cutoff_per_query must be at least 10485760 (10 MB)."
  }

  validation {
    condition = !(var.tenant.dedicated_storage || length(var.tenant.compliance_frameworks) > 0) || alltrue([
      for z in coalesce(var.tenant.zones, keys(var.platform.zones)) : (
        length("${var.platform.name_prefix}-${z}-${var.name}") <= 63 &&
        !contains([for pz in values(var.platform.zones) : pz.bucket_name], "${var.platform.name_prefix}-${z}-${var.name}")
      )
    ])
    error_message = "Tenant ${var.name}: dedicated bucket names <name_prefix>-<zone>-${var.name} must be at most 63 characters and must not equal a shared zone bucket name."
  }

  validation {
    condition     = length(var.tenant.compliance_frameworks) == 0 || length("${var.platform.name_prefix}-${var.name}-athena-results-${var.platform.account_id}") <= 63
    error_message = "Tenant ${var.name}: the designated results bucket name <name_prefix>-${var.name}-athena-results-<account_id> exceeds 63 characters; shorten the tenant name."
  }

  validation {
    condition = var.tenant.dedicated_storage || length(var.tenant.compliance_frameworks) > 0 || try(
      index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity) <= index(var.platform.lf_tags.sensitivity.values, var.platform.shared_storage_classification),
      false
    )
    error_message = "Tenant ${var.name}: sensitivity ${var.tenant.sensitivity} ranks above the shared storage classification (${var.platform.shared_storage_classification}); set dedicated_storage = true (FR-022)."
  }

  # ---- Attribute mappings (spec 004 FR-001 to FR-004, FR-007, FR-020) ----
  # Attribute roles share the reader grant resources under "abac/" keys
  validation {
    condition     = alltrue([for k in keys(var.tenant.readers) : !startswith(k, "abac/")])
    error_message = "Tenant ${var.name}: reader keys must not start with abac/, which is reserved for attribute roles."
  }

  # Every rule ranges over the configured and generated mappings together, so both sources get the
  # same checks. A generated mapping may not reuse a configured mapping's name.
  validation {
    condition     = length(setintersection(keys(var.tenant.attribute_mappings), keys(try(var.abac_attribute_mappings[var.name], {})))) == 0
    error_message = "Tenant ${var.name}: mapping names are defined both in tenant.attribute_mappings and in abac_attribute_mappings: ${join(", ", setintersection(keys(var.tenant.attribute_mappings), keys(try(var.abac_attribute_mappings[var.name], {}))))}."
  }


  validation {
    condition     = length(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {}))) <= 20 && alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : length(m.values) <= 100])
    error_message = "Tenant ${var.name}: at most 20 attribute mappings per tenant and 100 tag values per mapping (NFR Scalability); found ${length(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})))} mappings, too many values in: ${join(", ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if length(m.values) > 100])}."
  }

  # Mapping names become part of IAM role and RLS policy names
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : can(regex("^[A-Za-z0-9_+=,.@-]{1,64}$", k))])
    error_message = "Tenant ${var.name}: attribute mapping names must match ^[A-Za-z0-9_+=,.@-]{1,64}$. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(can(regex("^[A-Za-z0-9_+=,.@-]{1,64}$", k)))])}."
  }

  # Rules 1 and 2 (T014, T066): session tag keys are valid and not reserved
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : alltrue([for key in concat([m.session_tag_key], keys(m.require_session_tags)) : can(regex("^[A-Za-z0-9 _.:/=+\\-@]{1,128}$", key)) && !can(regex("^(?i)(aws|lakehouse):", key))])])
    error_message = "Tenant ${var.name}: session_tag_key and require_session_tags keys must be 1-128 tag-key characters and must not start with aws: or lakehouse:. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : join(" ", [k, "(", join(", ", concat([m.session_tag_key], keys(m.require_session_tags))), ")"]) if !(alltrue([for key in concat([m.session_tag_key], keys(m.require_session_tags)) : can(regex("^[A-Za-z0-9 _.:/=+\\-@]{1,128}$", key)) && !can(regex("^(?i)(aws|lakehouse):", key))]))])}."
  }

  # T066: required tags differ from the mapped key and list non-empty values
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : alltrue([for key, vals in m.require_session_tags : key != m.session_tag_key && length(vals) > 0 && alltrue([for x in vals : x != ""])])])
    error_message = "Tenant ${var.name}: require_session_tags keys must differ from session_tag_key and list at least one non-empty value. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(alltrue([for key, vals in m.require_session_tags : key != m.session_tag_key && length(vals) > 0 && alltrue([for x in vals : x != ""])]))])}."
  }

  # Rule 3: only domain, sensitivity, and regulation can be driven (FR-003)
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : contains(["domain", "sensitivity", "regulation"], m.label)])
    error_message = "Tenant ${var.name}: attribute mapping label must be domain, sensitivity, or regulation; data zone and tenant labels can never be driven by an attribute. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : "${k} (${m.label})" if !(contains(["domain", "sensitivity", "regulation"], m.label))])}."
  }

  # Rule 4: no empty tag values or translations
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : length(m.values) > 0 && alltrue([for tv, lvs in m.values : tv != "" && length(lvs) > 0 && alltrue([for lv in lvs : lv != ""])])])
    error_message = "Tenant ${var.name}: attribute mapping values must be non-empty, with non-empty tag values each translating to at least one non-empty label value. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(length(m.values) > 0 && alltrue([for tv, lvs in m.values : tv != "" && length(lvs) > 0 && alltrue([for lv in lvs : lv != ""])]))])}."
  }

  # Rule 5: translated values are platform vocabulary
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : alltrue([for lv in flatten(values(m.values)) : contains(m.label == "domain" ? var.platform.lf_tags.domain.values : m.label == "sensitivity" ? var.platform.lf_tags.sensitivity.values : keys(var.platform.lf_tags.regulations), lv)])])
    error_message = "Tenant ${var.name}: translated label values must be platform values for the mapping's label. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : "${k} (${join(", ", [for lv in flatten(values(m.values)) : lv if !contains(m.label == "domain" ? var.platform.lf_tags.domain.values : m.label == "sensitivity" ? var.platform.lf_tags.sensitivity.values : keys(var.platform.lf_tags.regulations), lv)])})" if !(alltrue([for lv in flatten(values(m.values)) : contains(m.label == "domain" ? var.platform.lf_tags.domain.values : m.label == "sensitivity" ? var.platform.lf_tags.sensitivity.values : keys(var.platform.lf_tags.regulations), lv)]))])}."
  }

  # Rule 6: translated sensitivity is at or below the tenant ceiling
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : m.label != "sensitivity" || alltrue([for lv in flatten(values(m.values)) : try(index(var.platform.lf_tags.sensitivity.values, lv) <= index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity), false)])])
    error_message = "Tenant ${var.name}: translated sensitivity values must be at or below the tenant ceiling (${var.tenant.sensitivity}). Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(m.label != "sensitivity" || alltrue([for lv in flatten(values(m.values)) : try(index(var.platform.lf_tags.sensitivity.values, lv) <= index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity), false)]))])}."
  }

  # Rule 7: translated and static regulations are tenant regulations
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : length(setsubtract(toset(concat(tolist(m.regulations), m.label == "regulation" ? flatten(values(m.values)) : [])), var.tenant.regulations)) == 0])
    error_message = "Tenant ${var.name}: translated and static regulations must be among the tenant's regulations. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : "${k} (${join(", ", setsubtract(toset(concat(tolist(m.regulations), m.label == "regulation" ? flatten(values(m.values)) : [])), var.tenant.regulations))})" if !(length(setsubtract(toset(concat(tolist(m.regulations), m.label == "regulation" ? flatten(values(m.values)) : [])), var.tenant.regulations)) == 0)])}."
  }

  # Rule 8: static sensitivity_values are required unless sensitivity is driven, and capped
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : (m.label == "sensitivity" || m.sensitivity_values != null) && alltrue([for s in coalesce(m.sensitivity_values, []) : try(index(var.platform.lf_tags.sensitivity.values, s) <= index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity), false)])])
    error_message = "Tenant ${var.name}: sensitivity_values is required unless label = sensitivity, and its entries must be platform sensitivity values at or below the tenant ceiling (${var.tenant.sensitivity}). Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !((m.label == "sensitivity" || m.sensitivity_values != null) && alltrue([for s in coalesce(m.sensitivity_values, []) : try(index(var.platform.lf_tags.sensitivity.values, s) <= index(var.platform.lf_tags.sensitivity.values, var.tenant.sensitivity), false)]))])}."
  }

  # Rule 9: static domains are platform domains
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : alltrue([for d in coalesce(m.domains, []) : contains(var.platform.lf_tags.domain.values, d)])])
    error_message = "Tenant ${var.name}: attribute mapping domains must be platform domain values. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(alltrue([for d in coalesce(m.domains, []) : contains(var.platform.lf_tags.domain.values, d)]))])}."
  }

  # Rule 10: mapping zones are tenant zones
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : alltrue([for z in coalesce(m.zones, []) : contains(coalesce(var.tenant.zones, keys(var.platform.zones)), z)])])
    error_message = "Tenant ${var.name}: attribute mapping zones must be among the tenant's zones. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(alltrue([for z in coalesce(m.zones, []) : contains(coalesce(var.tenant.zones, keys(var.platform.zones)), z)]))])}."
  }

  # Rule 11: eligible principals are IAM roles or users in the platform account (no identity-store principals)
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : length(m.eligible_principals) > 0 && alltrue([for a in m.eligible_principals : can(regex("^arn:aws[a-z-]*:iam::${var.platform.account_id}:(role|user)/[^*?]+$", a))])])
    error_message = "Tenant ${var.name}: eligible_principals must be non-empty IAM role or user ARNs without wildcards in account ${var.platform.account_id}; Identity Center users and groups are not supported. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(length(m.eligible_principals) > 0 && alltrue([for a in m.eligible_principals : can(regex("^arn:aws[a-z-]*:iam::${var.platform.account_id}:(role|user)/[^*?]+$", a))]))])}."
  }

  # Rule 12: evaluation method (FR-011); native_grant kept by sandbox-results.md
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : contains(["attribute_role", "native_grant"], m.method)])
    error_message = "Tenant ${var.name}: attribute mapping method must be attribute_role or native_grant. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : "${k} (${m.method})" if !(contains(["attribute_role", "native_grant"], m.method))])}."
  }

  # Rule 15: trusted tag sources are SAML or OIDC providers, or roles
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : alltrue([for a in m.trusted_tag_sources : can(regex("^arn:aws[a-z-]*:iam::[0-9]{12}:(saml-provider|oidc-provider|role)/.+$", a))])])
    error_message = "Tenant ${var.name}: trusted_tag_sources entries must be IAM SAML provider, OIDC provider, or role ARNs. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(alltrue([for a in m.trusted_tag_sources : can(regex("^arn:aws[a-z-]*:iam::[0-9]{12}:(saml-provider|oidc-provider|role)/.+$", a))]))])}."
  }

  # T075: access level; describe-only needs attribute_role (sandbox S9)
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : contains(["read", "describe"], m.access) && !(m.access == "describe" && m.method == "native_grant")])
    error_message = "Tenant ${var.name}: access must be read or describe, and describe requires method = attribute_role (Lake Formation grants a conditioned DESCRIBE only on a whole namespace; sandbox S9). Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : "${k} (${m.access}, ${m.method})" if !(contains(["read", "describe"], m.access) && !(m.access == "describe" && m.method == "native_grant"))])}."
  }

  # T075 / FR-020: row filters only on native read mappings, with typed columns and safe keys. A
  # conditional, not ||: Terraform before 1.12 evaluates both sides of || and fails on the null.
  validation {
    condition     = alltrue([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : m.row_filter == null ? true : (m.method == "native_grant" && m.access == "read" && length(m.row_filter.columns) > 0 && length(m.row_filter.expression) <= 2048 && alltrue([for c, t in m.row_filter.columns : can(regex("^(?i)(string|varchar(\\([0-9]+\\))?|char\\([0-9]+\\)|int|integer|bigint|smallint|tinyint|boolean|date|timestamp|double|float|decimal\\([0-9]+, ?[0-9]+\\))$", t))]) && alltrue([for key in flatten(regexall("\\$\\{context\\.iam\\.([^}]+)\\}", m.row_filter.expression)) : !can(regex("^(?i)(aws|lakehouse):", key))]))])
    error_message = "Tenant ${var.name}: row_filter requires method = native_grant and access = read, non-empty columns with Glue primitive types, an expression of at most 2048 characters, and no $${context.iam.<key>} starting with aws: or lakehouse:. Offending: ${join("; ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if !(m.row_filter == null ? true : (m.method == "native_grant" && m.access == "read" && length(m.row_filter.columns) > 0 && length(m.row_filter.expression) <= 2048 && alltrue([for c, t in m.row_filter.columns : can(regex("^(?i)(string|varchar(\\([0-9]+\\))?|char\\([0-9]+\\)|int|integer|bigint|smallint|tinyint|boolean|date|timestamp|double|float|decimal\\([0-9]+, ?[0-9]+\\))$", t))]) && alltrue([for key in flatten(regexall("\\$\\{context\\.iam\\.([^}]+)\\}", m.row_filter.expression)) : !can(regex("^(?i)(aws|lakehouse):", key))])))])}."
  }

  # Lake Formation substitutes the dynamic attribute as a typed value: quoted, it is a literal
  # string that matches no row (T055 run e834cf; sandbox S8 used it unquoted)
  validation {
    condition     = alltrue([for m in values(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {}))) : m.row_filter == null || !can(regex("['\"]\\$\\{context\\.iam\\.", m.row_filter.expression))])
    error_message = "Tenant ${var.name}: write $${context.iam.<key>} in a row_filter expression without quotes (employee_id = $${context.iam.EmployeeId}); quoted, Lake Formation compares the column with the literal text. Offending: ${join(", ", [for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if m.row_filter != null && can(regex("['\"]\\$\\{context\\.iam\\.", try(m.row_filter.expression, "")))])}."
  }

  # Rule 13: two mappings may not drive one label from different keys for the same principal
  validation {
    condition = alltrue(flatten([
      for k1, m1 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : [
        for k2, m2 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) :
        k1 == k2 || m1.label != m2.label || m1.session_tag_key == m2.session_tag_key || length(setintersection(m1.eligible_principals, m2.eligible_principals)) == 0
      ]
    ]))
    error_message = "Tenant ${var.name}: ambiguous derivation; these mapping pairs drive the same label from different session tag keys for shared eligible principals: ${join("; ", flatten([for k1, m1 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : [for k2, m2 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : "${k1} and ${k2}" if index(sort(keys(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})))), k1) < index(sort(keys(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})))), k2) && !(k1 == k2 || m1.label != m2.label || m1.session_tag_key == m2.session_tag_key || length(setintersection(m1.eligible_principals, m2.eligible_principals)) == 0)]]))}."
  }

  # Rule 14: a row-filtered reader's principal must not also be eligible, or the union of grants
  # would bypass the filter (mirrors the writer and steward rule)
  validation {
    condition = length(setintersection(
      toset([for f in values(var.tenant.row_filters) : try(var.tenant.readers[f.reader].principal_arn, "")]),
      toset(flatten([for m in values(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {}))) : m.eligible_principals])),
    )) == 0
    error_message = "Tenant ${var.name}: a row-filtered reader's principal is also an attribute mapping eligible principal, which would bypass the filter: ${join(", ", setintersection(toset([for f in values(var.tenant.row_filters) : try(var.tenant.readers[f.reader].principal_arn, "")]), toset(flatten([for m in values(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {}))) : m.eligible_principals]))))}."
  }

  # FR-020 with FR-007: native eligibility is tenant-wide (one eligibility tag per tenant), so any
  # native-eligible principal satisfies every native mapping's grants, and the reconciler attaches
  # each row filter to all of them. Native mappings sharing a zone must therefore share the filter,
  # and no static reader may be native-eligible.
  validation {
    condition = alltrue(flatten([
      for k1, m1 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : [
        for k2, m2 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : (
          k1 == k2 || m2.method != "native_grant" || m1.row_filter == m2.row_filter ||
          length(setintersection(coalesce(m1.zones, coalesce(var.tenant.zones, keys(var.platform.zones))), coalesce(m2.zones, coalesce(var.tenant.zones, keys(var.platform.zones))))) == 0
        )
      ] if m1.row_filter != null && m1.method == "native_grant"
      ])) && (
      alltrue([for m in values(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {}))) : m.row_filter == null]) ||
      length(setintersection(
        toset([for r in values(var.tenant.readers) : r.principal_arn]),
        toset(flatten([for m in values(merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {}))) : m.eligible_principals if m.method == "native_grant"]))
      )) == 0
    )
    error_message = "Tenant ${var.name}: native eligibility is tenant-wide, so every native_grant mapping sharing a zone with a row-filtered mapping needs the same row_filter, and no static reader may be a native_grant eligible principal while the tenant has a row filter (FR-007, FR-020). Row-filtered mappings: ${join(", ", sort([for k, m in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k if m.row_filter != null]))}."
  }

  # FR-020 union rule: grants are unioned per principal, so a row-filter mapping's eligible
  # principal may not be a static reader, or eligible in another mapping with a different filter in
  # overlapping zones
  validation {
    condition = alltrue(flatten([
      for k1, m1 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : [
        for a in m1.eligible_principals : (
          !contains([for r in values(var.tenant.readers) : r.principal_arn], a) &&
          alltrue([
            for k2, m2 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) :
            k1 == k2 || !contains(m2.eligible_principals, a) || m1.row_filter == m2.row_filter ||
            length(setintersection(coalesce(m1.zones, coalesce(var.tenant.zones, keys(var.platform.zones))), coalesce(m2.zones, coalesce(var.tenant.zones, keys(var.platform.zones))))) == 0
          ])
        )
      ] if m1.row_filter != null
    ]))
    error_message = "Tenant ${var.name}: an eligible principal of a row-filtered mapping is also a reader, or is eligible in another mapping with a different row_filter in overlapping zones; Lake Formation unions grants, so the filter would be bypassed (FR-020). Offending mappings: ${join(", ", [for k1, m1 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k1 if m1.row_filter != null && !alltrue([for a in m1.eligible_principals : !contains([for r in values(var.tenant.readers) : r.principal_arn], a) && alltrue([for k2, m2 in merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {})) : k1 == k2 || !contains(m2.eligible_principals, a) || m1.row_filter == m2.row_filter || length(setintersection(coalesce(m1.zones, coalesce(var.tenant.zones, keys(var.platform.zones))), coalesce(m2.zones, coalesce(var.tenant.zones, keys(var.platform.zones))))) == 0])])])}."
  }
}

variable "abac_reconciler_role_name" {
  description = "Execution role for the native_grant reconciler, created by the platform root so it can be a Lake Formation read-only admin before this tenant applies. Empty (standalone tenants) creates the role here; the platform owner must then add it to read_only_admin_principal_arns."
  type        = string
  default     = ""
}

variable "abac_attribute_mappings" {
  description = "Generated attribute mappings (spec 004 FR-001): tenant name, then mapping name, then the attribute_mappings object, as authztools translate lakehouse-abac emits. Only this tenant's entry is used; it is merged with tenant.attribute_mappings and validated the same way."
  type = map(map(object({
    session_tag_key      = string
    label                = string
    values               = map(list(string))
    zones                = optional(list(string))
    eligible_principals  = list(string)
    method               = optional(string, "native_grant")
    sensitivity_values   = optional(list(string))
    regulations          = optional(set(string), [])
    domains              = optional(list(string))
    trusted_tag_sources  = optional(list(string), [])
    require_session_tags = optional(map(list(string)), {})
    access               = optional(string, "read")
    row_filter = optional(object({
      expression = string
      columns    = map(string)
    }))
  })))
  default  = {}
  nullable = false

  validation {
    condition     = alltrue([for t in keys(var.abac_attribute_mappings) : t == var.name])
    error_message = "Tenant ${var.name}: abac_attribute_mappings may contain only this tenant's entry; found ${join(", ", [for t in keys(var.abac_attribute_mappings) : t if t != var.name])}."
  }
}

variable "tags" {
  description = "Additional tags for the tenant's resources."
  type        = map(string)
  default     = {}
}

variable "verify_deployer_admin" {
  description = "Fail the plan unless the deploying role is a Lake Formation data-lake admin. The root sets false because it guards this itself."
  type        = bool
  default     = true
}
