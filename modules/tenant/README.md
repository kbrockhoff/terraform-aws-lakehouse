# Tenant Submodule

The single implementation of a lakehouse tenant: an S3 Tables namespace per zone, the
tenant-owned LF-tag, database labels, persona grants, a query workgroup, and alarms. Designated
(compliance) tenants also get dedicated table buckets, a tenant KMS key, and a dedicated results
bucket.

## Entry points

The same submodule runs in two places, and resource addresses inside it are identical in both.

Platform-applied, from the root module's `tenants` input:

```hcl
module "tenant" {
  source    = "./modules/tenant"
  for_each  = var.enabled ? var.tenants : {}
  providers = { aws = aws, aws.pricing = aws.pricing }

  platform              = local.platform_contract
  name                  = each.key
  tenant                = each.value
  verify_deployer_admin = false # the root already guards (FR-013)
}
```

Standalone, from a tenant provisioning pipeline with its own state:

```hcl
module "tenant_sales" {
  source   = "git::https://github.com/kbrockhoff/terraform-aws-lakehouse.git//modules/tenant?ref=vX.Y.Z"
  platform = data.terraform_remote_state.platform.outputs.platform_contract
  name     = "sales"
  tenant   = { owner = "sales-data@example.com", sensitivity = "confidential" }
  tags     = module.context.tags

  providers = { aws = aws, aws.pricing = aws.pricing }
}
```

## Attribute mappings

A tenant's `attribute_mappings` (or generated `abac_attribute_mappings`) grant access from identity
session tags (spec 004). Before a `native_grant` mapping is used, the controls in the root README's
[Trusted Session Tag Prerequisites](../../README.md#trusted-session-tag-prerequisites) must be in
place:

- each eligible role carries the `abac_trust_statements` output in its trust policy and the
  `abac_eligibility_tag` IAM tag;
- an organization SCP denies `sts:TagSession` with `lakehouse:*` keys, and limits
  `iam:TagRole`/`iam:UntagRole` on `lakehouse:abac-eligible:*` to the pipeline. Without it, any role
  whose trust allows unrestricted `sts:TagSession` can claim eligibility for the tenant.

A standalone tenant in `per_caller` catalog encryption mode must also add its ABAC identities to
the platform's `catalog_encryption.additional_key_user_arns`. A row filter needs AWS CLI v2 and bash
where the tenant is applied.

## Sharing the platform contract

The `platform_contract` output contains identifiers and settings only, no secrets. Pipelines can
read it in two ways:

- **Remote state**: `data.terraform_remote_state.platform.outputs.platform_contract`.
- **SSM parameter**: the platform's root configuration publishes it, and pipelines decode it.

  ```hcl
  # platform root
  resource "aws_ssm_parameter" "platform_contract" {
    name  = "/lakehouse/platform-contract"
    type  = "String"
    value = jsonencode(module.lakehouse.platform_contract)
  }

  # tenant pipeline
  data "aws_ssm_parameter" "platform_contract" {
    name = "/lakehouse/platform-contract"
  }
  module "tenant_sales" {
    # ...
    # The parameter value is marked sensitive, but the contract holds no secrets, and
    # Terraform cannot use sensitive values in for_each
    platform = jsondecode(nonsensitive(data.aws_ssm_parameter.platform_contract.value))
  }
  ```

The lakehouse module does not create that parameter itself.

## Pipelines are platform-operated

Creating a tenant's LF-tag and grants needs Lake Formation admin authority. Tenant provisioning
pipelines are therefore operated by the platform team:

- the pipeline role is listed in the platform's `governance_config.admin_principal_arns`
  (this submodule checks that unless `verify_deployer_admin = false`);
- it uses the `scope = "tenant"` deployer policy from `modules/deployer`;
- it is never handed to tenant-operated identities (FR-001a).

## Names are unique across entry points

There is no registry. A tenant name used in both the platform and a pipeline fails at apply,
on the existing namespace or LF-tag key.

## Moving a tenant between entry points

Move state between `module.tenant["<name>"]` in the platform state and the pipeline's module
address, for example with `terraform state mv`, or with `removed` blocks in the source
configuration and `import` blocks in the target. Every resource address inside the submodule is
the same in both entry points, so no resource is replaced.

## Labeling and roll-up contract

The submodule labels each tenant database with the tenant's most restrictive values, so a
table nobody has labeled yet fails closed. It never labels tables or columns. Writer pipelines
must:

1. label every column with `sensitivity`, every `reg-*` key, and optionally `domain`;
2. set the table's `sensitivity` to the highest column value and each `reg-*` to `yes` if any
   column is `yes`;
3. apply the table labels;
4. on schema change, label new columns and recompute the table labels.

Lake Formation does not enforce the roll-up, and the module does not detect drift.

<!-- BEGIN_TF_DOCS -->
## Requirements

| Name | Version |
| ---- | ------- |
| <a name="requirement_terraform"></a> [terraform](#requirement\_terraform) | >= 1.11 |
| <a name="requirement_archive"></a> [archive](#requirement\_archive) | >= 2.7 |
| <a name="requirement_aws"></a> [aws](#requirement\_aws) | >= 6.59.0 |
| <a name="requirement_time"></a> [time](#requirement\_time) | >= 0.12 |

## Providers

| Name | Version |
| ---- | ------- |
| <a name="provider_aws"></a> [aws](#provider\_aws) | >= 6.59.0 |
| <a name="provider_terraform"></a> [terraform](#provider\_terraform) | n/a |
| <a name="provider_time"></a> [time](#provider\_time) | >= 0.12 |

## Modules

| Name | Source | Version |
| ---- | ------ | ------- |
| <a name="module_abac_eligible_check"></a> [abac\_eligible\_check](#module\_abac\_eligible\_check) | ../abac-eligible-check | n/a |
| <a name="module_abac_reconciler"></a> [abac\_reconciler](#module\_abac\_reconciler) | ../abac-reconciler | n/a |
| <a name="module_abac_trust"></a> [abac\_trust](#module\_abac\_trust) | ../abac-trust-policy | n/a |
| <a name="module_cost_estimation"></a> [cost\_estimation](#module\_cost\_estimation) | ../cost-estimation | n/a |
| <a name="module_key_policy_statements"></a> [key\_policy\_statements](#module\_key\_policy\_statements) | ../key-policy-statements | n/a |

## Resources

| Name | Type |
| ---- | ---- |
| [aws_athena_workgroup.dml](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/athena_workgroup) | resource |
| [aws_athena_workgroup.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/athena_workgroup) | resource |
| [aws_cloudwatch_metric_alarm.dml_query_failures](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_metric_alarm) | resource |
| [aws_cloudwatch_metric_alarm.dml_scanned_bytes](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_metric_alarm) | resource |
| [aws_cloudwatch_metric_alarm.query_failures](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_metric_alarm) | resource |
| [aws_cloudwatch_metric_alarm.scanned_bytes](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_metric_alarm) | resource |
| [aws_iam_role.abac](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/iam_role) | resource |
| [aws_iam_role_policy.abac](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/iam_role_policy) | resource |
| [aws_kms_alias.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/kms_alias) | resource |
| [aws_kms_key.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/kms_key) | resource |
| [aws_lakeformation_data_cells_filter.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_data_cells_filter) | resource |
| [aws_lakeformation_lf_tag.metadata_writer](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_lf_tag) | resource |
| [aws_lakeformation_lf_tag.row_filter](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_lf_tag) | resource |
| [aws_lakeformation_lf_tag.tenant](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_lf_tag) | resource |
| [aws_lakeformation_permissions.abac_reconciler_database](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.abac_reconciler_table](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.metadata_reader](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.metadata_writer_database](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.metadata_writer_table](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.reader_database](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.reader_table](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.row_filter](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.share_database](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.share_table](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.share_tag_describe](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.steward_database](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.steward_label](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.steward_table](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.steward_tenant_tag](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.steward_zone_tag](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.writer_database](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.writer_label](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_permissions.writer_table](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_lakeformation_resource_lf_tag.row_filtered_table](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_resource_lf_tag) | resource |
| [aws_lakeformation_resource_lf_tags.database](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_resource_lf_tags) | resource |
| [aws_s3_bucket.results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket) | resource |
| [aws_s3_bucket_lifecycle_configuration.results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_lifecycle_configuration) | resource |
| [aws_s3_bucket_ownership_controls.results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_ownership_controls) | resource |
| [aws_s3_bucket_policy.results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_policy) | resource |
| [aws_s3_bucket_public_access_block.results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_public_access_block) | resource |
| [aws_s3_bucket_server_side_encryption_configuration.results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_server_side_encryption_configuration) | resource |
| [aws_s3tables_namespace.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3tables_namespace) | resource |
| [aws_s3tables_table_bucket.dedicated](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3tables_table_bucket) | resource |
| [aws_s3tables_table_bucket_policy.dedicated](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3tables_table_bucket_policy) | resource |
| [terraform_data.abac_reconciler_rls](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [terraform_data.admin_guard](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [terraform_data.share_guard](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [time_sleep.abac_reconciler_role](https://registry.terraform.io/providers/hashicorp/time/latest/docs/resources/sleep) | resource |
| [time_sleep.abac_role_propagation](https://registry.terraform.io/providers/hashicorp/time/latest/docs/resources/sleep) | resource |

## Inputs

| Name | Description | Type | Default | Required |
| ---- | ----------- | ---- | ------- | :------: |
| <a name="input_name"></a> [name](#input\_name) | Tenant name. It becomes the S3 Tables namespace and part of bucket, workgroup, and LF-tag names. | `string` | n/a | yes |
| <a name="input_platform"></a> [platform](#input\_platform) | The platform\_contract output of the root lakehouse module, from remote state, a decoded SSM parameter, or the root itself. | <pre>object({<br/>    name_prefix          = string<br/>    account_id           = string<br/>    partition            = string<br/>    region               = string<br/>    environment_type     = string<br/>    baseline_environment = bool<br/>    effective = object({<br/>      bytes_scanned_cutoff_per_query = number<br/>      query_results_expiration_days  = number<br/>      unreferenced_days              = number<br/>      non_current_days               = number<br/>      force_destroy                  = bool<br/>      writer_drop_enabled            = bool<br/>      monitoring_enabled             = bool<br/>      alarms_enabled                 = bool<br/>      scanned_bytes_alarm_threshold  = number<br/>      kms_key_deletion_window_days   = number<br/>      table_storage_class            = string<br/>      # Optional so contracts published before this field still parse<br/>      dml_workgroup_enabled = optional(bool, false)<br/>      # ABAC (spec 004), optional with Baseline defaults so v0.5.0 contracts still parse<br/>      abac_session_duration_seconds      = optional(number, 43200)<br/>      abac_reconciler_log_retention_days = optional(number, 30)<br/>      abac_reconcile_schedule            = optional(string, "rate(15 minutes)")<br/>      abac_permissions_boundary_arn      = optional(string, "")<br/>      abac_role_budget                   = optional(number, 1000)<br/>      abac_trust_policy_max_chars        = optional(number, 2048)<br/>      abac_eligible_trust_check          = optional(bool, true)<br/>    })<br/>    shared_storage_classification = string<br/>    zones = map(object({<br/>      bucket_name = string<br/>      bucket_arn  = string<br/>      catalog_id  = string<br/>    }))<br/>    lf_tags = object({<br/>      sensitivity = object({<br/>        key    = string<br/>        values = list(string)<br/>      })<br/>      regulations = map(string)<br/>      domain = object({<br/>        key    = string<br/>        values = list(string)<br/>      })<br/>      zone = object({<br/>        key    = string<br/>        values = list(string)<br/>      })<br/>      tenant_key_prefix = string<br/>    })<br/>    regulation_designation  = map(string)<br/>    kms_key_arn             = string<br/>    data_access_role_arn    = string<br/>    query_results           = object({ bucket_name = string, bucket_arn = string })<br/>    alarm_sns_topic_arn     = string<br/>    cost_estimation_enabled = bool<br/>    common_tags             = map(string)<br/>    data_tags               = map(string)<br/>    # Optional so contracts published before these fields still parse<br/>    sharing = optional(object({<br/>      consumer_accounts = map(object({<br/>        purpose              = string<br/>        outside_organization = optional(bool, false)<br/>      }))<br/>    }), { consumer_accounts = {} })<br/>    direct_access = optional(object({<br/>      exempt_principal_arns = list(string)<br/>    }), { exempt_principal_arns = [] })<br/>    key_administrator_arns = optional(list(string), [])<br/>  })</pre> | n/a | yes |
| <a name="input_tenant"></a> [tenant](#input\_tenant) | Tenant definition: owner, sensitivity ceiling, regulations, domain, zones, compliance designation, personas, row filters, query limits, and cross-account shares. | <pre>object({<br/>    owner                 = string<br/>    sensitivity           = string<br/>    regulations           = optional(set(string), [])<br/>    domain                = optional(string)<br/>    zones                 = optional(list(string))<br/>    compliance_frameworks = optional(set(string), [])<br/>    stewards              = optional(list(string), [])<br/>    writers = optional(map(object({<br/>      principal_arn = string<br/>      zones         = optional(list(string))<br/>    })), {})<br/>    readers = optional(map(object({<br/>      principal_arn      = string<br/>      zones              = optional(list(string))<br/>      sensitivity_values = list(string)<br/>      regulations        = optional(set(string), [])<br/>      domains            = optional(list(string))<br/>    })), {})<br/>    metadata_readers = optional(map(object({<br/>      principal_arn = string<br/>      zones         = optional(list(string))<br/>    })), {})<br/>    metadata_writers = optional(map(object({<br/>      principal_arn = string<br/>      zones         = optional(list(string))<br/>    })), {})<br/>    row_filters = optional(map(object({<br/>      reader                = string<br/>      zone                  = string<br/>      table                 = string<br/>      row_filter_expression = string<br/>      column_names          = optional(list(string))<br/>    })), {})<br/>    bytes_scanned_cutoff_per_query = optional(number)<br/>    scanned_bytes_alarm_threshold  = optional(number)<br/>    dedicated_storage              = optional(bool, false)<br/>    dml_workgroup_enabled          = optional(bool)<br/>    shares = optional(map(object({<br/>      account_id              = string<br/>      zones                   = optional(list(string), ["consumption"])<br/>      sensitivity_values      = list(string)<br/>      regulations             = optional(set(string), [])<br/>      domains                 = optional(list(string))<br/>      compliance_acknowledged = optional(bool, false)<br/>    })), {})<br/>    # Attribute mappings (spec 004): session tag values that select label values. The tenant<br/>    # module validates them (FR-004).<br/>    attribute_mappings = optional(map(object({<br/>      session_tag_key      = string<br/>      label                = string<br/>      values               = map(list(string))<br/>      zones                = optional(list(string))<br/>      eligible_principals  = list(string)<br/>      method               = optional(string, "native_grant")<br/>      sensitivity_values   = optional(list(string))<br/>      regulations          = optional(set(string), [])<br/>      domains              = optional(list(string))<br/>      trusted_tag_sources  = optional(list(string), [])<br/>      require_session_tags = optional(map(list(string)), {})<br/>      access               = optional(string, "read")<br/>      row_filter = optional(object({<br/>        expression = string<br/>        columns    = map(string)<br/>      }))<br/>    })), {})<br/>  })</pre> | n/a | yes |
| <a name="input_abac_attribute_mappings"></a> [abac\_attribute\_mappings](#input\_abac\_attribute\_mappings) | Generated attribute mappings (spec 004 FR-001): tenant name, then mapping name, then the attribute\_mappings object, as authztools translate lakehouse-abac emits. Only this tenant's entry is used; it is merged with tenant.attribute\_mappings and validated the same way. | <pre>map(map(object({<br/>    session_tag_key      = string<br/>    label                = string<br/>    values               = map(list(string))<br/>    zones                = optional(list(string))<br/>    eligible_principals  = list(string)<br/>    method               = optional(string, "native_grant")<br/>    sensitivity_values   = optional(list(string))<br/>    regulations          = optional(set(string), [])<br/>    domains              = optional(list(string))<br/>    trusted_tag_sources  = optional(list(string), [])<br/>    require_session_tags = optional(map(list(string)), {})<br/>    access               = optional(string, "read")<br/>    row_filter = optional(object({<br/>      expression = string<br/>      columns    = map(string)<br/>    }))<br/>  })))</pre> | `{}` | no |
| <a name="input_abac_reconciler_role_name"></a> [abac\_reconciler\_role\_name](#input\_abac\_reconciler\_role\_name) | Execution role for the native\_grant reconciler, created by the platform root so it can be a Lake Formation read-only admin before this tenant applies. Empty (standalone tenants) creates the role here; the platform owner must then add it to read\_only\_admin\_principal\_arns. | `string` | `""` | no |
| <a name="input_tags"></a> [tags](#input\_tags) | Additional tags for the tenant's resources. | `map(string)` | `{}` | no |
| <a name="input_verify_deployer_admin"></a> [verify\_deployer\_admin](#input\_verify\_deployer\_admin) | Fail the plan unless the deploying role is a Lake Formation data-lake admin. The root sets false because it guards this itself. | `bool` | `true` | no |

## Outputs

| Name | Description |
| ---- | ----------- |
| <a name="output_abac_eligibility_tag"></a> [abac\_eligibility\_tag](#output\_abac\_eligibility\_tag) | IAM tag every native\_grant eligible principal must carry (FR-007): its owner sets it on the role or user, never as a session tag. |
| <a name="output_abac_trust_statements"></a> [abac\_trust\_statements](#output\_abac\_trust\_statements) | Recommended trust-policy statements per eligible principal ARN (FR-013), as a JSON array to append<br/>to the principal's trust policy Statement list. Each element has the shape of<br/>verify/docs/persona-trust-statement.json ({"Sid", "Effect", "Principal", "Action", "Condition"}):<br/>AllowTagSessionFromTrustedSources (only when trusted\_tag\_sources is set), DenyMappedTagsFromOthers,<br/>NonTransitiveMappedTags, and DenyEligibilitySessionTag. The module never changes these principals. |
| <a name="output_attribute_mappings"></a> [attribute\_mappings](#output\_attribute\_mappings) | Access review of the tenant's attribute mappings (spec 004 FR-016), keyed by mapping: source (configured or generated), session tag key, label, tag value translation, zones, eligible principals, method, required session tags, the static dimensions, the attribute role ARN per label value (attribute\_role), and the reconciler function ARN (native\_grant). |
| <a name="output_catalog_ids"></a> [catalog\_ids](#output\_catalog\_ids) | Lake Formation catalog ID (<account>:s3tablescatalog/<bucket>) holding the tenant database, per zone. |
| <a name="output_compliance_monthly_cost"></a> [compliance\_monthly\_cost](#output\_compliance\_monthly\_cost) | Portion of the monthly estimate caused by the compliance designation (the tenant key). |
| <a name="output_dml_workgroup_name"></a> [dml\_workgroup\_name](#output\_dml\_workgroup\_name) | Name of the tenant DML workgroup for INSERT, UPDATE, DELETE, and MERGE, or null when dml\_workgroup\_enabled is off. |
| <a name="output_kms_key_arn"></a> [kms\_key\_arn](#output\_kms\_key\_arn) | Key encrypting the tenant's tables and results: the tenant key when designated, otherwise the platform key. |
| <a name="output_metadata_writer_tag_key"></a> [metadata\_writer\_tag\_key](#output\_metadata\_writer\_tag\_key) | LF-tag key stewards set to "yes" on the tables metadata writers may alter and drop; null without metadata writers. |
| <a name="output_monthly_cost_estimate"></a> [monthly\_cost\_estimate](#output\_monthly\_cost\_estimate) | Estimated idle monthly cost in USD of this tenant's resources. |
| <a name="output_namespaces"></a> [namespaces](#output\_namespaces) | Tenant namespace (Lake Formation database name) per zone. |
| <a name="output_persona_policy_json"></a> [persona\_policy\_json](#output\_persona\_policy\_json) | Least-privilege IAM policy JSON per persona, keyed <steward\|writer\|reader>/<key>. Attach to the persona roles; the module does not. |
| <a name="output_query_results_location"></a> [query\_results\_location](#output\_query\_results\_location) | S3 location of the tenant's query results. |
| <a name="output_shares"></a> [shares](#output\_shares) | Cross-account shares, keyed by share name: the consumer account, and per shared zone the catalog ID and database, plus the table label expression. Consumers create resource links to these and grant locally. |
| <a name="output_table_bucket_arns"></a> [table\_bucket\_arns](#output\_table\_bucket\_arns) | Table bucket ARN holding the tenant namespace, per zone: dedicated buckets, or the shared zone buckets. |
| <a name="output_tenant_tag_key"></a> [tenant\_tag\_key](#output\_tenant\_tag\_key) | The tenant-owned LF-tag key; its single value is member. |
| <a name="output_workgroup_name"></a> [workgroup\_name](#output\_workgroup\_name) | Name of the tenant Athena workgroup. |
<!-- END_TF_DOCS -->
