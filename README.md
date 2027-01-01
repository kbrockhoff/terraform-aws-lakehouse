# AWS Lakehouse Terraform Module

Terraform module that provisions a multi-tenant, Apache Iceberg-based lakehouse platform on AWS: S3 Tables
storage in data zones, the federated Lake Formation catalog, tag-based governed access down to columns, and a
query workgroup per tenant. It follows Brockhoff Cloud standards and integrates with the
`terraform-external-context` module for consistent naming and tagging.

Design principles for this module are recorded in [`.specify/memory/principles.md`](.specify/memory/principles.md).
The design and its verified deviations are in [`specs/001-governed-lakehouse/plan.md`](specs/001-governed-lakehouse/plan.md).

## Features

- **Multi-Tenant Platform**: each tenant is an S3 Tables namespace (a Lake Formation database) in every zone it
  uses, provisioned by `modules/tenant` from the platform's `tenants` map or standalone by a tenant pipeline
- **Data Zones**: raw, curated, and consumption (gold) table buckets with table maintenance and fail-closed access
- **Semantic Layer Ready**: consumption-only reader grants let an external semantic layer serve published data products
- **Open Table Catalog**: Apache Iceberg tables in the federated `s3tablescatalog`, queryable from Athena and other engines
- **Governed Access**: LF-tag access by tenant, zone, sensitivity, regulation, and domain on databases, tables, and
  columns, with delegated tenant stewards and row filters
- **Attribute-Based Access**: identity session tags, such as `Department`, select label values through attribute
  mappings, with per-user row filters and mappings generated from verified policies
- **Query Isolation**: an Athena workgroup per tenant with encrypted, isolated results, scan limits, and alarms, plus an opt-in DML workgroup for writers
- **Environment-Aware**: security, durability, monitoring, and cost defaults derived from `environment_type`
- **Encryption by Default**: a customer-managed KMS key created by default, or bring your own
- **Compliance-Ready**: SOC 2, HIPAA, PCI DSS, and GDPR support; dedicated keys and storage only for designated tenants
- **Cost Visibility**: idle monthly estimates for the platform and each tenant, compliance cost, and usage rates
- **Least-Privilege Deployment**: `modules/deployer` policies for the platform and for tenant pipelines

## Usage

The module is not yet published to the Terraform Registry. Reference it by Git source pinned to a release tag.

### Basic Example

```hcl
provider "aws" {}

# Cost estimation uses the AWS Price List API in us-east-1
provider "aws" {
  alias  = "pricing"
  region = "us-east-1"
}

module "lakehouse" {
  source = "git::https://github.com/kbrockhoff/terraform-aws-lakehouse.git?ref=vX.Y.Z"
  providers = {
    aws         = aws
    aws.pricing = aws.pricing
  }

  name_prefix      = "dev-usw2"
  environment_type = "Development"

  # Authoritative Lake Formation admins; must include the role running Terraform
  governance_config = {
    admin_principal_arns = ["arn:aws:iam::123456789012:role/lakehouse-deployer"]
  }

  tenants = {
    analytics = {
      owner       = "analytics-data@example.com"
      sensitivity = "internal"
    }
  }
}
```

After the first apply, run the [required one-time grants](#required-one-time-grants).

### More Examples

- [`examples/defaults`](examples/defaults): required inputs and one tenant
- [`examples/complete`](examples/complete): Production, three tenants (one HIPAA-designated), every persona type, a row filter
- [`examples/secondary`](examples/secondary): a second platform in an account whose catalog integration another deployment owns
- [`examples/standalone-tenant`](examples/standalone-tenant): a tenant applied by its own pipeline from the platform contract
- [`examples/deployer`](examples/deployer): the least-privilege deployer policies for both scopes

## Environment Type Configuration

`environment_type` sets resource defaults. Ephemeral, Development, and Testing are **Baseline**; UAT, Production, and
MissionCritical are **Enhanced**. `None` takes every value from the `*_config` inputs and does not enforce required
tags.

| Type | RPO | RTO | Writer `DROP` | Required tags enforced | Query results kept | Scan cutoff | Default table storage class |
|------|-----|-----|---------------|------------------------|--------------------|-------------|-----------------------------|
| `Ephemeral` | N/A | 48h | yes | no | 1 day | 10 GB | STANDARD |
| `Development` | 24h | 48h | yes | no | 7 days | 10 GB | STANDARD |
| `Testing` | 24h | 48h | yes | no | 7 days | 10 GB | STANDARD |
| `UAT` | 12h | 24h | no | yes | 30 days | 1 TB | INTELLIGENT_TIERING |
| `Production` | 1h | 4h | no | yes | 30 days | 1 TB | INTELLIGENT_TIERING |
| `MissionCritical` | 5m | 1h | no | yes | 30 days | 1 TB | INTELLIGENT_TIERING |

Override individual values with `query_config`, `storage_config`, `governance_config.writer_drop_enabled`, and
`alarms_config.scanned_bytes_threshold`; tenants can override their scan
cutoff and alarm threshold. The default table storage class is published in `platform_contract.effective`, but
AWS provider 6.x cannot yet set it on table buckets, so new tables use S3 Tables' default until it can.

## Tenancy Model

- **Tenant = namespace per zone.** A tenant is the namespace `<tenant>` in each zone's table bucket, which Lake
  Formation exposes as the database `<tenant>` in the catalog `s3tablescatalog/<bucket>`.
- **Two entry points, one implementation.** The platform applies `modules/tenant` for each `tenants` entry, or a
  tenant provisioning pipeline calls it standalone with its own state. See
  [`modules/tenant/README.md`](modules/tenant/README.md). Both entry points produce the same resources and validate
  identically.
- **Platform contract.** `platform_contract` is the versioned interface tenants consume: identifiers and effective
  settings only. Publish it through remote state or an SSM parameter (see the tenant README).
- **Shared or dedicated storage.** By default a tenant's namespaces sit in the shared zone buckets. Set
  `dedicated_storage = true` for a tenant that needs its own table quota per zone, or whose sensitivity ranks above
  `governance_config.shared_storage_classification`. Compliance-designated tenants always get dedicated buckets,
  their own KMS key, and their own results bucket.
- **Pipelines are platform-operated.** Creating a tenant's LF-tag and grants needs Lake Formation admin authority, so
  tenant pipelines run as data-lake admins under the `scope = "tenant"` deployer policy and are never handed to
  tenant-operated identities (FR-001a).

### Service quotas

| Quota | Default | Effect on tenant count |
|-------|---------|------------------------|
| Tables per table bucket | 10,000 | Shared across all tenants in a zone; large tenants set `dedicated_storage = true` |
| Table buckets per Region | 100 | 3 shared buckets, plus one per zone for each dedicated or designated tenant |
| LF-tag keys per account | check Service Quotas | One key per tenant, one per row-filtered reader, one per tenant with metadata writers, plus the platform's sensitivity, domain, zone, and per-regulation keys |
| Athena workgroups per account | check Service Quotas | One workgroup per tenant, two with `dml_workgroup_enabled` |

## Data Zones

| Zone | Holds | Personas normally granted |
|------|-------|---------------------------|
| `raw` | Landed source data | Ingestion writers, stewards |
| `curated` | Conformed, validated data | Transformation writers, stewards, analysts |
| `consumption` (gold) | Published data products | Product writers, stewards, the semantic layer, analysts |

Zones are an access boundary: every grant is limited to the zones listed on the persona (default: all of the
tenant's zones). The external semantic layer is a reader with `zones = ["consumption"]` in each tenant it serves.
Override the zones with `zones_config`.

## Access Control with LF-Tags

### Vocabulary

| Key | Values | Set by |
|-----|--------|--------|
| `<prefix>-tenant-<tenant>` | `member` | The tenant submodule, on its databases. Only platform admins can ASSOCIATE it |
| `<prefix>-zone` | the zones | The tenant submodule, on its databases. Only platform admins can ASSOCIATE it |
| `<prefix>-sensitivity` | `governance_config.sensitivity_values`, least to most sensitive | Databases (tenant ceiling), then pipelines and stewards |
| `<prefix>-reg-<regulation>` | `no`, `yes` | One key per `regulation_values` entry |
| `<prefix>-domain` | `governance_config.domain_values` | Databases (tenant domain), optionally tables |
| `<prefix>-tenant-<tenant>-rf-<reader>` | `no`, `yes` | The tenant submodule, one key per reader with `row_filters`: `no` on its databases, `yes` on the filtered tables. No persona can ASSOCIATE it |
| `<prefix>-tenant-<tenant>-meta` | `yes` | Stewards, on the tables the tenant's metadata writers may alter. Created only for tenants with `metadata_writers`; writers cannot ASSOCIATE it |

The `lf_tag_vocabulary` output lists the keys and values for pipelines.

### Fail-closed defaults

Each tenant database carries the tenant's most restrictive values: its sensitivity ceiling, `yes` for each of its
regulations, and its domain. New tables and columns inherit them, so a table nobody has labeled is visible only to
readers cleared for the ceiling and every one of the tenant's regulations.

### Grants per persona

Grants are account-level LF-tag policies; every expression includes `tenant = T` and `zone ∈ persona zones`.

| Persona | Databases | Tables | LF-tags |
|---------|-----------|--------|---------|
| Steward | `CREATE_TABLE`, `ALTER`, `DROP`, `DESCRIBE` (grantable) | all table permissions (grantable) | ASSOCIATE and grant within the tenant's label scope |
| Writer | `CREATE_TABLE`, `DESCRIBE` | `SELECT`, `INSERT`, `DELETE`, `ALTER`, `DESCRIBE`, plus `DROP` in Baseline | ASSOCIATE within the tenant's label scope |
| Reader | `DESCRIBE` | `SELECT`, `DESCRIBE` where sensitivity, each regulation, and optionally domain match | — |
| Metadata reader | `DESCRIBE` | `DESCRIBE` (the full schema, no data) | — |
| Metadata writer | `CREATE_TABLE`, `DESCRIBE` | `ALTER`, `DESCRIBE`, plus `DROP` in Baseline, only where `<prefix>-tenant-<tenant>-meta = yes` | — |

Metadata personas (`metadata_readers`, `metadata_writers`, each `{ principal_arn, zones }`) manage schemas without
reading data. A metadata writer reaches existing tables only after a steward tags them `-meta = yes`. Lake Formation
gives the creator of a table every permission on it, `SELECT` included and grantable, so a metadata writer can read
and share the tables it creates itself; when that matters, have a writer pipeline create tables and let the metadata
writer alter them. Tables a metadata writer creates inherit the database labels (fail closed) until a steward or
writer labels them.

Column-level control is built in: a reader sees only the columns whose labels fall within its expression. A
reader's `domains` list is an optional filter. Row filters (`row_filters`) are the only named-resource grants; they
need the table to exist, so add them after writers create it. Lake Formation combines a principal's grants, so a
filtered reader that also held its tag grant on the table would see every row. The module therefore labels each
filtered table `<prefix>-tenant-<tenant>-rf-<reader> = yes` and limits that reader's tag grant to tables labeled `no`
(the database default): the reader reaches a filtered table only through its filter, and other readers are
unaffected. Because grants combine per principal, every reader entry that shares the filtered reader's
`principal_arn` gets the same limit, and a filtered reader's principal may not also be a writer or steward of the
tenant (their unfiltered SELECT would bypass the filter; validation rejects it). The module outputs least-privilege IAM policy
documents per persona (`persona_policy_json`) but never attaches them.

### Steward runbook

- Correct a label: `aws lakeformation add-lf-tags-to-resource` on the table or columns, then recompute the table's
  roll-up (see the contract below).
- Grant within the tenant: `aws lakeformation grant-permissions` with an LF-tag expression that includes
  `<prefix>-tenant-<tenant> = member`. Lake Formation rejects anything outside the steward's tenant.
- Open a table to the tenant's metadata writers: add `<prefix>-tenant-<tenant>-meta = yes` to the table; remove it
  to close the table again.
- Every label change and grant is recorded in CloudTrail (`AddLFTagsToResource`, `GrantPermissions`).

## Labeling and Roll-Up Contract

Writer pipelines (and stewards correcting labels) must, whenever they create a table or change its schema:

1. Label **every column** with sensitivity and every `reg-*` key (and optionally domain). Explicit column labels stop
   a raised table label from cascading to the columns.
2. Set the table's sensitivity to the highest column value, and each `reg-*` to `yes` if any column is `yes`.
3. Apply the table labels. On a schema change, label the new columns and recompute.

AWS CLI:

```bash
CATALOG="${ACCOUNT}:s3tablescatalog/<prefix>-curated"
aws lakeformation add-lf-tags-to-resource \
  --resource "{\"TableWithColumns\":{\"CatalogId\":\"${CATALOG}\",\"DatabaseName\":\"sales\",\"Name\":\"customers\",\"ColumnNames\":[\"email\"]}}" \
  --lf-tags '[{"TagKey":"<prefix>-sensitivity","TagValues":["confidential"]},{"TagKey":"<prefix>-reg-gdpr","TagValues":["yes"]}]'
aws lakeformation add-lf-tags-to-resource \
  --resource "{\"Table\":{\"CatalogId\":\"${CATALOG}\",\"DatabaseName\":\"sales\",\"Name\":\"customers\"}}" \
  --lf-tags '[{"TagKey":"<prefix>-sensitivity","TagValues":["confidential"]},{"TagKey":"<prefix>-reg-gdpr","TagValues":["yes"]}]'
```

boto3:

```python
import boto3

lf = boto3.client("lakeformation")
ORDER = ["public", "internal", "confidential", "restricted"]  # lf_tag_vocabulary.sensitivity.values


def label(catalog, db, table, columns, prefix, regulations):
    """columns: {name: {"sensitivity": str, "regs": set[str]}}"""
    for name, c in columns.items():
        tags = [{"TagKey": f"{prefix}-sensitivity", "TagValues": [c["sensitivity"]]}]
        tags += [{"TagKey": f"{prefix}-reg-{r}", "TagValues": ["yes" if r in c["regs"] else "no"]} for r in regulations]
        lf.add_lf_tags_to_resource(
            Resource={"TableWithColumns": {"CatalogId": catalog, "DatabaseName": db, "Name": table, "ColumnNames": [name]}},
            LFTags=tags,
        )
    top = max((c["sensitivity"] for c in columns.values()), key=ORDER.index)
    table_tags = [{"TagKey": f"{prefix}-sensitivity", "TagValues": [top]}]
    table_tags += [
        {"TagKey": f"{prefix}-reg-{r}", "TagValues": ["yes" if any(r in c["regs"] for c in columns.values()) else "no"]}
        for r in regulations
    ]
    lf.add_lf_tags_to_resource(Resource={"Table": {"CatalogId": catalog, "DatabaseName": db, "Name": table}}, LFTags=table_tags)
```

Lake Formation does not enforce the roll-up, and the module does not detect drift.

## Attribute Mappings

Attribute mappings let a tenant drive access from identity session tags instead of one persona per
label value (spec 004). An identity provider asserts a tag at sign-in, such as `Department=Finance`;
a mapping translates its values into platform label values, and the session reads the tenant's data
carrying those labels. Each tenant declares mappings in `tenants[*].attribute_mappings`, or receives
generated ones through `abac_attribute_mappings` (see [Generated Mappings](#generated-mappings)).

```hcl
tenants = {
  finance = {
    # ...
    attribute_mappings = {
      department = {
        session_tag_key = "Department"
        label           = "domain"
        values = {
          Finance = ["finance"]
          FinOps  = ["finance", "operations"]
        }
        zones               = ["consumption"]
        eligible_principals = ["arn:aws:iam::111122223333:role/finance-analyst"]
        sensitivity_values  = ["public", "internal"]
        trusted_tag_sources = ["arn:aws:iam::111122223333:saml-provider/corporate-idp"]
        # Optional: every listed tag must be present with a listed value
        require_session_tags = { Employment = ["Employee"] }
      }
    }
  }
}
```

A `finance-analyst` session tagged `Department=Finance` then reads the tenant's consumption tables
labeled `domain = finance`, up to `internal` sensitivity; `FinOps` adds `operations`. No per-domain
role exists. `label` can be `domain`, `sensitivity`, or `regulation`; the zone and tenant labels can
never be driven by tags, so tenant isolation never depends on a session tag.

### Methods

| | `native_grant` (default) | `attribute_role` |
|---|---|---|
| How | A reconciler Lambda grants `SELECT` on the tenant's named tables and columns whose labels match, to `<account>:IAMPrincipals`, with a condition on the session's principal tags | One IAM role per translated label value, holding that value's normal LF-tag grants; eligible sessions assume it |
| Assumption step | None: the identity keeps its own role | The session assumes the attribute role; a source identity set at federation carries through for audit |
| Compute | A Lambda per tenant, triggered by catalog and LF-tag changes and a schedule | None |
| New or relabeled tables | Re-derived within 5 minutes (observed 19 s) | Covered at once by the LF-tag grants |
| Row filters, describe-only | Row filters only | Describe-only only |

Changing `method` is a configuration change: the same apply removes the old method's grants and
roles. The sandbox verified that both methods show the same tables and columns for the same session
(`abac-equivalence-*` cases).

### Fail-closed rules

- A missing, unmapped, or malformed tag value grants nothing; tag values match exactly (case-sensitive).
- A session missing a `require_session_tags` key, or carrying an unlisted value, gains nothing from the mapping.
- Mappings only grant read access (`SELECT`, or `DESCRIBE` with `access = "describe"`): never write, alter,
  label, or grant.
- Columns above `sensitivity_values` or with regulations the mapping does not list stay hidden, as for a static reader.
- If the reconciler fails, no new access is granted; access removal completes when it recovers. Its errors
  and dead-letter queue raise alarms (`modules/abac-reconciler`).

### Eligibility

Only `eligible_principals` (IAM role or user ARNs, no wildcards) gain anything from a mapping:

- **`native_grant`**: every condition also requires the reserved principal tag
  `lakehouse:abac-eligible:<tenant> = true`. Lake Formation conditions cannot name the caller's ARN, so
  operators tag each eligible role with it (the `abac_eligibility_tags` output gives the key). The
  `abac_eligible_check` warns at plan when an eligible role lacks the tag or the trust statements.
  The tag is per tenant, not per mapping: a principal eligible for one native mapping satisfies every
  native mapping of the tenant whose session tags it carries. Its trust statements therefore protect
  the keys of all the tenant's native mappings.
- **`attribute_role`**: the attribute role's trust names the eligible principals and requires the mapped
  tag value.

### Row filters

A read `native_grant` mapping may add a per-user row filter:

```hcl
row_filter = {
  expression = "employee_id = ${context.iam.EmployeeId}"
  columns    = { employee_id = "string" }
}
```

In HCL, write `$${context.iam.EmployeeId}` so Terraform leaves the placeholder for Lake Formation.
Write it unquoted: a quoted placeholder is compared as literal text, and the plan rejects it. The
filter applies to every table the mapping reaches in its zones:

- a session without the referenced tag reads no rows;
- a table without the filter's column is denied outright;
- the filter binds every native-eligible principal of the tenant, because eligibility is per tenant;
- Lake Formation unions row filters per principal, so the plan fails when a native mapping shares a zone with a
  row-filtered mapping but has a different filter, or when a static reader is a native eligible principal;
- the reconciler makes a filtered mapping's grants only after its filter is attached, and withholds them
  while it is not.

Row filters need the AWS CLI where the tenant is applied; see
[S3 Tables Catalog](#s3-tables-catalog) for the requirement.

### Describe-only mappings

`access = "describe"` with `method = "attribute_role"` exposes the matching databases' and tables'
metadata and denies every read. `native_grant` cannot offer it: Lake Formation rejects a conditioned
`DESCRIBE` on a named table.

### Limits

- At most 20 mappings per tenant.
- `attribute_role` creates one IAM role per translated label value. `abac_config.role_budget` (default 1,000,
  the default IAM role quota) caps the total across tenants; raise the quota before raising the budget.
- An attribute-role trust policy must fit `abac_config.trust_policy_max_chars` (default 2,048, the default IAM
  quota; at most 4,096 with a quota increase). Split a mapping whose trust is too long.
- Attribute-role sessions last at most 1 hour in UAT, Production, and MissionCritical, and 12 hours
  elsewhere (`abac_config.session_duration_seconds` overrides).

`account_settings_config.data_lake.authorized_session_tag_values` stays empty: it only applies to
third-party engine integrations such as Amazon EMR, and neither method needs it (FR-014).

### Trusted Session Tag Prerequisites

Tags drive access only if nobody but the identity provider can set them. Operators must have these
in place before a mapping grants anything (FR-013):

1. **The identity provider emits the mapped keys**, the `require_session_tags` keys, and any key a row filter
   reads, as session tags at federation.
2. **Each eligible role carries the trust statements** from the `abac_trust_statements` output (keyed by
   tenant, then role ARN: a JSON array to append to the role's trust policy). They:
   - allow `sts:TagSession` with those keys only from the mapping's `trusted_tag_sources`;
   - deny them from anyone else, including the role itself through role chaining;
   - deny marking them transitive;
   - deny setting `lakehouse:abac-eligible:*` as a session tag.
3. **An SCP denying `sts:TagSession` with `lakehouse:*` keys is required**, not optional. The sandbox showed
   that any role whose trust allows unrestricted `sts:TagSession` can otherwise set
   `lakehouse:abac-eligible:<tenant> = true` on its own session and pass the native conditions. Limit
   `iam:TagRole` and `iam:UntagRole` on that key to the deployment pipeline too:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {
         "Sid": "DenyLakehouseSessionTags",
         "Effect": "Deny",
         "Action": "sts:TagSession",
         "Resource": "*",
         "Condition": { "ForAnyValue:StringLike": { "aws:TagKeys": "lakehouse:*" } }
       },
       {
         "Sid": "LimitEligibilityRoleTags",
         "Effect": "Deny",
         "Action": ["iam:TagRole", "iam:UntagRole"],
         "Resource": "*",
         "Condition": {
           "ForAnyValue:StringLike": { "aws:TagKeys": "lakehouse:abac-eligible:*" },
           "ArnNotLike": { "aws:PrincipalArn": "arn:aws:iam::*:role/<pipeline-role>" }
         }
       }
     ]
   }
   ```

4. **Recommended**: an SCP denying `sts:TagSession` with the mapped keys outside the identity provider's path,
   as defense in depth for roles outside `eligible_principals`. The module does not deploy SCPs.
5. **Mapped keys are never transitive.** A chained session does not inherit them, so a role cannot pass
   its tags on to another.

### Generated Mappings

A policy compiler can write mappings from a verified policy, for example authorization-aidlc-tools
(`translate lakehouse-abac`), which emits `tenants/<tenant>.abac.auto.tfvars.json`:

```json
{
  "abac_attribute_mappings": {
    "sales": {
      "privacy_regulation": {
        "session_tag_key": "PrivacyTraining",
        "label": "regulation",
        "values": { "GDPR": ["gdpr"] },
        "zones": ["curated"],
        "eligible_principals": ["arn:aws:iam::111122223333:role/sales-privacy-analyst"],
        "sensitivity_values": ["public", "internal", "confidential"],
        "trusted_tag_sources": ["arn:aws:iam::111122223333:saml-provider/corporate-idp"],
        "require_session_tags": { "Employment": ["Employee"] }
      }
    }
  }
}
```

The shape is the same object as `tenants[*].attribute_mappings`, keyed by tenant, then mapping name.
`method` defaults to `native_grant`. A mapping name must not appear both in the tenant's
`attribute_mappings` and in the generated input.

Terraform auto-loads `*.auto.tfvars.json` only from the root directory and does not merge one variable
across files, so with several tenant files, load them in a `locals` block:

```hcl
locals {
  abac_files = fileset("${path.root}/tenants", "*.abac.auto.tfvars.json")
  abac_attribute_mappings = merge([
    for f in local.abac_files : jsondecode(file("${path.root}/tenants/${f}")).abac_attribute_mappings
  ]...)
}

module "lakehouse" {
  # ...
  abac_attribute_mappings = local.abac_attribute_mappings
}
```

A standalone tenant pipeline passes its one file with `-var-file=tenants/<tenant>.abac.auto.tfvars.json`
to `modules/tenant`. Verify the compiler's attestation for each file before `terraform plan`, and never
edit the files by hand: regenerate them from the policy. The `attribute_mappings` output marks each
mapping as hand-written or generated for access reviews (FR-016).

## Account-Level Integration Ownership

The catalog integration (`modules/catalog-integration`) is an account and Region singleton: the Lake Formation
data-access role and the `bucket/*` registration. The federated `s3tablescatalog` belongs to the account settings
(see [S3 Tables Catalog](#s3-tables-catalog)).

- Exactly one deployment per account and Region keeps `catalog_integration_config.enabled = true`.
- Secondary deployments set `enabled = false` and pass the owner's `data_access_role_arn` output (see
  [`examples/secondary`](examples/secondary)).

## Account Settings Ownership

The account-wide Lake Formation and Glue Data Catalog settings live in `modules/account-settings`: the data-lake
settings, catalog metadata encryption with its dedicated key, the optional catalog resource policy, and the
federated `s3tablescatalog`.
`account_settings_config.owner` says whether this deployment manages them. Exactly one deployment per account and
Region sets it to `true`. When it is null, it follows `catalog_integration_config.enabled`.

The data-lake settings are **authoritative**: admins not in `governance_config.admin_principal_arns` (plus
`studio_config.integration_principal_arns`) are removed, including console-added ones, and the default
`IAM_ALLOWED_PRINCIPALS` permissions are cleared. List the deploying role, every secondary deployment's role, and
every tenant pipeline role. Read-only admins are authoritative in the same way
(`governance_config.read_only_admin_principal_arns`).

| `owner` | `catalog_integration_config.enabled` | Behavior |
| ------- | ------------------------------------ | -------- |
| `true`  | `true`  | The default single-deployment owner: manages the settings and the integration. |
| `true`  | `false` | Manages the settings; another deployment owns the integration. List that deployment's role as an admin. |
| `false` | `true`  | Owns the integration only; `terraform_data.settings_guard` checks the live settings at plan time. |
| `false` | `false` | A secondary deployment, with the same guard. |

On a non-owner deployment, owner-only inputs (`cross_account_version`, `data_lake`, `catalog_encryption`,
`catalog_resource_policy`, `permissions_boundary_arn`, `s3tables_catalog`) must keep their defaults, and each guard
failure names the owner deployment as the place to fix it. The guard checks that the deployer and the studio
principals are already admins, that catalog encryption is on, and, when tenants declare `shares`, that the
cross-account version is at least 4.

### Handing over ownership

Destroying the settings resources is **not** a no-op. Destroying the encryption settings resets the catalog to
`DISABLED`, and destroying the data-lake settings empties the admin list (sandbox-verified). To hand over ownership
without touching the live settings:

1. In the new owner, set `owner = true` with the same admins, key, and key-access mode, and import the settings, or
   let its first apply overwrite them with identical values.
2. In the old owner, set `owner = false` and add a `removed` block so Terraform forgets the settings without
   destroying them:

   ```hcl
   removed {
     from = module.lakehouse.module.account_settings[0]
     lifecycle {
       destroy = false
     }
   }
   ```

3. Apply the old owner and confirm that the plan shows no destroy for `module.account_settings`.

The catalog key and the catalog-encryption role are removed from state the same way and stay in place. The new
owner passes the key as `catalog_encryption.kms_key_arn` and adds its `required_catalog_kms_key_policy_json` output
to the key policy before its first apply, so its own catalog-encryption role can use the key. `s3tablescatalog` needs
nothing: it is never in state, and the new owner finds it and leaves it unchanged.

## S3 Tables Catalog

Every deployment in an account and Region shares one federated catalog, `s3tablescatalog`, over all the account's
table buckets. The account-settings owner makes sure it exists:

- **Created first, only when missing.** At apply time, before the deployment creates or changes any other
  resource, `terraform_data.s3tables_catalog` (root `catalog.tf`) runs `scripts/ensure-s3tables-catalog.sh`:
  - when `aws glue get-catalog` finds the catalog, it leaves it exactly as it is;
  - otherwise it runs `aws glue create-catalog`, federated over `bucket/*` with connection `aws:s3tables`, empty
    default permissions for new databases and tables, the common tags, and
    `account_settings_config.s3tables_catalog.allow_full_table_external_data_access`.

  Terraform can't test for the catalog at plan time, so the check runs at apply time and the catalog is not in
  Terraform state.
- **Never deleted.** No destroy, owner hand-over, Ephemeral teardown, or upgrade deletes the catalog. Deleting it
  would drop every grant on it and every bucket catalog under it, for all deployments in the account. The deployer
  policy denies `glue:DeleteCatalog` on it.
- **Not reconciled.** An existing catalog is never updated, so changing `allow_full_table_external_data_access`
  later has no effect on it. Plans show no drift for the catalog. The `lfverify` check `admin-s3tables-catalog`
  (`auditor-s3tables-catalog` in probe mode) reports its attributes.
- **Full-table external access (default `true`).** Third-party engines get credentials without session tags when the
  caller has full table access. Set it to `false` before the catalog is first created if no such engine (for
  example an IAM-based SageMaker Unified Studio domain) needs it.

**Requirements where the owner is applied**: AWS CLI v2 and bash. The script uses the environment's AWS
credentials and the deployment's Region, not Terraform's provider configuration, so a provider `assume_role` does
not carry over. The script refuses to act unless the credentials belong to the deployment's account.

**Requirements for native row filters (spec 004)**: a `native_grant` attribute mapping with `row_filter` needs the
same AWS CLI v2, bash, and environment credentials wherever the tenant is applied. Neither the AWS provider nor awscc
can grant `CREATE_RLS_POLICY`, so `terraform_data.abac_reconciler_rls` in the tenant module grants the reconciler that
right and `MANAGE_TAG_POLICY` on the tenant and zone tag values through the CLI, and revokes them at destroy. The
credentials must be a Lake Formation data-lake admin in the deployment's account; the script refuses any other account.

**Upgrading** from a version whose `modules/catalog-integration` created the catalog: a `removed` block forgets
`aws_glue_catalog.s3tables` without deleting it. The plan reports it as "will no longer be managed by Terraform, but
will not be destroyed", and the next step finds the catalog and leaves it unchanged. Move
`catalog_integration_config.allow_full_table_external_data_access`, if set, to
`account_settings_config.s3tables_catalog`; the old attribute no longer exists and is ignored. **Check this before
upgrading**: Terraform drops the unknown attribute without an error, so a leftover
`catalog_integration_config.allow_full_table_external_data_access = false` falls back to the new setting's default,
`true`, in an account where the owner still has to create `s3tablescatalog`. An existing catalog is never changed.

## Catalog Metadata Encryption

The owner encrypts Glue Data Catalog metadata at rest, and connection passwords, with a **dedicated** catalog key.
The key is never the platform or a tenant key (a plan-time check rejects both). `catalog_encryption.kms_key_arn`
supplies an existing key; empty creates one. Encryption covers Glue-native objects only: `s3tablescatalog`
metadata is protected by the table bucket keys.

- **Key-access mode** (`catalog_encryption.key_access_mode`):
  - `service_role` (default): Glue uses one module-created role (`SSE-KMS-WITH-SERVICE-ROLE`), so callers need no
    key permissions. Its trust uses `aws:SourceAccount` only; Glue supplies no source ARN, and adding one breaks
    every catalog call.
  - `per_caller`: every caller needs `kms:Decrypt` and `kms:GenerateDataKey` on the key, and appears in key-use
    audit records. Add callers with `catalog_encryption.additional_key_user_arns`. Platform tenants' native
    `eligible_principals` are added automatically, and their attribute roles through an `aws:PrincipalArn` pattern
    (`<prefix>-<tenant>-abac-*`). A standalone tenant's ABAC identities must be added by hand.

  Switching modes is one apply and replaces no Lake Formation grant.
- **Latency**: each lookup of an object written under encryption pays a KMS decrypt, about +52 ms in service-role
  mode and +34 ms per-caller in the sandbox. Unencrypted objects keep baseline latency.
- **Key protection**: the key policy denies `ScheduleKeyDeletion` and `DisableKey` to everyone except
  `catalog_encryption.key_deletion_principal_arns`. Empty makes the protection absolute, because encrypted metadata
  outlives the settings. Ephemeral environments that own the settings should pass a long-lived key: teardown cannot
  delete the key, and a `check` warns when an Ephemeral owner creates one.
- **Changing the key** after installation is rejected outside Ephemeral environments.

### Migrating catalog encryption

Encryption is not retroactive. Enabling it, or changing the key, covers only objects written afterwards. Objects
written earlier stay as they were, and disabling encryption leaves encrypted objects encrypted.

- **Already encrypted with another key**: outside Ephemeral environments the owner rejects a live key other than the
  configured one, including the AWS managed `aws/glue` key. Service-role mode would also make `aws/glue` objects
  inaccessible. To adopt such an account, set catalog encryption to `DISABLED` outside Terraform (existing objects
  stay readable with their old key), apply the owner in `per_caller` mode, re-encrypt (below), then switch to
  `service_role`.
- **Asynchronous enablement**: the first apply waits about 20 seconds for the new role to propagate before Glue
  accepts it.
- **Re-encrypting existing objects**: rewrite each platform database and table with its unchanged definition, so
  Glue writes it again under the current key:

  ```sh
  aws glue get-database --name <db> --query 'Database.{Name:Name,Description:Description,Parameters:Parameters,LocationUri:LocationUri,CreateTableDefaultPermissions:CreateTableDefaultPermissions}' > db.json
  aws glue update-database --name <db> --database-input file://db.json
  # Per table: strip the read-only fields (DatabaseName, CreateTime, UpdateTime, CreatedBy,
  # IsRegisteredWithLakeFormation, CatalogId, VersionId, FederatedTable) from get-table output first
  aws glue update-table --database-name <db> --table-input file://table.json
  ```

## SageMaker Unified Studio

Set `studio_config.enabled = true` and list the studio roles in `studio_config.integration_principal_arns`. The owner
makes them data-lake admins so the studio can fulfill subscriptions; non-owners check that they already are. The
module creates no studio resources. List:

- the blueprint provisioning role, `AmazonSageMakerProvisioning-<account>`;
- the domain manage-access role, `AmazonSageMakerManageAccess-<region>-<domain_id>`;
- for IAM-based domains, the domain execution role.

A deployed domain adds the first two as admins itself; omitting them here removes them on the next apply.

Some studio features need account-wide settings that weaken Lake Formation enforcement for external engines. They stay
off unless set explicitly in the owner's `account_settings_config.data_lake`:

- **IAM-based domains**: `allow_full_table_external_data_access = true`. Third-party engines then get credentials
  without session tags whenever the caller has full table access.
- **EMR fine-grained access**: `allow_external_data_filtering = true`, the EMR accounts in
  `external_data_filtering_allow_list`, and `authorized_session_tag_values = ["Amazon EMR"]`. EMR clusters in those
  accounts then enforce Lake Formation filters themselves, so a compromised cluster can read unfiltered data.

## Identity Center Integration

The owner can connect Lake Formation to an existing IAM Identity Center instance, so data permissions can be granted to
Identity Center users and groups, and query engines that use trusted identity propagation act as those users. It is off
by default:

```hcl
account_settings_config = {
  identity_center = {
    enabled      = true
    instance_arn = "arn:aws:sso:::instance/ssoins-0123456789abcdef"
  }
}
```

- **Prerequisites**: the Identity Center instance (organization or account instance), its identity source, and its users
  and groups already exist. The module only creates the Lake Formation integration, which creates an Identity Center
  application for this account's catalog. Output `identity_center_application_arn` is its ARN.
- **Deployer permissions**: set `identity_center_instance_arn` on the platform `modules/deployer` policy. It adds the
  Lake Formation integration actions and the Identity Center application actions, scoped to that instance, its
  applications, and the Lake Formation application provider. Lake Formation calls Identity Center with the
  deployer's credentials, and the application belongs to the instance's account (often the management account).
- **Reading it**: `DescribeLakeFormationIdentityCenterConfiguration` also needs `sso:DescribeApplication` on the
  instance's applications.
- **Owner only**: a non-owner deployment rejects any non-default `identity_center` value.
- **Turning it off deletes the integration** on the next apply. Permissions granted to Identity Center users and groups
  then stop working, and engines using trusted identity propagation lose access through it.
- **An existing integration**: Lake Formation allows one per catalog, so the create fails while one created outside the
  module exists. Adopt it with an `import` block in your root module, using the account ID as the ID:

  ```hcl
  import {
    to = module.lakehouse.module.account_settings[0].aws_lakeformation_identity_center_configuration.this[0]
    id = "123456789012"
  }
  ```
- **Not configured**: external filtering targets, cross-account share recipients, and Identity Center settings on
  Athena workgroups. The provider cannot set the first two. Tenant persona inputs still take IAM role and user ARNs
  only.

## Cross-Account Sharing

Tenants share consumption data read-only with other accounts in the same Region, through Lake Formation LF-tag grants
on cross-account version 4 (`account_settings_config.cross_account_version`, the default).

- **Approved accounts**: `sharing_config.consumer_accounts`, keyed by account ID with a `purpose`. A tenant can share
  only with these accounts, never with its own. Removing an account that a share still references fails the plan.
- **Tenant shares**: each tenant's `shares` map names the consumer account, the zones (default `consumption`), and the
  sensitivity values, regulations, and domains to share. Regulated data is excluded unless listed, and row-filtered
  tables are never shared. A compliance-designated tenant must set `compliance_acknowledged = true`.
- **What the consumer gets**: `DESCRIBE` on the database and `DESCRIBE`/`SELECT` on matching tables, each with grant
  option. So the consumer can re-grant by tag, it also gets `DESCRIBE` (with grant option) on the tag keys in the
  expression:
  - the tenant grants its own keys (its tenant key and row-filter exclusion keys);
  - the platform grants its keys (zone, sensitivity, regulations, domain) with every value, once per approved
    account, so tenants sharing with the same account never revoke each other's tag visibility.

  No key grant is needed. A tenant has at most one share per consumer account; widen that share instead of adding
  a second.
- **Consumer onboarding**, using the `tenants[<name>].shares` output (consumer account, catalog IDs, databases, and
  label expression):
  1. Accounts outside the organization (`outside_organization = true`) accept the AWS RAM invitation.
  2. A consumer data-lake admin creates a resource link to each shared database.
  3. The admin grants local principals `DESCRIBE` on the link and `SELECT` on the shared tables (by name, or by the
     shared tag expression).
- **Revocation**: remove the share and apply. Consumer access stops within 15 minutes (the sandbox observed it within
  30 seconds). Remove the account from `sharing_config` only after no tenant share references it.

## Direct Storage Access

Every zone table bucket, and every designated tenant's bucket, carries a `DenyDirectTableAccess` statement. It denies
table data and metadata-location calls (`s3tables:GetTableData`, `PutTableData`, `GetTableMetadataLocation`, and so
on) to every principal except:

- the Lake Formation data-access role, which vends governed credentials;
- AWS service principals (S3 Tables maintenance keeps working; verified in the sandbox);
- `governance_config.direct_access_exempt_principal_arns`, for break-glass or migration roles.

This closes the bypass where a role with `s3tables:*` reads table files without Lake Formation. Roles outside these
buckets' policies, in other accounts or through other buckets, are not covered. As defense in depth, an organization
SCP that denies the same actions outside the exempt roles is recommended. The module does not create it.

## Catalog Resource Policy

LF-tag sharing on cross-account version 4 needs **no** Glue catalog resource policy, so none is created by default.
`catalog_resource_policy.enabled` adds one with the `glue:ShareResource` statement for RAM, `EnableHybrid = TRUE`,
and only the Deny statements you supply in `deny_policy_jsons`.

Before enabling sharing, check for an existing policy (`aws glue get-resource-policy`). An unmanaged policy that lacks
the RAM statement breaks every share, and Terraform cannot read the policy at plan time. The `lfverify` check
`admin-catalog-resource-policy` reports it.

## Audit Trail Prerequisites

The module creates no CloudTrail trail. Configure one in the account with:

- management events for `lakeformation` (including stewards' `GrantPermissions` and `AddLFTagsToResource`), `glue`,
  `s3tables`, and `athena`;
- data events for `AWS::S3Tables::Table`;
- retention of at least 90 days, or at least 1 year when any tenant is designated.

With attribute mappings (spec 004, FR-015), also keep the STS management events that carry the
session tags: `AssumeRoleWithSAML` and `AssumeRoleWithWebIdentity` (the tags in
`requestParameters.principalTags`), and `AssumeRole` for attribute roles. Lake Formation logs each data
access as `GetDataAccess` under the session's access key, so a CloudTrail Lake query correlates
the two by `accessKeyId`:

```sql
SELECT d.eventTime, d.userIdentity.arn, d.requestParameters, s.requestParameters AS session_tags
FROM <event-data-store-id> d
JOIN <event-data-store-id> s
  ON d.userIdentity.accessKeyId = json_extract_scalar(element_at(s.responseElements, 'credentials'), '$.accessKeyId')
WHERE d.eventSource = 'lakeformation.amazonaws.com' AND d.eventName = 'GetDataAccess'
  AND s.eventSource = 'sts.amazonaws.com'
  AND s.eventName IN ('AssumeRoleWithSAML', 'AssumeRoleWithWebIdentity', 'AssumeRole')
  AND d.eventTime > '2027-01-01 00:00:00'
```

Adapt it to your event data store; the harness (`abac-*-audit` cases) checks the same link between
the session and its data access.

## Table Maintenance

- Unreferenced-file removal is configured on every table bucket from the environment defaults.
- Compaction and snapshot management are per-table S3 Tables settings; the module creates no tables, so tables keep
  the S3 Tables defaults (compaction on; at least 1 snapshot, 120-hour maximum age). Writers must not disable them.
- **GDPR erasure:** delete the subject's rows in every zone (Iceberg `DELETE`), then rebuild or re-run the
  consumption data products that derived from them. Deleted data leaves storage once its snapshots expire (up to
  5 days) and the unreferenced and noncurrent windows pass (3 and 7 days in Enhanced): about 15 days in total.

## Compliance Designation

Set `compliance_frameworks` (`SOC2`, `HIPAA`, `PCI_DSS`) on a tenant to designate it. A designated tenant gets
dedicated table buckets, its own KMS key, and its own results bucket; their cost is
reported as `compliance_monthly_cost`. A tenant with the `hipaa` or `pci_dss` regulation must carry the matching
designation. A `regulated_data_in_baseline` check warns when a designated tenant runs in a Baseline environment.

## Tags

`tags` go on every resource; `data_tags` go only on resources containing data-at-rest (the S3 and S3 Tables buckets),
not on KMS keys. The module adds only `Name` (on some resources), `ModuleName`, `ModuleVersion`, and `ModuleEnvType`; any other tag, such as a
cost center or data owner, must come from `tags` or `data_tags`.

## KMS Key Policies

Every key the module creates (platform, catalog metadata, and designated-tenant keys) is administered only by
`encryption_config.key_administrator_arns`. The account-wide statement is read-only (`kms:Describe*`, `kms:Get*`,
`kms:List*`), so an IAM policy alone cannot administer a key. The scoped exceptions below still delegate specific key
use to the account; each is limited by service, encryption context, or exact principal ARN.

- **Required**: a deployment that creates any key must set `key_administrator_arns`, and the plan fails unless the
  deploying role is listed and every entry is in this account. List every role that applies the platform or a
  standalone tenant (developers, CI, break-glass) as stable role ARNs. The list is never derived from the session,
  so applying from another listed role leaves the policies unchanged.
- **Keep at least two administrators.** If every listed role is deleted, the keys can only be recovered through
  AWS Support. IAM Identity Center permission-set roles are recreated with a new suffix when the permission set is
  reprovisioned, so prefer a long-lived role, or list a break-glass role alongside them.
- **Handing over to a new role**: KMS authorizes a policy update against the policy already installed, so a role
  that isn't on it can't add itself, even when it is in your configuration. With old role A and new role B:
  1. as A, add B to `key_administrator_arns` and apply;
  2. as B, apply once to confirm B can manage the keys;
  3. remove A from the list and apply (as B).

  Retire A only after step 2. If every listed role is gone, the account root can't repair the policies, because it
  can only read them; only AWS Support can.
- **What administrators can do**: manage the key (policy, rotation, aliases, tags, deletion). The statement grants no
  encrypt, decrypt, or `CreateGrant`, but `kms:PutKeyPolicy` lets an administrator rewrite the policy, including
  granting itself key use. Treat administrators as trusted policy editors, not as a role that can never read data.
  They must belong to this account (`aws:PrincipalAccount`). A deleted administrator role makes KMS reject every
  policy update until it is removed from the list.
- **Tenant keys** use the platform's list from the platform contract. A standalone tenant pipeline role must be on
  it, and a contract published before key administrators existed must be republished first.
- **Account-delegated exceptions**. These statements use the account root as principal, so the caller also needs the
  permission in its IAM policy, and each is narrowed by its conditions:

  | Key | Statement | Grants | Limited to |
  |---|---|---|---|
  | Platform, tenant | `AllowAthenaResults` | `kms:Decrypt`, `kms:GenerateDataKey` | calls through S3 on S3 buckets named with `name_prefix` (platform key) or the tenant's results bucket (tenant key), by encryption context; never table storage |
  | Platform, tenant | `AllowAthenaService` | `kms:Decrypt`, `kms:GenerateDataKey` | calls through Athena itself, which never decrypts table data directly |
  | Platform, tenant | `AllowDirectAccessExemptions` | `kms:Decrypt`, `kms:GenerateDataKey` | `direct_access_exempt_principal_arns`, through S3 Tables or S3, on the module's table buckets (encryption context) |
  | Catalog | `AllowGlueCatalogEncryption` | `kms:CreateGrant` | grants for AWS resources, for this account's catalog |
  | Catalog | `KeyDeletionBreakGlass` | schedule or cancel deletion, disable, enable | `catalog_encryption.key_deletion_principal_arns` |
  | Catalog | `AllowConnectionPasswordEncryption` | `kms:Encrypt` | `catalog_encryption.connection_writer_arns`, through Glue |

  The ARN-scoped ones match `aws:PrincipalArn` instead of naming the roles as principals: KMS rejects a policy that
  names a deleted role, so a retired exempt, break-glass, or writer role never blocks an unrelated policy update.
  They must be in this account.
- **Break-glass deletion** of the catalog key: `catalog_encryption.key_deletion_principal_arns` may schedule
  deletion of, or disable, the key, which `ProtectCatalogKey` denies to everyone else. They don't need to be key
  administrators, but need the actions in IAM.
- **Glue connections with passwords**: the catalog key also encrypts connection passwords, and Glue encrypts them
  with the caller's own `kms:Encrypt`. List the roles that create or update such connections in
  `catalog_encryption.connection_writer_arns` (both key-access modes). Roles that read plain passwords, and jobs
  that use the connections, need key use of their own in the policy; the module grants none.
- **Everything else** is limited to the service principals and roles each policy names. In particular, only
  CloudWatch alarms can publish to the encrypted alarm topic: another publisher needs a key policy that names it, so
  use a topic of your own (`alarms_config.sns_topic_arn`) for those.

## Bring Your Own KMS Key

Set `encryption_config = { create_kms_key = false, kms_key_id = "<key ARN>", ... }`. The module cannot edit that key's
policy, so merge the `required_kms_key_policy_json` output into it (S3 Tables maintenance, Lake Formation data access,
CloudWatch alarms, and Athena results). Tenant keys for designated tenants are always module-created.

## Query Isolation

Each tenant gets the Athena workgroup `<prefix>-<tenant>` with enforced settings: results under
`s3://<shared results bucket>/<tenant>/` (or the designated tenant's own bucket), SSE-KMS, the scan cutoff, and
CloudWatch metrics. When alarms are enabled, `query_failures` (failed DML and DDL) and `scanned_bytes` alarms per tenant
notify the platform SNS topic. The shared results bucket policy has no per-tenant statements; persona IAM policies
limit each persona to its own workgroup and results prefix.

### Writing Through Athena

A workgroup with a result encryption setting cannot run `INSERT`, `UPDATE`, `DELETE`, or `MERGE` against S3
Tables: Athena fails them with `INTERNAL_ERROR_QUERY_ENGINE`. Reads are unaffected. When writers use Athena for
DML, set `query_config.dml_workgroup_enabled = true` (or `dml_workgroup_enabled` on individual tenants, which
overrides the platform value). Each such tenant also gets `<prefix>-<tenant>-dml`:

- the same scan cutoff, metrics, and alarm pair as the read workgroup;
- results under the tenant's results location at `dml/`, with no result encryption setting. The results bucket
  encrypts them with the same KMS key by default, and its policy denies uploads that name any other key;
- reachable only by writer personas (`persona_policy_json`), and output as `dml_workgroup_name`.

The read workgroup keeps SSE-KMS, and table storage stays encrypted with the KMS key either way. Pipelines that
write through Spark, Glue, or the Iceberg REST endpoint do not need the DML workgroup.

## Required One-Time Grants

Athena resolves an S3 Tables bucket catalog only for principals that have Lake Formation `DESCRIBE`
on that catalog. The AWS provider cannot express this grant yet, so after the first apply, a
data-lake admin runs it once for each zone bucket and each dedicated tenant bucket:

```bash
ACCOUNT=$(aws sts get-caller-identity --query Account --output text)
for bucket in <name_prefix>-raw <name_prefix>-curated <name_prefix>-consumption; do
  aws lakeformation grant-permissions \
    --principal "DataLakePrincipalIdentifier=${ACCOUNT}:IAMPrincipals" \
    --permissions DESCRIBE \
    --resource "{\"Catalog\":{\"Id\":\"${ACCOUNT}:s3tablescatalog/${bucket}\"}}"
done
```

The grant only reveals that the catalog exists. Databases, tables, and columns remain gated by
the tenant LF-tag grants.

Tenant pipeline roles (and any other `admin_principal_arns` entry that did not create the
platform LF-tags) also need the platform tags' permissions, because Lake Formation admins do not
implicitly hold `ASSOCIATE` on tags another principal created. Run once per role:

```bash
ROLE_ARN=arn:aws:iam::${ACCOUNT}:role/<tenant-pipeline-role>
for key in $(aws lakeformation list-lf-tags --query "LFTags[?starts_with(TagKey, '<name_prefix>-') && !contains(TagKey, '-tenant-')].TagKey" --output text); do
  aws lakeformation grant-permissions \
    --principal "DataLakePrincipalIdentifier=${ROLE_ARN}" \
    --permissions DESCRIBE ASSOCIATE GRANT_WITH_LF_TAG_EXPRESSION \
    --resource "{\"LFTag\":{\"TagKey\":\"${key}\",\"TagValues\":[\"*\"]}}"
done
```

Both grants are outside Terraform only because AWS provider 6.x cannot manage them correctly yet.

## Access Verification

`lfverify`, in [`verify/`](verify/README.md), checks that the Lake Formation grants give each persona
exactly the intended access. It assumes each persona's role and attempts real catalog, query,
write, and grant calls, then compares every outcome with a declared expectation matrix. It covers
administrators, read-only administrators, metadata-only readers and writers, readers and writers
of one or several namespaces, and column-, row-, and cell-restricted readers, in both the LF-tag
grant style this module uses and named-resource grants.

- **Full mode** (`make verify-full`) deploys this module into a disposable fixture in an
  allow-listed sandbox account, runs the matrix, and destroys everything. It refuses production.
- **Probe mode** (`lfverify probe --matrix …`, or `make verify-probe MATRIX=…`) checks an existing
  deployment, production included, without changing it. The runner must be read-only and listed in
  `governance_config.read_only_admin_principal_arns`. Every release attaches standalone `lfverify`
  executables for Linux, macOS, and Windows, so probe mode needs no checkout: download yours from
  the [latest release](https://github.com/kbrockhoff/terraform-aws-lakehouse/releases/latest) and
  follow the [user guide](verify/docs/user-guide.md).

Live `verify-*` targets never run from `make validate` or `make test`. Sandbox results are in
[`specs/002-lf-access-verification/sandbox-results.md`](specs/002-lf-access-verification/sandbox-results.md).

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
| <a name="module_account_settings"></a> [account\_settings](#module\_account\_settings) | ./modules/account-settings | n/a |
| <a name="module_catalog_integration"></a> [catalog\_integration](#module\_catalog\_integration) | ./modules/catalog-integration | n/a |
| <a name="module_key_policy_statements"></a> [key\_policy\_statements](#module\_key\_policy\_statements) | ./modules/key-policy-statements | n/a |
| <a name="module_pricing"></a> [pricing](#module\_pricing) | ./modules/cost-estimation | n/a |
| <a name="module_tenant"></a> [tenant](#module\_tenant) | ./modules/tenant | n/a |

## Resources

| Name | Type |
| ---- | ---- |
| [aws_iam_role.abac_reconciler](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/iam_role) | resource |
| [aws_kms_alias.main](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/kms_alias) | resource |
| [aws_kms_key.main](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/kms_key) | resource |
| [aws_lakeformation_lf_tag.domain](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_lf_tag) | resource |
| [aws_lakeformation_lf_tag.regulation](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_lf_tag) | resource |
| [aws_lakeformation_lf_tag.sensitivity](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_lf_tag) | resource |
| [aws_lakeformation_lf_tag.zone](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_lf_tag) | resource |
| [aws_lakeformation_permissions.consumer_tag_describe](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lakeformation_permissions) | resource |
| [aws_s3_bucket.query_results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket) | resource |
| [aws_s3_bucket_lifecycle_configuration.query_results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_lifecycle_configuration) | resource |
| [aws_s3_bucket_ownership_controls.query_results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_ownership_controls) | resource |
| [aws_s3_bucket_policy.query_results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_policy) | resource |
| [aws_s3_bucket_public_access_block.query_results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_public_access_block) | resource |
| [aws_s3_bucket_server_side_encryption_configuration.query_results](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3_bucket_server_side_encryption_configuration) | resource |
| [aws_s3tables_table_bucket.zone](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3tables_table_bucket) | resource |
| [aws_s3tables_table_bucket_policy.zone](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/s3tables_table_bucket_policy) | resource |
| [aws_sns_topic.alarms](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/sns_topic) | resource |
| [terraform_data.key_administrators_guard](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [terraform_data.s3tables_catalog](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [terraform_data.settings_guard](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [terraform_data.sharing_guard](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [terraform_data.studio_guard](https://registry.terraform.io/providers/hashicorp/terraform/latest/docs/resources/data) | resource |
| [time_sleep.abac_reconciler_role](https://registry.terraform.io/providers/hashicorp/time/latest/docs/resources/sleep) | resource |

## Inputs

| Name | Description | Type | Default | Required |
| ---- | ----------- | ---- | ------- | :------: |
| <a name="input_name_prefix"></a> [name\_prefix](#input\_name\_prefix) | Organization unique prefix to use for resource names. Designed to be generated by terraform-external-context module. | `string` | n/a | yes |
| <a name="input_abac_attribute_mappings"></a> [abac\_attribute\_mappings](#input\_abac\_attribute\_mappings) | Generated attribute mappings (spec 004 FR-001): tenant name, then mapping name, then the same object as tenants[*].attribute\_mappings, as authztools translate lakehouse-abac emits. Each tenant gets its own entry; modules/tenant validates it. | <pre>map(map(object({<br/>    session_tag_key      = string<br/>    label                = string<br/>    values               = map(list(string))<br/>    zones                = optional(list(string))<br/>    eligible_principals  = list(string)<br/>    method               = optional(string, "native_grant")<br/>    sensitivity_values   = optional(list(string))<br/>    regulations          = optional(set(string), [])<br/>    domains              = optional(list(string))<br/>    trusted_tag_sources  = optional(list(string), [])<br/>    require_session_tags = optional(map(list(string)), {})<br/>    access               = optional(string, "read")<br/>    row_filter = optional(object({<br/>      expression = string<br/>      columns    = map(string)<br/>    }))<br/>  })))</pre> | `{}` | no |
| <a name="input_abac_config"></a> [abac\_config](#input\_abac\_config) | Attribute-based access settings (spec 004) that environment defaults do not cover.<br/>- role\_budget: maximum attribute roles across all tenants (default 1000, the default IAM role quota).<br/>- trust\_policy\_max\_chars: maximum attribute-role trust policy length (default 2048, the default IAM quota).<br/>- session\_duration\_seconds: attribute-role session length; null uses the environment default.<br/>- reconciler\_log\_retention\_days: ABAC reconciler log retention; null uses the environment default.<br/>- reconcile\_schedule: reconciler safety schedule; null uses the environment default.<br/>- eligible\_trust\_check: warn at plan when an eligible role's trust policy or eligibility tag<br/>  falls short (default true). Set false when a caller declares depends\_on on this module:<br/>  Terraform cannot order the check's scoped role lookup after such a dependency and reports a<br/>  cycle. | <pre>object({<br/>    role_budget                   = optional(number, 1000)<br/>    trust_policy_max_chars        = optional(number, 2048)<br/>    session_duration_seconds      = optional(number)<br/>    reconciler_log_retention_days = optional(number)<br/>    reconcile_schedule            = optional(string)<br/>    eligible_trust_check          = optional(bool, true)<br/>  })</pre> | `{}` | no |
| <a name="input_account_settings_config"></a> [account\_settings\_config](#input\_account\_settings\_config) | Account- and Region-wide Lake Formation and Glue Data Catalog settings, managed by exactly one<br/>deployment per account and Region (the owner). Every non-default value weakens or changes an<br/>account-wide control:<br/>- owner: whether this deployment manages the settings. Null follows catalog\_integration\_config.enabled.<br/>- cross\_account\_version: Lake Formation cross-account version. 4 is the minimum for sharing<br/>  federated (S3 Tables) catalogs. 5 is irreversible; a custom cross-account grantor policy then<br/>  also needs ram:AssociateResourceSharePermission and ram:ListResourceSharePermissions.<br/>- data\_lake.allow\_external\_data\_filtering: lets EMR clusters in the allow-listed accounts filter<br/>  Lake Formation data themselves (needed for SageMaker Unified Studio EMR fine-grained access).<br/>- data\_lake.authorized\_session\_tag\_values: session tag values a trusted engine must present<br/>  (for example "Amazon EMR").<br/>- data\_lake.allow\_full\_table\_external\_data\_access: third-party engines get credentials without<br/>  session tags when the caller has full table access (needed by IAM-based Unified Studio domains).<br/>- data\_lake.trusted\_resource\_owners: accounts allowed to see caller ARNs in their CloudTrail logs.<br/>- catalog\_encryption.key\_access\_mode: service\_role (one Glue role uses the key) or per\_caller<br/>  (every caller needs key permissions and appears in key-use audit records).<br/>- catalog\_encryption.kms\_key\_arn: an existing catalog-metadata key. Empty creates a dedicated key.<br/>  It must never be the platform key or a tenant key.<br/>- catalog\_encryption.key\_deletion\_principal\_arns: break-glass principals that may schedule<br/>  deletion of, or disable, the catalog key. Empty makes the protection absolute.<br/>- catalog\_encryption.connection\_writer\_arns: roles that create or update Glue connections with<br/>  passwords. The catalog key encrypts connection passwords, so they get kms:Encrypt on it through<br/>  Glue only (in both key-access modes); they need kms:Encrypt in IAM too.<br/>- catalog\_resource\_policy: optional Glue resource policy; only RAM sharing plus Deny statements.<br/>- permissions\_boundary\_arn: boundary for the module-created Lake Formation and Glue roles.<br/>- s3tables\_catalog.allow\_full\_table\_external\_data\_access (default true): set on s3tablescatalog<br/>  when the owner creates it, which happens only when it is missing; an existing catalog is never<br/>  changed or deleted. True lets third-party engines get credentials without session tags when<br/>  the caller has full table access.<br/>- identity\_center: connect Lake Formation to an existing IAM Identity Center instance<br/>  (instance\_arn, required when enabled), so data permissions can be granted to Identity Center<br/>  users and groups and trusted identity propagation works. Turning it off deletes the<br/>  integration: grants to Identity Center users and groups stop working. | <pre>object({<br/>    owner                 = optional(bool)<br/>    cross_account_version = optional(number, 4)<br/>    data_lake = optional(object({<br/>      allow_external_data_filtering         = optional(bool, false)<br/>      external_data_filtering_allow_list    = optional(list(string), [])<br/>      authorized_session_tag_values         = optional(list(string), [])<br/>      allow_full_table_external_data_access = optional(bool, false)<br/>      trusted_resource_owners               = optional(list(string), [])<br/>    }), {})<br/>    catalog_encryption = optional(object({<br/>      key_access_mode             = optional(string, "service_role")<br/>      kms_key_arn                 = optional(string, "")<br/>      additional_key_user_arns    = optional(list(string), [])<br/>      key_deletion_principal_arns = optional(list(string), [])<br/>      connection_writer_arns      = optional(list(string), [])<br/>    }), {})<br/>    catalog_resource_policy = optional(object({<br/>      enabled           = optional(bool, false)<br/>      deny_policy_jsons = optional(list(string), [])<br/>    }), {})<br/>    permissions_boundary_arn = optional(string, "")<br/>    s3tables_catalog = optional(object({<br/>      allow_full_table_external_data_access = optional(bool, true)<br/>    }), {})<br/>    identity_center = optional(object({<br/>      enabled      = optional(bool, false)<br/>      instance_arn = optional(string, "")<br/>    }), {})<br/>  })</pre> | `{}` | no |
| <a name="input_alarms_config"></a> [alarms\_config](#input\_alarms\_config) | Configuration object for metric alarms and notifications | <pre>object({<br/>    enabled                 = bool<br/>    create_sns_topic        = bool<br/>    sns_topic_arn           = string<br/>    scanned_bytes_threshold = optional(number)<br/>  })</pre> | <pre>{<br/>  "create_sns_topic": true,<br/>  "enabled": false,<br/>  "sns_topic_arn": ""<br/>}</pre> | no |
| <a name="input_catalog_integration_config"></a> [catalog\_integration\_config](#input\_catalog\_integration\_config) | Account-level Lake Formation integration for S3 Tables. Exactly one deployment per account and Region sets enabled = true; secondary deployments pass the owner's data access role ARN. | <pre>object({<br/>    enabled              = bool<br/>    data_access_role_arn = string<br/>  })</pre> | <pre>{<br/>  "data_access_role_arn": "",<br/>  "enabled": true<br/>}</pre> | no |
| <a name="input_cost_estimation_config"></a> [cost\_estimation\_config](#input\_cost\_estimation\_config) | Configuration object for monthly cost estimation. catalog\_kms\_requests\_per\_month estimates Glue catalog metadata encryption requests to the catalog key in the deployment that owns the account settings. | <pre>object({<br/>    enabled                        = bool<br/>    catalog_kms_requests_per_month = optional(number, 100000)<br/>  })</pre> | <pre>{<br/>  "enabled": true<br/>}</pre> | no |
| <a name="input_data_tags"></a> [data\_tags](#input\_data\_tags) | Additional tags to apply only to resources containing data-at-rest (S3 and S3 Tables buckets), beyond the common tags (usually generated by terraform-external-context). | `map(string)` | `{}` | no |
| <a name="input_enabled"></a> [enabled](#input\_enabled) | Set to false to prevent the module from creating any resources | `bool` | `true` | no |
| <a name="input_encryption_config"></a> [encryption\_config](#input\_encryption\_config) | Configuration object for encryption settings and KMS key management. key\_administrator\_arns are the only administrators of every key the module creates (platform, catalog metadata, and designated-tenant keys): list every role that applies the platform or a standalone tenant, as stable same-account role ARNs. The account-wide statement is read-only (scoped exceptions such as Athena results and direct-access exemptions are listed in the README, KMS Key Policies), so the list is required whenever a key is created, and the plan fails unless the deploying role is in it. Administrators hold kms:PutKeyPolicy, so treat them as trusted policy editors. | <pre>object({<br/>    create_kms_key               = bool<br/>    kms_key_id                   = string<br/>    kms_key_deletion_window_days = number<br/>    key_administrator_arns       = optional(list(string), [])<br/>  })</pre> | <pre>{<br/>  "create_kms_key": true,<br/>  "kms_key_deletion_window_days": 14,<br/>  "kms_key_id": ""<br/>}</pre> | no |
| <a name="input_environment_type"></a> [environment\_type](#input\_environment\_type) | Environment type for resource configuration defaults. Select 'None' to use individual config values. | `string` | `"Development"` | no |
| <a name="input_governance_config"></a> [governance\_config](#input\_governance\_config) | Lake Formation governance: data-lake admins, read-only admins, the platform LF-tag vocabularies for sensitivity, regulations, and domains, and the principals exempt from the table-bucket deny on direct storage access (each exemption bypasses Lake Formation for table data). | <pre>object({<br/>    admin_principal_arns           = list(string)<br/>    read_only_admin_principal_arns = optional(list(string), [])<br/>    sensitivity_values             = optional(list(string), ["public", "internal", "confidential", "restricted"])<br/>    regulation_values              = optional(list(string), ["gdpr", "hipaa", "pci_dss"])<br/>    domain_values                  = optional(list(string), ["general"])<br/>    shared_storage_classification  = optional(string)<br/>    writer_drop_enabled            = optional(bool)<br/><br/>    direct_access_exempt_principal_arns = optional(list(string), [])<br/>  })</pre> | <pre>{<br/>  "admin_principal_arns": []<br/>}</pre> | no |
| <a name="input_monitoring_config"></a> [monitoring\_config](#input\_monitoring\_config) | Configuration object for optional monitoring | <pre>object({<br/>    enabled = bool<br/>  })</pre> | <pre>{<br/>  "enabled": false<br/>}</pre> | no |
| <a name="input_query_config"></a> [query\_config](#input\_query\_config) | Platform query defaults that tenants may override. Null values use the environment default. dml\_workgroup\_enabled adds a second workgroup per tenant for INSERT, UPDATE, DELETE, and MERGE, which a result-encrypted workgroup cannot run against S3 Tables. | <pre>object({<br/>    bytes_scanned_cutoff_per_query = optional(number)<br/>    results_expiration_days        = optional(number)<br/>    dml_workgroup_enabled          = optional(bool, false)<br/>  })</pre> | `{}` | no |
| <a name="input_sharing_config"></a> [sharing\_config](#input\_sharing\_config) | Same-Region cross-account sharing. consumer\_accounts is the approved list, keyed by 12-digit account ID; tenants may share only with these accounts. outside\_organization marks an account outside this organization, whose administrator must accept the RAM share invitation. | <pre>object({<br/>    consumer_accounts = optional(map(object({<br/>      purpose              = string<br/>      outside_organization = optional(bool, false)<br/>    })), {})<br/>  })</pre> | `{}` | no |
| <a name="input_storage_config"></a> [storage\_config](#input\_storage\_config) | Table storage settings. Null values use the environment default. | <pre>object({<br/>    table_storage_class = optional(string)<br/>  })</pre> | `{}` | no |
| <a name="input_studio_config"></a> [studio\_config](#input\_studio\_config) | SageMaker Unified Studio support. When enabled, integration\_principal\_arns (the blueprint provisioning role AmazonSageMakerProvisioning-<account>, the domain manage-access role AmazonSageMakerManageAccess-<region>-<domain\_id>, and, for IAM-based domains, the domain execution role) become Lake Formation data-lake admins so the studio can fulfill subscriptions. The module creates no studio resources. | <pre>object({<br/>    enabled                    = optional(bool, false)<br/>    integration_principal_arns = optional(list(string), [])<br/>  })</pre> | `{}` | no |
| <a name="input_tags"></a> [tags](#input\_tags) | Tags/labels to apply to all resources (usually generated by terraform-external-context). | `map(string)` | `{}` | no |
| <a name="input_tenants"></a> [tenants](#input\_tenants) | Tenants to provision with the platform, keyed by tenant name. Each entry is applied through modules/tenant. attribute\_mappings map identity session tags to label values for attribute-based access (spec 004); generated mappings come through abac\_attribute\_mappings. | <pre>map(object({<br/>    owner                 = string<br/>    sensitivity           = string<br/>    regulations           = optional(set(string), [])<br/>    domain                = optional(string)<br/>    zones                 = optional(list(string))<br/>    compliance_frameworks = optional(set(string), [])<br/>    stewards              = optional(list(string), [])<br/>    writers = optional(map(object({<br/>      principal_arn = string<br/>      zones         = optional(list(string))<br/>    })), {})<br/>    readers = optional(map(object({<br/>      principal_arn      = string<br/>      zones              = optional(list(string))<br/>      sensitivity_values = list(string)<br/>      regulations        = optional(set(string), [])<br/>      domains            = optional(list(string))<br/>    })), {})<br/>    metadata_readers = optional(map(object({<br/>      principal_arn = string<br/>      zones         = optional(list(string))<br/>    })), {})<br/>    metadata_writers = optional(map(object({<br/>      principal_arn = string<br/>      zones         = optional(list(string))<br/>    })), {})<br/>    row_filters = optional(map(object({<br/>      reader                = string<br/>      zone                  = string<br/>      table                 = string<br/>      row_filter_expression = string<br/>      column_names          = optional(list(string))<br/>    })), {})<br/>    bytes_scanned_cutoff_per_query = optional(number)<br/>    scanned_bytes_alarm_threshold  = optional(number)<br/>    dedicated_storage              = optional(bool, false)<br/>    dml_workgroup_enabled          = optional(bool)<br/>    shares = optional(map(object({<br/>      account_id              = string<br/>      zones                   = optional(list(string), ["consumption"])<br/>      sensitivity_values      = list(string)<br/>      regulations             = optional(set(string), [])<br/>      domains                 = optional(list(string))<br/>      compliance_acknowledged = optional(bool, false)<br/>    })), {})<br/>    # Attribute mappings (spec 004): session tag values that select label values. The tenant<br/>    # module validates them (FR-004).<br/>    attribute_mappings = optional(map(object({<br/>      session_tag_key      = string<br/>      label                = string<br/>      values               = map(list(string))<br/>      zones                = optional(list(string))<br/>      eligible_principals  = list(string)<br/>      method               = optional(string, "native_grant")<br/>      sensitivity_values   = optional(list(string))<br/>      regulations          = optional(set(string), [])<br/>      domains              = optional(list(string))<br/>      trusted_tag_sources  = optional(list(string), [])<br/>      require_session_tags = optional(map(list(string)), {})<br/>      access               = optional(string, "read")<br/>      row_filter = optional(object({<br/>        expression = string<br/>        columns    = map(string)<br/>      }))<br/>    })), {})<br/>  }))</pre> | `{}` | no |
| <a name="input_zones_config"></a> [zones\_config](#input\_zones\_config) | Data zones shared by the platform. Each zone becomes an S3 table bucket named <name\_prefix>-<zone>. | <pre>object({<br/>    zones = list(string)<br/>  })</pre> | <pre>{<br/>  "zones": [<br/>    "raw",<br/>    "curated",<br/>    "consumption"<br/>  ]<br/>}</pre> | no |

## Outputs

| Name | Description |
| ---- | ----------- |
| <a name="output_abac_eligibility_tags"></a> [abac\_eligibility\_tags](#output\_abac\_eligibility\_tags) | IAM tag ({ key, value }) each tenant's native\_grant eligible principals must carry (FR-007), keyed by tenant. Empty when enabled = false. |
| <a name="output_abac_reconciler_role_arns"></a> [abac\_reconciler\_role\_arns](#output\_abac\_reconciler\_role\_arns) | Reconciler roles the deployment adds to Lake Formation read-only admins. Where another deployment owns the account settings, add these to its governance\_config.read\_only\_admin\_principal\_arns. |
| <a name="output_abac_trust_statements"></a> [abac\_trust\_statements](#output\_abac\_trust\_statements) | Recommended trust-policy statements per eligible principal ARN (FR-013), keyed by tenant: a JSON array to append to the principal's trust policy. Empty when enabled = false. |
| <a name="output_account_settings_owner"></a> [account\_settings\_owner](#output\_account\_settings\_owner) | Whether this deployment owns the account- and Region-wide Lake Formation and Glue Data Catalog settings. |
| <a name="output_alarm_sns_topic_arn"></a> [alarm\_sns\_topic\_arn](#output\_alarm\_sns\_topic\_arn) | ARN of the SNS topic used for alarm notifications |
| <a name="output_alarm_sns_topic_name"></a> [alarm\_sns\_topic\_name](#output\_alarm\_sns\_topic\_name) | Name of the SNS topic used for alarm notifications |
| <a name="output_attribute_mappings"></a> [attribute\_mappings](#output\_attribute\_mappings) | Access review of each platform-applied tenant's attribute mappings (FR-016), keyed by tenant, then mapping. Empty when enabled = false. |
| <a name="output_catalog_encryption_mode"></a> [catalog\_encryption\_mode](#output\_catalog\_encryption\_mode) | Glue Data Catalog encryption mode set by this deployment (SSE-KMS-WITH-SERVICE-ROLE or SSE-KMS). Empty when it does not own the account settings. |
| <a name="output_catalog_encryption_role_arn"></a> [catalog\_encryption\_role\_arn](#output\_catalog\_encryption\_role\_arn) | ARN of the Glue catalog-encryption role. Empty when this deployment does not own the account settings or uses per\_caller mode. |
| <a name="output_catalog_kms_key_arn"></a> [catalog\_kms\_key\_arn](#output\_catalog\_kms\_key\_arn) | ARN of the dedicated Glue Data Catalog metadata key, created by this deployment or supplied. Empty when this deployment does not own the account settings. |
| <a name="output_catalog_name"></a> [catalog\_name](#output\_catalog\_name) | Name of the federated S3 Tables Glue catalog, which every deployment in the account and Region shares. The account-settings owner creates it when missing and never deletes it. Empty when enabled = false. |
| <a name="output_cost_breakdown"></a> [cost\_breakdown](#output\_cost\_breakdown) | Breakdown of the platform's own monthly cost by service; tenant estimates are in the tenants output |
| <a name="output_data_access_role_arn"></a> [data\_access\_role\_arn](#output\_data\_access\_role\_arn) | Lake Formation data-access role for S3 Tables. Secondary deployments pass this as catalog\_integration\_config.data\_access\_role\_arn. |
| <a name="output_identity_center_application_arn"></a> [identity\_center\_application\_arn](#output\_identity\_center\_application\_arn) | ARN of the Identity Center application created by the Lake Formation Identity Center integration (FR-032). Empty when the integration is off or this deployment does not own the account settings. |
| <a name="output_kms_alias_name"></a> [kms\_alias\_name](#output\_kms\_alias\_name) | Name of the KMS key alias |
| <a name="output_kms_key_arn"></a> [kms\_key\_arn](#output\_kms\_key\_arn) | ARN of the platform KMS key |
| <a name="output_kms_key_id"></a> [kms\_key\_id](#output\_kms\_key\_id) | ID of the KMS key used for encryption |
| <a name="output_lf_tag_vocabulary"></a> [lf\_tag\_vocabulary](#output\_lf\_tag\_vocabulary) | LF-tag keys and allowed values for pipeline labeling: sensitivity (ordered least to most sensitive), one yes/no key per regulation, domain, and the tenant key prefix. Null when enabled = false. |
| <a name="output_monthly_cost_estimate"></a> [monthly\_cost\_estimate](#output\_monthly\_cost\_estimate) | Estimated idle monthly cost in USD of the platform plus every platform-applied tenant. Standalone tenants report their own estimate. |
| <a name="output_platform_contract"></a> [platform\_contract](#output\_platform\_contract) | Versioned public interface consumed by modules/tenant, both platform-applied and standalone: identifiers and effective settings only. Adding a field is a minor change; removing or renaming one is a major change. Null when enabled = false. |
| <a name="output_query_results_bucket_arn"></a> [query\_results\_bucket\_arn](#output\_query\_results\_bucket\_arn) | ARN of the shared Athena query results bucket. |
| <a name="output_required_catalog_kms_key_policy_json"></a> [required\_catalog\_kms\_key\_policy\_json](#output\_required\_catalog\_kms\_key\_policy\_json) | Key policy statements a consumer-supplied catalog key needs (Glue grant creation, plus the catalog-encryption role or per-caller key users, plus deletion protection). Account-root access is the key owner's own responsibility. Empty when this deployment does not own the account settings. |
| <a name="output_required_kms_key_policy_json"></a> [required\_kms\_key\_policy\_json](#output\_required\_kms\_key\_policy\_json) | Key policy statements the platform key needs (S3 Tables maintenance, Lake Formation data access, Athena results). Covers the platform key only; the catalog key has its own (required\_catalog\_kms\_key\_policy\_json). Merge them into a consumer-supplied key's policy. Empty when enabled = false. |
| <a name="output_studio_integration_principal_arns"></a> [studio\_integration\_principal\_arns](#output\_studio\_integration\_principal\_arns) | SageMaker Unified Studio integration principals made data-lake admins. Integration principals, not platform deployers (FR-007). |
| <a name="output_tenants"></a> [tenants](#output\_tenants) | Outputs of each platform-applied tenant, keyed by tenant name. |
| <a name="output_usage_rates"></a> [usage\_rates](#output\_usage\_rates) | Usage-based list prices in USD (S3 Tables storage and maintenance, Athena per TB scanned, S3 Standard storage) for estimating data-dependent costs |
| <a name="output_zone_table_bucket_arns"></a> [zone\_table\_bucket\_arns](#output\_zone\_table\_bucket\_arns) | ARN of the shared table bucket per zone. |
<!-- END_TF_DOCS -->

## License

This project is licensed under the Apache License, Version 2.0 - see the [LICENSE](LICENSE) file for details.
