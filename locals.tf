locals {
  # Environment type configuration maps
  environment_defaults = {
    None = {
      rpo_hours                      = null
      rto_hours                      = null
      monitoring_enabled             = var.monitoring_config.enabled
      alarms_enabled                 = var.alarms_config.enabled
      kms_key_deletion_window_days   = var.encryption_config.kms_key_deletion_window_days
      query_results_expiration_days  = var.query_config.results_expiration_days
      bytes_scanned_cutoff_per_query = var.query_config.bytes_scanned_cutoff_per_query
      # No *_config input carries the S3 Tables retention or force_destroy, so None uses the
      # Development values.
      unreferenced_days             = 3
      non_current_days              = 7
      force_destroy                 = false
      table_storage_class           = var.storage_config.table_storage_class
      writer_drop_enabled           = var.governance_config.writer_drop_enabled
      scanned_bytes_alarm_threshold = var.alarms_config.scanned_bytes_threshold
      # ABAC (spec 004). No *_config input carries these, so None uses the Baseline values
      # unless abac_config overrides them (unreferenced_days precedent).
      abac_session_duration_seconds      = 43200
      abac_reconciler_log_retention_days = 30
      abac_reconcile_schedule            = "rate(15 minutes)"
    }
    Ephemeral = {
      rpo_hours                          = null
      rto_hours                          = 48
      monitoring_enabled                 = false
      alarms_enabled                     = false
      kms_key_deletion_window_days       = 7 # Minimal window for ephemeral environments
      query_results_expiration_days      = 1
      bytes_scanned_cutoff_per_query     = 10 * 1073741824 # 10 GB
      unreferenced_days                  = 1
      non_current_days                   = 1
      force_destroy                      = true
      table_storage_class                = "STANDARD"
      writer_drop_enabled                = true
      scanned_bytes_alarm_threshold      = 100 * 1073741824 # 100 GB
      abac_session_duration_seconds      = 43200
      abac_reconciler_log_retention_days = 30
      abac_reconcile_schedule            = "rate(15 minutes)"
    }
    Development = {
      rpo_hours                          = 24
      rto_hours                          = 48
      monitoring_enabled                 = false
      alarms_enabled                     = false
      kms_key_deletion_window_days       = 7 # Short window for development
      query_results_expiration_days      = 7
      bytes_scanned_cutoff_per_query     = 10 * 1073741824 # 10 GB
      unreferenced_days                  = 3
      non_current_days                   = 7
      force_destroy                      = false
      table_storage_class                = "STANDARD"
      writer_drop_enabled                = true
      scanned_bytes_alarm_threshold      = 100 * 1073741824 # 100 GB
      abac_session_duration_seconds      = 43200
      abac_reconciler_log_retention_days = 30
      abac_reconcile_schedule            = "rate(15 minutes)"
    }
    Testing = {
      rpo_hours                          = 24
      rto_hours                          = 48
      monitoring_enabled                 = false
      alarms_enabled                     = false
      kms_key_deletion_window_days       = 14 # Medium window for testing
      query_results_expiration_days      = 7
      bytes_scanned_cutoff_per_query     = 10 * 1073741824 # 10 GB
      unreferenced_days                  = 3
      non_current_days                   = 7
      force_destroy                      = false
      table_storage_class                = "STANDARD"
      writer_drop_enabled                = true
      scanned_bytes_alarm_threshold      = 100 * 1073741824 # 100 GB
      abac_session_duration_seconds      = 43200
      abac_reconciler_log_retention_days = 30
      abac_reconcile_schedule            = "rate(15 minutes)"
    }
    UAT = {
      rpo_hours                          = 12
      rto_hours                          = 24
      monitoring_enabled                 = false
      alarms_enabled                     = false
      kms_key_deletion_window_days       = 14 # Medium window for UAT
      query_results_expiration_days      = 30
      bytes_scanned_cutoff_per_query     = 1099511627776 # 1 TB
      unreferenced_days                  = 3
      non_current_days                   = 7
      force_destroy                      = false
      table_storage_class                = "INTELLIGENT_TIERING"
      writer_drop_enabled                = false
      scanned_bytes_alarm_threshold      = 10 * 1099511627776 # 10 TB
      abac_session_duration_seconds      = 3600
      abac_reconciler_log_retention_days = 365
      abac_reconcile_schedule            = "rate(15 minutes)"
    }
    Production = {
      rpo_hours                          = 1
      rto_hours                          = 4
      monitoring_enabled                 = true
      alarms_enabled                     = true
      kms_key_deletion_window_days       = 30 # Maximum window for production
      query_results_expiration_days      = 30
      bytes_scanned_cutoff_per_query     = 1099511627776 # 1 TB
      unreferenced_days                  = 3
      non_current_days                   = 7
      force_destroy                      = false
      table_storage_class                = "INTELLIGENT_TIERING"
      writer_drop_enabled                = false
      scanned_bytes_alarm_threshold      = 10 * 1099511627776 # 10 TB
      abac_session_duration_seconds      = 3600
      abac_reconciler_log_retention_days = 365
      abac_reconcile_schedule            = "rate(15 minutes)"
    }
    MissionCritical = {
      rpo_hours                          = 0.083 # 5 minutes
      rto_hours                          = 1
      monitoring_enabled                 = true
      alarms_enabled                     = true
      kms_key_deletion_window_days       = 30 # Maximum window for mission critical
      query_results_expiration_days      = 30
      bytes_scanned_cutoff_per_query     = 1099511627776 # 1 TB
      unreferenced_days                  = 3
      non_current_days                   = 7
      force_destroy                      = false
      table_storage_class                = "INTELLIGENT_TIERING"
      writer_drop_enabled                = false
      scanned_bytes_alarm_threshold      = 10 * 1099511627776 # 10 TB
      abac_session_duration_seconds      = 3600
      abac_reconciler_log_retention_days = 365
      abac_reconcile_schedule            = "rate(15 minutes)"
    }
  }

  # Apply environment defaults when environment_type is not "None". For other environment
  # types, a non-null *_config input overrides the default. Null checks instead of coalesce():
  # under None both sides can be null, and the variable validations report that clearly.
  environment_config = local.environment_defaults[var.environment_type]
  effective_config = merge(local.environment_config, {
    query_results_expiration_days  = var.query_config.results_expiration_days != null ? var.query_config.results_expiration_days : local.environment_config.query_results_expiration_days
    bytes_scanned_cutoff_per_query = var.query_config.bytes_scanned_cutoff_per_query != null ? var.query_config.bytes_scanned_cutoff_per_query : local.environment_config.bytes_scanned_cutoff_per_query
    table_storage_class            = var.storage_config.table_storage_class != null ? var.storage_config.table_storage_class : local.environment_config.table_storage_class
    writer_drop_enabled            = var.governance_config.writer_drop_enabled != null ? var.governance_config.writer_drop_enabled : local.environment_config.writer_drop_enabled
    scanned_bytes_alarm_threshold  = var.alarms_config.scanned_bytes_threshold != null ? var.alarms_config.scanned_bytes_threshold : local.environment_config.scanned_bytes_alarm_threshold

    # ABAC overrides apply under every environment type, None included (spec 004, plan C1)
    abac_session_duration_seconds      = var.abac_config.session_duration_seconds != null ? var.abac_config.session_duration_seconds : local.environment_config.abac_session_duration_seconds
    abac_reconciler_log_retention_days = var.abac_config.reconciler_log_retention_days != null ? var.abac_config.reconciler_log_retention_days : local.environment_config.abac_reconciler_log_retention_days
    abac_reconcile_schedule            = var.abac_config.reconcile_schedule != null ? var.abac_config.reconcile_schedule : local.environment_config.abac_reconcile_schedule
  })

  # AWS account, partition, and region info
  account_id         = data.aws_caller_identity.current.account_id
  partition          = data.aws_partition.current.partition
  region             = data.aws_region.current.region
  dns_suffix         = data.aws_partition.current.dns_suffix
  reverse_dns_prefix = data.aws_partition.current.reverse_dns_prefix

  # Common tags for all resources including module metadata
  common_tags = merge(var.tags, {
    ModuleName    = "kbrockhoff/lakehouse/aws"
    ModuleVersion = local.module_version
    ModuleEnvType = var.environment_type
  })
  # Data tags take precedence over common tags
  common_data_tags = merge(local.common_tags, var.data_tags)

  name_prefix = var.name_prefix

  # KMS key logic - use provided key ID or create new one
  kms_key_id = var.enabled ? (
    var.encryption_config.create_kms_key ? aws_kms_key.main[0].arn : var.encryption_config.kms_key_id
  ) : ""
  kms_key_arn = local.kms_key_id

  # Shared Athena query results bucket
  query_results_bucket_name = "${local.name_prefix}-athena-results-${local.account_id}"

  # SNS topic logic - use provided topic ARN or create new one
  create_sns_topic = var.enabled && local.effective_config.alarms_enabled && var.alarms_config.create_sns_topic
  alarm_sns_topic_arn = var.enabled && local.effective_config.alarms_enabled ? (
    var.alarms_config.create_sns_topic ? aws_sns_topic.alarms[0].arn : var.alarms_config.sns_topic_arn
  ) : ""

  # Platform zones and their shared table bucket names
  zones             = toset(var.zones_config.zones)
  zone_bucket_names = { for z in local.zones : z => "${local.name_prefix}-${z}" }

  # Platform LF-tag vocabularies
  sensitivity_values = var.governance_config.sensitivity_values
  regulation_values  = var.governance_config.regulation_values
  domain_values      = var.governance_config.domain_values

  # Regulations that designate a tenant under a compliance framework
  regulation_designation = {
    hipaa   = "HIPAA"
    pci_dss = "PCI_DSS"
  }

  baseline_environment = contains(["Ephemeral", "Development", "Testing"], var.environment_type)

  # Role ARN of the deploying session (issuer of an assumed-role session)
  deployer_role_arn = data.aws_iam_session_context.current.issuer_arn

  # Named administrators on every module-created key: an explicit, stable list, never the session
  # role, so applying from another role cannot rewrite the policy out from under itself.
  # key_administrators_guard requires the deploying role to be listed.
  key_administrator_arns = sort(distinct(var.encryption_config.key_administrator_arns))

  # Whether this deployment creates any KMS key: platform, catalog metadata, or designated tenant
  creates_kms_key = var.enabled && (
    var.encryption_config.create_kms_key ||
    (local.settings_owner && var.account_settings_config.catalog_encryption.kms_key_arn == "") ||
    anytrue([for t in values(var.tenants) : length(t.compliance_frameworks) > 0])
  )

  # Account-wide Lake Formation and Glue settings are owned by one deployment per account and
  # Region. By default the deployment that owns the catalog integration owns them too (FR-001).
  settings_owner = var.account_settings_config.owner != null ? var.account_settings_config.owner : var.catalog_integration_config.enabled

  # Owner-only inputs must stay at their defaults on other deployments (FR-001); settings_guard
  # fails the plan otherwise
  owner_only_inputs_default = (
    var.account_settings_config.cross_account_version == 4 &&
    !var.account_settings_config.data_lake.allow_external_data_filtering &&
    length(var.account_settings_config.data_lake.external_data_filtering_allow_list) == 0 &&
    length(var.account_settings_config.data_lake.authorized_session_tag_values) == 0 &&
    !var.account_settings_config.data_lake.allow_full_table_external_data_access &&
    length(var.account_settings_config.data_lake.trusted_resource_owners) == 0 &&
    var.account_settings_config.catalog_encryption.key_access_mode == "service_role" &&
    var.account_settings_config.catalog_encryption.kms_key_arn == "" &&
    length(var.account_settings_config.catalog_encryption.additional_key_user_arns) == 0 &&
    length(var.account_settings_config.catalog_encryption.key_deletion_principal_arns) == 0 &&
    length(var.account_settings_config.catalog_encryption.connection_writer_arns) == 0 &&
    !var.account_settings_config.catalog_resource_policy.enabled &&
    length(var.account_settings_config.catalog_resource_policy.deny_policy_jsons) == 0 &&
    var.account_settings_config.permissions_boundary_arn == "" &&
    var.account_settings_config.s3tables_catalog.allow_full_table_external_data_access &&
    !var.account_settings_config.identity_center.enabled &&
    var.account_settings_config.identity_center.instance_arn == ""
  )

  # Registration waits for the settings, or for the guard when another deployment owns them
  settings_ready = var.enabled ? (
    local.settings_owner ? module.account_settings[0].data_lake_settings_id : terraform_data.settings_guard[0].id
  ) : ""

  live_catalog_encryption_mode = try(
    data.aws_glue_data_catalog_encryption_settings.current[0].data_catalog_encryption_settings[0].encryption_at_rest[0].catalog_encryption_mode,
    "DISABLED",
  )

  # Catalog metadata uses a dedicated key, never the platform key (FR-009). Empty means the
  # account-settings submodule creates it.
  supplied_catalog_kms_key_arn = var.account_settings_config.catalog_encryption.kms_key_arn

  # Reconciler roles of tenants with a native_grant mapping (spec 004). They are Lake Formation
  # read-only admins, because a non-admin grantor sees no table grants in ListPermissions and could
  # not find its own marked grants (sandbox S6). Read-only admins cannot grant; the reconciler's
  # grantable scope stays bounded by its tenant LF-TBAC grants. The names are predictable, so the
  # settings do not wait on the tenant modules.
  abac_reconciler_tenants = sort([
    for t, cfg in var.tenants : t
    if anytrue([for m in values(merge(cfg.attribute_mappings, try(var.abac_attribute_mappings[t], {}))) : m.method == "native_grant"])
  ])
  abac_reconciler_role_arns = [
    for t in local.abac_reconciler_tenants : "arn:${local.partition}:iam::${local.account_id}:role/${local.name_prefix}-${t}-abac-reconciler"
  ]

  # Every tenant persona known to the root; per-caller catalog encryption grants them key use.
  # Standalone tenants' personas are added through additional_key_user_arns.
  tenant_persona_arns = sort(distinct(flatten(concat([
    for t in values(var.tenants) : concat(
      t.stewards,
      [for w in values(t.writers) : w.principal_arn],
      [for r in values(t.readers) : r.principal_arn],
      [for m in values(t.metadata_readers) : m.principal_arn],
      [for m in values(t.metadata_writers) : m.principal_arn],
    )
    ],
    # Native ABAC eligible principals query with their own role (spec 004)
    [for t, cfg in var.tenants : [
      for m in values(merge(cfg.attribute_mappings, try(var.abac_attribute_mappings[t], {}))) : m.eligible_principals if m.method == "native_grant"
    ]],
  ))))

  # Attribute roles are created in the tenant modules after the catalog key, and KMS rejects a key
  # policy naming a role that does not exist yet, so they are matched by name pattern instead
  abac_attribute_role_patterns = sort([
    for t, cfg in var.tenants : "arn:${local.partition}:iam::${local.account_id}:role/${local.name_prefix}-${t}-abac-*"
    if anytrue([for m in values(merge(cfg.attribute_mappings, try(var.abac_attribute_mappings[t], {}))) : m.method == "attribute_role"])
  ])

  # Lake Formation data-access role: created by the catalog-integration submodule, or passed in
  # by secondary deployments
  data_access_role_arn = var.catalog_integration_config.enabled ? (
    var.enabled ? module.catalog_integration[0].data_access_role_arn : ""
  ) : var.catalog_integration_config.data_access_role_arn

  # A platform setting, never computed from tenants: a tenant change must not modify platform
  # resources (FR-001), and standalone tenants are invisible to the platform (FR-022).
  shared_storage_classification = coalesce(
    var.governance_config.shared_storage_classification,
    local.sensitivity_values[length(local.sensitivity_values) - 1],
  )

  # Versioned public interface consumed by modules/tenant (plan.md: Tenant Submodule and Platform
  # Contract). Identifiers and effective settings only, never resource objects. Adding a field is
  # a minor change; removing or renaming one is a major change.
  platform_contract = var.enabled ? {
    name_prefix          = local.name_prefix
    account_id           = local.account_id
    partition            = local.partition
    region               = local.region
    environment_type     = var.environment_type
    baseline_environment = local.baseline_environment
    effective = {
      bytes_scanned_cutoff_per_query = local.effective_config.bytes_scanned_cutoff_per_query
      query_results_expiration_days  = local.effective_config.query_results_expiration_days
      unreferenced_days              = local.effective_config.unreferenced_days
      non_current_days               = local.effective_config.non_current_days
      force_destroy                  = local.effective_config.force_destroy
      writer_drop_enabled            = local.effective_config.writer_drop_enabled
      monitoring_enabled             = local.effective_config.monitoring_enabled
      alarms_enabled                 = local.effective_config.alarms_enabled
      scanned_bytes_alarm_threshold  = local.effective_config.scanned_bytes_alarm_threshold
      kms_key_deletion_window_days   = local.effective_config.kms_key_deletion_window_days
      table_storage_class            = local.effective_config.table_storage_class
      dml_workgroup_enabled          = var.query_config.dml_workgroup_enabled
      # ABAC fields (spec 004). Adding contract fields is a minor change; tenants declare them
      # optional so contracts published by v0.5.0 still parse.
      abac_session_duration_seconds      = local.effective_config.abac_session_duration_seconds
      abac_reconciler_log_retention_days = local.effective_config.abac_reconciler_log_retention_days
      abac_reconcile_schedule            = local.effective_config.abac_reconcile_schedule
      abac_permissions_boundary_arn      = var.account_settings_config.permissions_boundary_arn
      abac_role_budget                   = var.abac_config.role_budget
      abac_trust_policy_max_chars        = var.abac_config.trust_policy_max_chars
      abac_eligible_trust_check          = var.abac_config.eligible_trust_check
    }
    shared_storage_classification = local.shared_storage_classification
    zones = {
      for z in local.zones : z => {
        bucket_name = aws_s3tables_table_bucket.zone[z].name
        bucket_arn  = aws_s3tables_table_bucket.zone[z].arn
        catalog_id  = "${local.account_id}:s3tablescatalog/${aws_s3tables_table_bucket.zone[z].name}"
      }
    }
    lf_tags = {
      sensitivity = {
        key    = aws_lakeformation_lf_tag.sensitivity[0].key
        values = local.sensitivity_values
      }
      regulations = { for r, t in aws_lakeformation_lf_tag.regulation : r => t.key }
      domain = {
        key    = aws_lakeformation_lf_tag.domain[0].key
        values = local.domain_values
      }
      zone = {
        key    = aws_lakeformation_lf_tag.zone[0].key
        values = aws_lakeformation_lf_tag.zone[0].values
      }
      tenant_key_prefix = "${local.name_prefix}-tenant-"
    }
    regulation_designation = local.regulation_designation
    kms_key_arn            = local.kms_key_arn
    key_administrator_arns = local.key_administrator_arns
    data_access_role_arn   = local.data_access_role_arn
    query_results = {
      bucket_name = aws_s3_bucket.query_results[0].bucket
      bucket_arn  = aws_s3_bucket.query_results[0].arn
    }
    alarm_sns_topic_arn     = local.alarm_sns_topic_arn
    cost_estimation_enabled = var.cost_estimation_config.enabled
    common_tags             = local.common_tags
    data_tags               = var.data_tags
    # Approved consumer accounts for tenant shares (FR-022). No cross-account version: tenants read
    # the live value, because a copy taken at platform-apply time can be stale.
    sharing = {
      consumer_accounts = var.sharing_config.consumer_accounts
    }
    # Principals exempt from the table-bucket deny on direct storage access (FR-015)
    direct_access = {
      exempt_principal_arns = var.governance_config.direct_access_exempt_principal_arns
    }
  } : null
}
