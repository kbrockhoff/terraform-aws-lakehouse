# Architecture Plan: Attribute-Based Access from Identity Session Tags

**Branch**: `004-abac-session-tags` | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)
**Input**: Infrastructure specification from `/specs/004-abac-session-tags/spec.md`

**Note**: This template is filled in by the `/iac.plan` command. For deep research, module specs, and quickstart guide, run `/iac.enrichplan` after planning.

## Summary

This plan extends the existing `terraform-aws-lakehouse` module (specs 001 to 003) in place. It
creates no new stack, and a tenant with no mappings plans exactly as v0.5.0 does.

Each tenant entry gains an optional `attribute_mappings` map. A mapping reads one session tag key,
drives one platform LF-tag (`domain`, `sensitivity`, or a regulation), translates tag values into
label values through an explicit map, and names its eligible principals and evaluation method. All
validation lives in `modules/tenant/variables.tf`, so the root tenant list and a standalone tenant
accept mappings identically (FR-001, FR-004).

Each mapping uses one of two evaluation methods (FR-011):

- **`attribute_role`** (default, Terraform only):
  - The tenant module creates one IAM role per (mapping, translated label value).
  - Each role gets the same LF-tag expression grants as a static reader. The expression is the
    tenant term, the mapping zones, the driven label pinned to that value, and the mapping's static
    dimensions.
  - The role's trust policy lets only the eligible principals assume it, and only when their
    session carries a tag value that translates to that label value (`aws:PrincipalTag/<key>`).
  - New and relabeled tables are covered by LF-TBAC with no compute.
- **`native_grant`** (Lake Formation ABAC):
  - The eligible principal keeps its own role. It gets named-resource grants with a Cedar
    `Condition` on `context.iam.principalTags`.
  - Neither `hashicorp/aws` (6.75.0) nor `hashicorp/awscc` (1.112.0) nor CloudFormation exposes
    the grant `Condition`. A per-tenant **reconciler Lambda** (new submodule
    `modules/abac-reconciler`) therefore makes these grants through the Lake Formation API.
  - The reconciler computes the desired grants from the tenant's mapping config and the live
    table and column LF-tags. It grants the difference and revokes what is no longer wanted.
  - It runs on CloudTrail-sourced EventBridge events (table create, drop, and relabel), on a
    15-minute safety schedule, and from Terraform on every config change and on destroy.
  - The submodule exists only when at least one of the tenant's mappings uses `native_grant`.

Trust of session tags (FR-012, FR-013):

- Platform-created attribute roles accept sessions only from the named eligible principals.
- Their trust denies `sts:TagSession` with any mapped key, so a mapped key cannot be set on or
  passed through the role's own session.
- Eligible principals that operators own get a generated recommended trust statement (output).
  Every sandbox run checks that a self-set or role-chained mapped tag grants nothing.

Other changes:

- A new `attribute_mappings` output (per tenant, aggregated at root) lists the effective mappings
  (FR-016).
- New `lfverify` matrix cases cover FR-017 for both methods.
- `modules/deployer` and `modules/cost-estimation` gain the new resources.
- The authorized-session-tag-values account setting stays empty, because neither method needs it
  (FR-014).

## Technical Context

**Cloud Provider**: AWS. One account and Region per deployment. Mappings apply only to principals
in the deployment account. Cross-account ABAC is out of scope.
**IaC Tool**: Terraform `>= 1.11`, unchanged. The local tool is 1.16.5. The plan uses only
features already within the floor: `optional()` with defaults, `check` blocks, and `terraform_data`.
**Provider Versions**:

- `hashicorp/aws >= 6.59.0`, with no upper bound. The latest release, 6.75.0, was checked with
  `terraform providers schema` on 2026-12-29:
  - `aws_lakeformation_permissions` has **no** `condition` argument. Its attributes are
    `catalog_id`, `catalog_resource`, `permissions`, `permissions_with_grant_option`,
    `principal`, and `region`. Its blocks are `data_cells_filter`, `data_location`, `database`,
    `lf_tag`, `lf_tag_policy`, `table`, and `table_with_columns`.
  - The attribute-role method needs nothing new.
  - The reconciler needs `aws_lambda_function`, `aws_lambda_invocation` with
    `lifecycle_scope = "CRUD"`, `aws_cloudwatch_event_rule` and `aws_cloudwatch_event_target`,
    `aws_sqs_queue`, and `aws_cloudwatch_log_group`. All exist below the floor.
- `hashicorp/awscc` (1.112.0): `awscc_lakeformation_principal_permissions` also lacks `Condition`.
  It is not adopted.
- **New provider**: `hashicorp/archive >= 2.7`. It packages the reconciler source and its
  generated desired-state file into the Lambda zip. It is declared only in
  `modules/abac-reconciler/versions.tf` and in the root and tenant `versions.tf`, because the
  submodule call is static.
- `hashicorp/time >= 0.12`, unchanged. A `time_sleep` covers IAM propagation of new attribute
  roles before the first LF grant names them.

**Module Versions**: No external modules. New internal submodule `./modules/abac-reconciler`,
called from `modules/tenant`.
**Curated Modules**: None. `terraform-aws-modules/lambda/aws` was considered for the reconciler.
It is rejected because it brings a build toolchain, many inputs, and an external source to pin,
for a single-file function. The native `aws_lambda_function` plus `archive_file` keeps the
existing native-resource pattern.
**Reconciler runtime**: Python `python3.13` on `arm64`, with 256 MB memory and a 300-second
timeout. Reserved concurrency is 1 per tenant, so reconciles never race. It uses the boto3 that
ships with the runtime. If that boto3 lacks the `Condition` member on
`lakeformation.grant_permissions`, the function bundles a pinned boto3 (sandbox item S2). No
third-party dependencies otherwise.
**State Backend**: Consumer-owned and unchanged. The module declares no backend. Native grants are
not in Terraform state. Their source of truth is the reconciler's desired-state file, which is in
state as the Lambda code hash.
**Environment Strategy**: Unchanged. `environment_type` drives effective defaults. New entries in
`environment_defaults` (`locals.tf`):

- `abac_session_duration_seconds`: 3600 for Enhanced, 43200 for Baseline. Role chaining caps
  sessions at 1 hour in practice.
- `abac_reconciler_log_retention_days`: 30 for Baseline, 365 for Enhanced.
- `abac_reconcile_schedule`: `rate(15 minutes)` in all tiers.

**Testing**:

- **Terratest, plan-only** (`test/`):
  - new `abac_test.go`:
    - a tenant with no mappings has a plan identical to the v0.5.0 resource set;
    - attribute-role mapping resource counts;
    - with only `attribute_role` mappings, no reconciler exists;
    - a `native_grant` mapping creates the reconciler;
    - switching the method removes the old method's resources;
    - standalone parity;
  - validation cases in `validation_test.go` for every FR-004 failure, each asserting that the
    message names the tenant, the mapping, and the offending value;
  - deployer-policy assertions in `deployer_test.go`.
- **Reconciler unit tests**: Python `unittest` with botocore `Stubber`, offline. They cover the
  desired-state diff, the Cedar expression builder, column selection, and fail-closed handling of
  malformed config. They run through a new `make test-abac-reconciler` target, which `make test`
  depends on.
- **`lfverify`**: new matrix cases (FR-017) in `verify/matrix/full.yaml` and fixture additions in
  `verify/fixture/abac.tf`. They run with `make verify-full`.

**Security Scanning**: Checkov (`make security-scan`), TFLint, and gosec, unchanged. Bandit is
added to `make lint` for `modules/abac-reconciler/src/` (it skips with a failure message when the
tool is not installed, which does not count as passing).
**Cost Estimation**: `modules/cost-estimation` gains a reconciler line per tenant with
`native_grant` mappings:

- Lambda: about 3,000 scheduled invocations a month plus event-driven ones, each about 2 s at
  256 MB, well under USD 0.10;
- SQS DLQ: about USD 0.00 when idle;
- CloudWatch Logs: about USD 0.05 to 0.50, depending on retention.

IAM roles and LF grants cost nothing. At the scalability limits (50 tenants with mappings), the
total stays under USD 5 a month.
**Target Environments**: All `environment_type` values. Sandbox account `492637581429`
(us-east-1). No second account is needed, because cross-account ABAC is out of scope.
**Compliance**: SOC 2 (CC6.1–CC6.3), HIPAA, PCI DSS (req. 7, 10), and GDPR, as in 001. No new
framework.

### Research Findings That Shape the Design

The findings come from AWS documentation and provider schemas reviewed on 2026-12-29. Items
marked *sandbox* are undocumented and are confirmed by the first implementation task (S1–S7).

- **R1: Lake Formation ABAC grant shape**
  - *Finding*:
    - `GrantPermissions` accepts `Condition.Expression`, a Cedar expression over
      `context.iam.principalTags` (`hasTag`, `getTag`). Tags include session tags.
    - The documented principal is `<account>:IAMPrincipals`.
    - Grants are possible on catalogs, databases, tables, and data filters.
  - *Design consequence*:
    - The reconciler builds expressions of the form
      `context.iam.principalTags.hasTag("K") && ["v1","v2"].contains(context.iam.principalTags.getTag("K"))`,
      or an `||` chain if `contains` is unsupported (*sandbox S1*).
    - Exact, case-sensitive matching follows from Cedar string equality (FR-006).
- **R2: ABAC limitations** (documented)
  - *Finding*: ABAC grants:
    - cannot use LF-tag policies;
    - cannot be grantable;
    - cannot target Identity Center users or groups;
    - do **not** imply `DESCRIBE` on the parent database or catalog;
    - support only string attributes.
  - *Design consequence*:
    - The reconciler grants per named table.
    - It also grants conditioned `DESCRIBE` on each tenant database in the mapping zones, and on
      the `s3tablescatalog/<bucket>` catalog if needed (*sandbox S3*).
    - Eligible principals must be IAM role or user ARNs. Identity-store principals are rejected
      at plan time.
    - Grants are never grantable (FR-008).
- **R3: Eligibility in native grants** (FR-007)
  - *Finding*: The docs show only the `IAMPrincipals` group as the grantee. A grant to
    `IAMPrincipals` with a tag condition would let **any** account principal with the tag read
    the data, which violates FR-007.
  - *Design consequence*: The reconciler grants to each eligible principal ARN with the condition.
    *Sandbox S1* must confirm that a role-ARN principal with a `Condition` is accepted and
    evaluated against that role's session tags.
    - **Decision rule if S1 fails**: if Cedar exposes the principal ARN in `context`, grant to
      `IAMPrincipals` with `principal ARN in [eligible] && tag condition`.
    - If Cedar does not expose it either, `native_grant` cannot meet FR-007. The method stays
      behind a validation that rejects it, the spec is amended, and `attribute_role` remains the
      only method.
- **R4: Column restrictions in native grants**
  - *Finding*: LF-TBAC grants evaluate column LF-tags automatically. A named-resource grant does
    not; it needs `TableWithColumns.ColumnNames` or a data filter.
  - *Design consequence*:
    - For each table, the reconciler reads `GetResourceLFTags` with `ShowAssignedLFTags = false`
      to get the effective column tags (inherited plus assigned).
    - It applies the 001 roll-up and inheritance rules and grants
      `SELECT` on `TableWithColumns` for the columns that match the mapping's dimensions only.
      `DESCRIBE` is on the table.
    - *Sandbox S4*: whether conditioned `TableWithColumns` is accepted. If it is not, the
      reconciler uses a column-only data cells filter per (table, distinct column set), named
      `<tenant>-abac-<hash>`.
- **R5: No Terraform support for `Condition`**
  - *Finding*: The schemas of `hashicorp/aws` 6.75.0, `hashicorp/awscc` 1.112.0, and
    `AWS::LakeFormation::PrincipalPermissions` have no condition.
  - *Design consequence*: Native grants are applied only by the reconciler. Terraform invokes it on
    apply and on destroy (`aws_lambda_invocation`, `lifecycle_scope = "CRUD"`). A mapping
    removal, a method switch, or a tenant removal therefore revokes the grants in the same apply
    (FR-011, FR-018, FR-019).
  - *Grant ownership* (analysis G1, G2): no state store holds the grants, so ownership is carried
    in the grant itself.
    - Every reconciler condition ends with the tautology
      `&& "lakehouse-abac:<tenant>" == "lakehouse-abac:<tenant>"`. It has no effect on
      evaluation, and `ListPermissions` returns it.
    - The reconciler revokes only marked grants. It finds them by listing permissions per tenant
      resource, so the current config's principal list does not limit the search.
    - *Sandbox S1* confirms that Lake Formation keeps the expression verbatim.
    - **Fallback if it does not**: an on-demand DynamoDB ledger table `<prefix>-<tenant>-abac-ledger`
      (keyed by principal + resource; about USD 0 at this volume), written before each grant and
      deleted after each revoke. It is encrypted with the AWS-owned key and has point-in-time
      recovery off, because it is derived state.
- **R6: Trust conditions for session tags**
  - *Finding*:
    - `aws:PrincipalTag/<key>` in a role trust policy evaluates the caller's session tags,
      including those from `AssumeRoleWithSAML` or `AssumeRoleWithWebIdentity`.
    - `sts:TagSession` is controlled by `aws:RequestTag/<key>` and `aws:TagKeys`.
    - Role chaining caps sessions at 1 hour.
    - The trust policy limit is 2,048 characters by default and can be raised to 4,096.
  - *Design consequence*:
    - The attribute-role trust has an Allow statement for `sts:AssumeRole`, from the eligible
      principals, when `aws:PrincipalTag/<key>` is one of the translating tag values.
    - It has a Deny statement for `sts:TagSession` when `aws:TagKeys` contains any mapped key.
    - A plan-time check fails when the rendered trust policy exceeds
      `abac_config.trust_policy_max_chars`. That value defaults to **2,048**, the default IAM
      quota, and may be set up to 4,096 only after the account's quota has been raised. The check
      tells the operator to split the mapping or raise the quota (analysis F2).
  - *Unconfirmed* (*sandbox S7*, analysis S3):
    - how a **transitive** mapped tag behaves when the eligible session chains into an attribute
      role (whether it counts as `sts:TagSession` and is therefore blocked by the Deny);
    - whether `aws:FederatedProvider` is present on the eligible principal's chained
      `AssumeRole` call;
    - whether a self-tagged session is denied.
  - *Tag provenance* (FR-012, analysis S4): if S7 confirms `aws:FederatedProvider`, attribute-role
    trust adds `StringEquals aws:FederatedProvider` = the mapping's `trusted_tag_sources` that are
    SAML or OIDC provider ARNs. When a mapping lists only role sources, or S7 shows the key is
    absent, provenance is enforced at the eligible principal. That case is spec deviation D1.
- **R7: Authorized session tag values** (`AuthorizedSessionTagValueList`)
  - *Finding*: This account setting applies only to third-party engine integrations, such as the
    `Amazon EMR` value.
  - *Design consequence*: Neither method needs it. It stays as declared in 003 (FR-014), and the
    README says why.
- **R8: Events for re-derivation**
  - *Finding*:
    - EventBridge receives CloudTrail management events through "AWS API Call via CloudTrail"
      only when a trail logs them. The module already requires one (README, Audit Trail
      Prerequisites).
    - The relevant calls are `glue:CreateTable`, `UpdateTable`, and `DeleteTable`;
      `s3tables:CreateTable` and `DeleteTable`; and `lakeformation:AddLFTagsToResource`,
      `RemoveLFTagsFromResource`, and `UpdateLFTag`.
  - *Design consequence*:
    - One EventBridge rule per reconciler, filtered to the tenant's database names, so tenants
      never trigger each other.
    - The 15-minute schedule heals missed events and completes revocation after an outage (NFR
      Availability).
    - The 5-minute SLO depends on CloudTrail-to-EventBridge latency, typically under 1 minute
      (*sandbox S5* measures it).
- **R9: Audit attribution** (FR-015)
  - *Finding*:
    - `AssumeRoleWithSAML` and `AssumeRoleWithWebIdentity` CloudTrail events record the session
      tags (`principalTags`).
    - Athena `StartQueryExecution` and Lake Formation `GetDataAccess` events carry the session ARN
      and access key ID.
  - *Design consequence*:
    - With `attribute_role`, the role's `AssumeRole` event also records the source identity and
      the caller.
    - The README documents the correlation query, by `accessKeyId` and `sessionIssuer`. The
      harness checks that every read in a case appears in CloudTrail with the session ARN.
    - Attribute roles require `sts:SourceIdentity` to be passed through when it is present, so the
      user name survives role chaining.

## Principles Check

Principles v1.3.0. Every MUST is satisfied. The one deviation is recorded in Complexity Tracking.

- **Govern Data Access by Default**:
  - **Pass.** Every attribute-role grant carries the tenant term and is an LF-tag expression grant.
  - Native grants are named-resource grants, the documented-exception category. They are limited
    by construction to resources carrying the tenant tag: the reconciler's own LF permissions are
    grantable only within the tenant expression, so it cannot grant outside the tenant (FR-009).
  - Unmapped or missing tags grant nothing (FR-006).
  - Data zone and tenant labels cannot be driven by a mapping (FR-003).
  - The column roll-up and inheritance rules are unchanged for `attribute_role`, and the
    reconciler reimplements them for `native_grant`. The harness equivalence case proves both
    methods match.
- **Embed Compliance into the Architecture**:
  - **Pass.** No-cost controls only.
  - Session tags are recorded in the existing CloudTrail trail, which has the same retention,
    encryption, and Region as today.
  - A mapping's regulations must be a subset of the tenant's regulations (FR-004).
- **Optimize for Cost Efficiency**:
  - **Pass.** There is no always-on compute. The reconciler is event-driven and scheduled
    pay-per-use, and exists only with `native_grant` mappings.
  - The cost output includes it.
- **Protect Data Durability and Recoverability**:
  - **Pass / N/A.** No data stores change. Reconciler state is derived and rebuilt on every run.
- **Establish Resource Identity and Accountability**:
  - **Pass.** Attribute roles are named `<prefix>-<tenant>-abac-<mapping>-<value-slug>`. Names
    longer than 64 characters are truncated with a hash. They sit under the path `/lakehouse/abac/`
    and carry common tags plus `lakehouse:tenant`, `lakehouse:mapping`, and `lakehouse:label-value`.
  - The reconciler's resources carry common tags.
- **Define Small, Validated Module Contracts**:
  - **Pass.** There are two new optional inputs, both recorded in Complexity Tracking:
    - the tenant field `attribute_mappings` (default `{}`), identical in the root `var.tenants`
      and the tenant `var.tenant`;
    - the root object `abac_config` (default `{}`; role budget, trust-size limit, and None
      overrides), whose bounds are checked by `validation` blocks and passed to tenants through
      `platform_contract.effective`.
  - Every FR-004 rule is a `validation` block. The reconciler is a focused submodule.
  - The `enabled = false` flag removes everything.
  - Outputs expose only names, keys, values, and ARNs.
- **Secure by Construction**:
  - **Pass.** All trust and permission policies use `aws_iam_policy_document`. There are no
    wildcard principals.
  - The Lambda trust carries `aws:SourceAccount` and an `aws:SourceArn` confused-deputy condition.
  - Log groups are explicit, with retention and the platform KMS key. The SQS DLQ is encrypted
    with the platform KMS key.
  - Attribute roles get the reader persona policy, attached inline because the module owns them.
  - There are no secrets.
  - Lake Formation actions need `Resource: "*"`; these are suppressed with a justification
    comment, as today.
- **Validate Before Merge**:
  - **Pass.** All gates run through `make`. A new `make test-abac` target runs the Terratest
    subset, and `make test-abac-reconciler` runs the Python unit tests. Both are wired into
    `make test` and CI.
- **Make Dependencies Explicit**:
  - **Pass.** Eligible principals and trusted tag sources are input ARNs, never discovered. The
    reconciler takes its config as a generated file.
  - The new data lookup (`data.aws_iam_role` for operator-owned eligible principals, used by a
    `check` block) is in `modules/tenant/dependencies.tf`.
- **Lock Versions and Release Semantically**:
  - **Pass.** `hashicorp/archive >= 2.7` is added to `versions.tf`, and there are no new external
    modules.
  - The release is a MINOR feature (`feat(tenant): attribute mappings from session tags`), so
    `module_version` goes to v0.6.0 through release-please.
- **Environment-Driven Defaults**:
  - **Pass.** The session duration, log retention, and schedule defaults are added to
    `environment_defaults` before they are exposed.
- **Compliance Floor, Cost Ceiling**:
  - **Pass.** Trust denies and fail-closed defaults are never optional.
  - The reconciler is justified by FR-011, because the user chose both methods (Q3), and by R5,
    because there is no Terraform path. See Complexity Tracking.
- **Compose, Don't Accumulate**:
  - **Pass.** No identity provider, SCP, or claim configuration is added. These are documented
    prerequisites only.

## Infrastructure Architecture

### Compute Resources

- **No compute for `attribute_role` mappings.**
- **ABAC reconciler** (`modules/abac-reconciler`), one per tenant with at least one `native_grant`
  mapping:
  - `aws_lambda_function` `<prefix>-<tenant>-abac-reconciler`:
    - `python3.13`, `arm64`, 256 MB, timeout 300 s;
    - reserved concurrency 1;
    - X-Ray tracing off;
    - environment `TENANT`, `ACCOUNT_ID`, and `CONFIG_PATH=desired.json`. These are not secret,
      so the function sets no `kms_key_arn` and Lambda uses its AWS-owned key. A customer key
      would need extra Lambda key grants for no gain (analysis S2);
    - code from `archive_file`: `src/reconciler.py` plus `desired.json`, which is rendered by the
      tenant module from the native mappings, the tenant's databases and catalog IDs per zone,
      and the LF-tag keys.
  - **Inputs to each run**:
    - the event, carrying a table or database reference;
    - `{"action":"reconcile"}` from the schedule or Terraform;
    - `{"action":"revoke_all"}` from the Terraform destroy invocation.
  - **Algorithm** (idempotent):
    1. Load `desired.json`. On a parse or schema error, revoke nothing, grant nothing, and fail
       loudly, so access stays closed and the alarm fires.
    2. List the tenant's tables in the mapping zones per catalog, with `glue:GetTables` on
       `<account>:s3tablescatalog/<bucket>`, database `<tenant>`.
    3. For each table, read the effective table and column LF-tags. Compute, per mapping and
       eligible principal, the set of translated label values the table matches and the matching
       columns.
    4. Build the desired grant set. Each grant is
       `(principal, resource, columns, permissions=[SELECT|DESCRIBE], condition)`, plus the
       database `DESCRIBE` grants and catalog `DESCRIBE` grants if needed.
    5. List the actual grants **by tenant resource**, not by principal: `ListPermissions` with
       `Resource` set to each tenant database, and each table in **every tenant zone** (plus the
       catalog if S3 requires it), for all principals. It lists every tenant zone, not only the
       zones current native mappings use, so grants left in a zone a mapping no longer covers are
       still found (analysis G3).
       - A grant is **owned** only when its `Condition.Expression` carries the reconciler's
         ownership marker `"lakehouse-abac:<tenant>" == "lakehouse-abac:<tenant>"` (R5).
       - Grants without the marker are never touched. These include unconditioned grants (static
         personas, attribute roles) and conditioned grants made by stewards by hand.
       - Because ownership comes from the marker, not from the current `desired.json`, grants to
         principals removed from a mapping (or from a removed mapping) are still found and
         revoked (FR-018).
    6. Grant the missing grants and revoke the extra ones. Revokes run before grants for the same
       resource.
    7. Emit a structured JSON log line with counts and duration. A custom metric
       `ReconcileErrors` is used by the alarm.
  - **Triggers**:
    - an EventBridge rule on the CloudTrail events from R8, filtered to the tenant's database names
      and catalog IDs;
    - an EventBridge schedule, `rate(15 minutes)`;
    - `aws_lambda_invocation.reconcile`, with input carrying the `desired.json` hash so any config
      change re-invokes it, and `lifecycle_scope = "CRUD"`, so destroy sends `revoke_all` before
      the function is deleted.
  - **Retries**: asynchronous invocations use 2 retries and an `aws_sqs_queue` DLQ (KMS-encrypted,
    14-day retention).
- **CloudWatch alarm** (only when `alarms_enabled` is set): Lambda `Errors >= 1` or DLQ
  `ApproximateNumberOfMessagesVisible >= 1`, sent to the platform alarm SNS topic. It reuses the
  pattern in `modules/tenant/alarms.tf`.

### Data Storage

- **No new data stores.** Tables, buckets, and keys are unchanged.
- **Desired state**: `desired.json` inside the Lambda package, a few KB at the scalability
  limits. It contains no secrets or PII: tag values are organizational attribute values that the
  tenant declares in configuration.
- **Reconciler logs**: `/aws/lambda/<prefix>-<tenant>-abac-reconciler`, created explicitly with
  environment retention (30 or 365 days) and the platform KMS key.
- **Audit**: the existing account CloudTrail trail (module prerequisite). The README audit section
  adds the STS events (`AssumeRole*`, `TagSession`) and notes that they carry session tag values.

### Networking

No changes. The Lambda runs outside a VPC, because it calls only regional AWS APIs (Lake
Formation, Glue, and CloudWatch). This matches the module's lack of network foundations
(Compose, Don't Accumulate). Consumers who need private endpoints can wrap the module.
Attaching the Lambda to a VPC is not exposed (no new input).

### Security

**Mapping schema** (added to the tenant type in both `variables.tf` files):

```hcl
attribute_mappings = optional(map(object({
  session_tag_key     = string                    # e.g. "Department"
  label               = string                    # "domain" | "sensitivity" | "regulation"
  values              = map(list(string))         # tag value -> label values (regulation names for "regulation")
  zones               = optional(list(string))    # default: tenant zones
  eligible_principals = list(string)              # IAM role/user ARNs in the deployment account
  method              = optional(string, "attribute_role")  # or "native_grant"
  sensitivity_values  = optional(list(string))    # static dims; required unless label = "sensitivity"
  regulations         = optional(set(string), [])
  domains             = optional(list(string))    # static domain restriction when label != "domain"
  trusted_tag_sources = optional(list(string), []) # SAML/OIDC provider or role ARNs allowed to set the key
})), {})
```

**Validation** (FR-004). These are `validation` blocks in `modules/tenant/variables.tf`, each
message naming the tenant, mapping, and value. A mapping fails when:

- the key is not a valid session tag key: it must match
  `^[\p{L}\p{Z}\p{N}_.:/=+\-@]{1,128}$`, approximated by an ASCII-class regex;
- the key starts with `aws:` (provider-reserved) or `lakehouse:` (platform-reserved, used for role
  tags);
- `label` is not `domain`, `sensitivity`, or `regulation`. Data zone and tenant labels are
  rejected by name;
- a translated value is not in the platform vocabulary for that label;
- a translated sensitivity value is above the tenant ceiling;
- a translated or static regulation is not among the tenant's regulations;
- a static `sensitivity_values` entry is above the ceiling, or is missing when `label` is not
  `sensitivity`;
- a zone is not among the tenant's zones;
- `eligible_principals` is empty, a principal is not an IAM role or user ARN in
  `platform.account_id`, or a principal contains wildcards;
- `method` is not `attribute_role` or `native_grant`;
- ambiguous derivation: two mappings drive the same label from different keys and their eligible
  principal sets intersect;
- a tag value or key is empty, or the `values` map is empty;
- **row-filter bypass**: an eligible principal is a row-filtered reader's principal. It mirrors
  the existing writer and steward rule, because union semantics would bypass the filter;
- `trusted_tag_sources` entries are not SAML or OIDC provider ARNs, or role ARNs.

Scalability limits are enforced: at most 20 mappings per tenant and at most 100 tag values per
mapping.

**Attribute roles** (`modules/tenant/abac.tf`), one per (mapping, distinct translated label value)
for `attribute_role` mappings:

- `aws_iam_role` with:
  - path `/lakehouse/abac/`;
  - `max_session_duration = effective.abac_session_duration_seconds`;
  - the platform permissions boundary when configured
    (`account_settings_config.permissions_boundary_arn`, reused).
- The trust policy (`data.aws_iam_policy_document.abac_trust`) has three statements:
  1. **Allow** `sts:AssumeRole` and `sts:SetSourceIdentity` for `Principal.AWS` = the eligible
     principals, with the condition `StringEquals aws:PrincipalTag/<key>` = the tag values whose
     translation includes this label value.
  2. **Deny** `sts:TagSession` for the same principals when
     `ForAnyValue:StringEquals aws:TagKeys` contains any mapped key of the tenant, so no session
     can bring or override a mapped key.
  3. **Deny** `sts:AssumeRole` when `aws:PrincipalTag/<key>` is absent (`Null = true`), as
     defense in depth.
  4. **Conditional, decided by S7 and D1**: when every entry in the mapping's
     `trusted_tag_sources` is an IAM SAML or OIDC provider ARN and S7 confirms the key, the Allow
     statement adds `StringEquals aws:FederatedProvider` = those providers.
- `aws_iam_role_policy` with the existing reader persona document: Glue catalog read,
  `lakeformation:GetDataAccess`, the tenant workgroup (not DML), the results prefix, and the
  results key through `kms:ViaService`. There are no write, label, or grant actions (FR-008).
- `aws_lakeformation_permissions` × 2, reusing the reader grant shape:
  - `DESCRIBE` on databases (tenant term and zones);
  - `SELECT` and `DESCRIBE` on tables, with the expression tenant term + zones + driven label =
    the value + static dimensions + the row-filter exclusion keys.
  - These are produced by merging synthetic entries into `local.reader_grants`, so the existing
    resources and roll-up logic are reused. There is no second copy of the expression builder.
  - For `label = "regulation"`, the driven regulation key is `["no","yes"]` and the others are
    `["no"]`, unless they are in the static `regulations`.
- Resource count per mapping = distinct translated label values × (1 role + 1 inline policy +
  2 LF grants). This is linear in label values and independent of the number of identities.

**Reconciler IAM** (`modules/abac-reconciler/iam.tf`):

- The Lambda execution role trusts `lambda.amazonaws.com` with `aws:SourceAccount` and
  `aws:SourceArn` = the function ARN.
- It is allowed:
  - `lakeformation:GrantPermissions`, `RevokePermissions`, `ListPermissions`,
    `GetResourceLFTags`, and `BatchGrantPermissions` / `BatchRevokePermissions` on `*`
    (Lake Formation has no resource-level permissions);
  - `glue:GetCatalog`, `GetDatabase`, `GetTables`, and `GetTable` on the tenant's catalog and
    database ARNs;
  - `logs:CreateLogStream` and `PutLogEvents` on its log group;
  - `sqs:SendMessage` on its DLQ;
  - `kms:GenerateDataKey` and `Decrypt` through `logs` and `sqs` on the platform key.
- **Lake Formation scope (FR-009)**: the tenant module grants the reconciler role
  `permissions = ["SELECT","DESCRIBE"]` and `permissions_with_grant_option = ["SELECT","DESCRIBE"]`
  through LF-tag expressions on tables and databases with the tenant term and **all of the
  tenant's zones**. It also gets `DESCRIBE` on the tenant's LF-tag keys. The reconciler can
  therefore only pass on read access to this tenant's resources. It is **not** a data-lake admin.
  - The scope covers all tenant zones, not only the native mappings' zones, so it does not change
    when a mapping's zones change (analysis G3).
  - Terraform updates the scope grants before the reconcile invocation runs. If the scope narrowed
    with a mapping, the reconciler would lose the grant option it needs to see and revoke its own
    grants in the dropped zone, and they would be left behind (FR-018).
  - The scope changes only when the tenant's own zones change, or when the reconciler is removed.
    In that case the destroy-time `revoke_all` runs first.
- *Sandbox S6*: confirm that a principal with grantable LF-TBAC permissions can make conditioned
  named-resource grants, since ABAC grants "need grantable permissions on the resource".

**Native grants** (made by the reconciler, never grantable):

- Tables: `SELECT` on `TableWithColumns` (the matching columns) and `DESCRIBE` on the table.
- Databases: `DESCRIBE` on each tenant database in the mapping zones, with the same condition (all
  tag values of the mapping).
- The principal is each eligible principal (R3), and the condition is built per R1.

**Operator-owned eligible principals** (FR-013):

- A new output, `abac_trust_statements`, gives the recommended trust policy fragment per eligible
  principal:
  - allow `sts:TagSession` only from the declared `trusted_tag_sources`, with
    `aws:RequestTag/<key>` present;
  - deny `sts:TagSession` with any mapped key from any other principal;
  - mark the mapped keys non-transitive.

  It follows the existing `verify/docs/persona-trust-statement.json` pattern.
- A `check` block reads `data.aws_iam_role` for each eligible principal and warns (it does not
  fail) when the trust policy allows `sts:TagSession` to a principal outside `trusted_tag_sources`.
  - The data source is **scoped inside the check**, so a missing role is a warning, not a plan
    failure (analysis C2).
  - A `check` holds one scoped data source, so the tenant calls a small internal submodule
    `modules/abac-eligible-check` with `for_each` over the eligible roles.
  - This is the one documented exception to centralizing lookups in `dependencies.tf`.
- The harness case is the hard gate (FR-017).
- The README documents the SCP prerequisite: deny `sts:TagSession` with mapped keys outside the
  identity provider path. The SCP itself is out of scope.

**Encryption**: The log group and the DLQ use the platform KMS key. The platform key policy gains
two statements, built with `modules/key-policy-statements`. Neither widens key use beyond the
reconciler (analysis S1):

- **Logs**: principal `logs.<region>.amazonaws.com`, with
  `ArnLike kms:EncryptionContext:aws:logs:arn` = `log-group:/aws/lambda/<prefix>-*-abac-reconciler`.
- **DLQ**: principal = the account root, but only when **both** conditions hold:
  - `kms:ViaService = sqs.<region>.amazonaws.com`;
  - `ArnLike aws:PrincipalArn` = `role/<prefix>-*-abac-reconciler` (the reconciler execution
    roles; Lambda sends DLQ messages as the function role).

  No other principal in the account gains key use through SQS. Operators who read the DLQ use the
  existing key-administrator access.

**Attribute role budget** (analysis F1):

- A root variable validation on `abac_config.role_budget` (default 1,000, the default IAM role
  quota; maximum 5,000) checks the sum, over the root `var.tenants`, of distinct translated label
  values in their `attribute_role` mappings. The plan fails if the sum is over the budget.
- Each tenant also checks its own count against the budget passed in the platform contract, which
  covers standalone tenants.
- The budget is not an account-wide guarantee, because other stacks also create roles. The README
  says so.

**Tenant isolation proof points**:

- Every attribute-role LF expression includes `tenant=member`.
- The reconciler's grantable scope is the tenant term.
- The EventBridge pattern is filtered to the tenant's databases.
- `desired.json` contains only that tenant's resources.

### Environment Configuration

| Setting | Baseline (Ephemeral/Development/Testing) | Enhanced (UAT/Production/MissionCritical) |
|---|---|---|
| `abac_session_duration_seconds` (attribute roles) | 43200 (role chaining caps effective sessions at 3600) | 3600 |
| `abac_reconciler_log_retention_days` | 30 | 365 |
| `abac_reconcile_schedule` | `rate(15 minutes)` | `rate(15 minutes)` |
| Reconciler alarm | only if `alarms_enabled` | on (follows `alarms_enabled`) |
| `force_destroy`-style teardown | n/a (grants revoked on destroy in every tier) | same |

A new root input `abac_config` sets the values that environment defaults do not cover:

```hcl
abac_config = optional(object({
  role_budget                  = optional(number, 1000)   # 1..5000
  trust_policy_max_chars       = optional(number, 2048)   # 1..4096
  session_duration_seconds     = optional(number)         # null -> environment default
  reconciler_log_retention_days = optional(number)        # null -> environment default
  reconcile_schedule           = optional(string)         # null -> environment default
}), {})
```

`environment_type = "None"` uses these overrides when they are set. Otherwise it uses the Baseline
values, following the existing `unreferenced_days` precedent. All five values are passed to tenants
through `platform_contract.effective`. The README documents each field.

Example (tfvars, domain membership from the spec Notes):

```hcl
tenants = {
  sales = {
    owner       = "sales-data@example.com"
    sensitivity = "confidential"
    attribute_mappings = {
      department_domain = {
        session_tag_key     = "Department"
        label               = "domain"
        values              = { Finance = ["finance"], FinOps = ["finance", "operations"] }
        zones               = ["consumption"]
        eligible_principals = ["arn:aws:iam::111122223333:role/analyst-federated"]
        sensitivity_values  = ["public", "internal"]
        trusted_tag_sources = ["arn:aws:iam::111122223333:saml-provider/corp-idp"]
      }
    }
  }
}
```

### Complexity Level

- **Baseline**:
  - `attribute_role` is the default and adds only IAM roles and LF grants, at no cost.
  - `native_grant` adds the reconciler (Lambda, EventBridge, a DLQ, and logs), at about USD 0.10
    a month per tenant.
  - The same security floor applies in every tier: trust denies, fail-closed behavior, and the
    harness.
- **Enhanced**: adds shorter sessions (1 h), 365-day reconciler logs, and the reconciler alarm.
- **Rationale**:
  - ABAC changes the access model, so the security controls cannot be tiered. Only operational
    durations and monitoring differ.
  - The reconciler is the only added component. It is justified by FR-011 and R5, and it exists
    only on opt-in.

### State Management

Unchanged. The backend is consumer-owned, and the module declares none.

- Attribute roles and their LF grants are in Terraform state as normal resources.
- Native grants are **not** in state. The reconciler owns them, and its desired-state hash is in
  state through `archive_file` and `aws_lambda_invocation.input`. Drift, such as a manual revoke,
  is healed within 15 minutes.
- **Destroy ordering**: `aws_lambda_invocation.reconcile` (destroy runs `revoke_all`) depends on
  the function, the role policy, and the reconciler's LF grants. Terraform therefore destroys the
  invocation first (revoke), then the LF grants, then the function.
- **Failure safety**: a failed destroy-time revoke fails the apply. The operator re-runs it, and no
  orphaned grant goes unnoticed. The harness also checks for no leftover conditioned grants after
  a mapping removal.
- **Method switch**: one apply removes the attribute roles (Terraform) and updates `desired.json`.
  If no native mapping remains, the reconciler is destroyed through `revoke_all`. Otherwise the
  re-invocation grants or revokes the difference.

## Project Structure

### Documentation (this infrastructure)

```text
specs/004-abac-session-tags/
├── spec.md              # Infrastructure specification - /iac.specify, /iac.clarify
├── plan.md              # This file - /iac.plan
├── checklists/          # Spec quality checklists
├── tasks.md             # Implementation tasks - /iac.tasks
└── sandbox-results.md   # Results of sandbox items S1–S7 (first implementation task)
```

### Source Code (repository root)

```text
.
├── variables.tf                 # var.tenants: + attribute_mappings (identical to tenant type)
├── locals.tf                    # environment_defaults: + abac_* settings; effective passed in contract
├── outputs.tf                   # + attribute_mappings (per tenant), abac_trust_statements
├── versions.tf                  # + hashicorp/archive >= 2.7
├── main.tf                      # tenant module calls unchanged (field flows through)
├── modules/
│   ├── tenant/
│   │   ├── variables.tf         # + attribute_mappings type and all FR-004 validations
│   │   ├── locals.tf            # mapping expansion: abac_role_grants, native mapping desired state
│   │   ├── abac.tf              # NEW: attribute roles, trust/policy docs, time_sleep, reconciler call,
│   │   │                        #      reconciler LF grantable scope, check block for eligible trust
│   │   ├── permissions.tf       # reader_grants merges attribute-role entries (shared expression builder)
│   │   ├── dependencies.tf      # + data.aws_iam_role for eligible principals (check block only)
│   │   ├── outputs.tf           # + attribute_mappings, abac_trust_statements
│   │   └── versions.tf          # + hashicorp/archive
│   ├── abac-eligible-check/     # NEW: one check + scoped aws_iam_role per eligible role (warning only)
│   ├── abac-reconciler/         # NEW submodule (only instantiated with native_grant mappings)
│   │   ├── main.tf              # archive_file, aws_lambda_function, aws_lambda_invocation (CRUD)
│   │   ├── events.tf            # EventBridge CloudTrail rule (tenant-filtered) + schedule + targets/permissions
│   │   ├── iam.tf               # execution role, policy documents
│   │   ├── monitoring.tf        # log group, DLQ, alarm
│   │   ├── variables.tf         # tenant, desired_state (object), kms_key_arn, log retention, schedule, tags
│   │   ├── outputs.tf           # function_arn, role_arn, log_group_name
│   │   ├── versions.tf
│   │   ├── README.md
│   │   └── src/
│   │       ├── reconciler.py    # desired vs actual diff, Cedar builder, column selection
│   │       └── test_reconciler.py
│   ├── cost-estimation/         # + reconciler line items
│   ├── deployer/                # + IAM (path /lakehouse/abac/*), Lambda, EventBridge, SQS, logs actions
│   └── key-policy-statements/   # + logs/SQS statements for the reconciler
├── examples/
│   ├── complete/tenants.auto.tfvars     # + one attribute_role and one native_grant mapping
│   └── standalone-tenant/tenants.auto.tfvars  # + one mapping (parity)
├── test/
│   ├── abac_test.go             # NEW plan-only tests
│   ├── validation_test.go       # + FR-004 cases
│   └── deployer_test.go         # + new actions
├── verify/
│   ├── fixture/abac.tf          # NEW: idp-sim role (trusted tag source), eligible role, non-eligible role,
│   │                            #      mappings in both methods, extra labeled tables/columns
│   ├── matrix/full.yaml         # + FR-017 cases × 2 methods + equivalence case + audit check
│   └── internal/identity/       # + assume-with-session-tags, self-tag and role-chain attempts
├── Makefile                     # + test-abac, test-abac-reconciler; lint gains bandit
├── .github/workflows/terraform-ci.yml   # runs the new targets
└── README.md                    # Attribute Mappings section, trusted-tag-source prerequisites, audit correlation
```

**Structure Decision**: The existing organized Terraform module layout (root plus focused
submodules under `modules/`) is kept. Attribute-role logic lives in the tenant module, because it
is per tenant and must behave identically in standalone deployments. The reconciler is a separate
submodule, because it is a distinct responsibility with its own runtime code, and the tenant
module instantiates it conditionally (`count`).

## Sandbox Confirmation (first implementation task, S1–S7)

These run in sandbox account `492637581429` before the dependent tasks. Results go in
`sandbox-results.md`.

1. **S1**:
   - Confirm that `GrantPermissions` with a role-ARN principal and a `Condition` works and is
     evaluated against that role's session tags.
   - Confirm that Cedar `contains` on a set literal is supported.
   - Find out whether `context` exposes the principal ARN. This decides R3.
   - Confirm that the ownership-marker tautology is accepted and returned verbatim by
     `ListPermissions`. This decides R5, marker or ledger.
2. **S2**: Check that the `python3.13` Lambda runtime's boto3 accepts `Condition`. If it does not,
   bundle a pinned boto3.
3. **S3**: Check whether conditioned table grants need explicit catalog-level `DESCRIBE` on
   `s3tablescatalog/<bucket>` as well as on the database for Athena to list tables.
4. **S4**: Check that a conditioned `TableWithColumns` grant is accepted and hides other columns.
   If it is not, switch to column-only data cells filters.
5. **S5**: Measure the latency from CloudTrail to EventBridge to the reconciler for
   `AddLFTagsToResource` and `glue:CreateTable` on S3 Tables catalogs (5-minute SLO).
6. **S6**: Check that a non-admin principal with grantable LF-TBAC `SELECT` and `DESCRIBE` can make
   conditioned named-resource grants within that scope, and is refused outside it.

7. **S7** (attribute-role trust, the default method). Check that:
   - an eligible session with a non-transitive mapped tag can assume a candidate attribute role
     (the `modules/abac-trust-policy` statements);
   - a session with a non-matching value is denied;
   - a session with a **transitive** mapped tag succeeds or fails. Record which;
   - an eligible session that self-assumes its own role with a mapped tag cannot then reach the
     attribute role, when the eligible role trust follows `abac_trust_statements`;
   - `aws:FederatedProvider`, when present, can restrict the chained call to an IAM SAML or OIDC
     provider. This decides D1.

**If S1 or S6 fails**: implement `attribute_role` fully. Add a validation that rejects
`native_grant` with a message naming the sandbox finding, and propose a spec amendment through
`/iac.clarify`.

**If S7 shows that transitive mapped tags are blocked**: keep the Deny. Document non-transitive
mapped keys as a prerequisite, which `abac_trust_statements` already recommends. The harness
covers the transitive case as an expected denial.

## Spec Deviations

- **D1** (FR-012 tag provenance, pending S7)
  - FR-012 requires that, for identities the platform creates, mapped keys are set only by the
    tenant's declared trusted sources.
  - An attribute role sees only its caller, the eligible principal's session. It cannot see who
    tagged that session, except through `aws:FederatedProvider` when the session came from an IAM
    SAML or OIDC provider.
  - **Resolution**:
    - Where S7 confirms the key, and a mapping's `trusted_tag_sources` are all provider ARNs,
      attribute-role trust enforces provenance directly.
    - Otherwise, provenance is enforced at the eligible principal: by its trust policy
      (`abac_trust_statements`), the `check` block warning, and the FR-017 self-tag and
      role-chain harness cases, which are the release gate. This is FR-013 behavior applied to
      FR-012.
  - After S7, the T009 decision task records the outcome here and amends `spec.md` FR-012 to
    match, with a dated note.
  - `trusted_tag_sources` is per mapping (finer than the spec's "the tenant declares"). FR-012
    wording is updated in the same amendment.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| Runtime component (reconciler Lambda) applying LF grants outside Terraform state | FR-011 requires the native attribute grant method (clarification Q3). No provider (aws 6.75.0, awscc 1.112.0) or CloudFormation exposes `Condition`, and native grants must follow table create, drop, and relabel within 5 minutes, which Terraform cannot do. | A `terraform_data` + AWS CLI `local-exec` cannot react to table changes or heal drift, and needs the CLI on every runner. Offering only `attribute_role` contradicts Q3. |
| New provider `hashicorp/archive` | Packages the reconciler source and the generated `desired.json` deterministically. | A prebuilt zip committed to the repo cannot carry per-tenant desired state. Passing the state as Lambda environment variables hits the 4 KB limit at the scalability targets. |
| New IAM roles per (mapping, label value) | The default `attribute_role` method needs a distinct LF principal per label value to keep LF-TBAC (auto-coverage, column roll-up) with no compute. | One role per tag value would grow with tag values instead of label values. Using `native_grant` for everything would bring the reconciler cost and the S1 risk to every tenant. |
| Platform key policy and deployer grants by naming pattern (`<prefix>-*-abac-reconciler`) | The root writes the key policy and deployer policy but cannot see standalone tenants' reconcilers. | Per-tenant keys would add USD 1 a month per tenant and break the shared-key model. Naming is enforced by a validation in `modules/abac-reconciler`. |
| New tenant input `attribute_mappings` | FR-001 and FR-002 require tenant-declared mappings in both entry points. It is optional, defaults to `{}`, and a tenant without mappings plans exactly as v0.5.0. | Separate per-mapping variables would break the data-driven tenant model (principles: tenants are data-driven inputs). |
| New root input `abac_config` | Gives the IAM role budget (F1), the trust-size limit (F2), and `environment_type = None` overrides for session, log-retention, and schedule defaults (C1). Every field is optional and bounded by validations. | Hard-coded limits would fail accounts with raised quotas. Spreading the fields across existing `*_config` objects would mix unrelated concerns. |
| Reconciler supporting resources: execution role and policy, log group, DLQ and queue policy, two EventBridge rules with targets and permissions, a Lambda event-invoke config, the invocation, three alarms, and three grantable LF scope grants | Needed by FR-011 (native method), the NFR Performance (5-minute event path), and NFR Availability (schedule, retries, DLQ, staleness alarm). The principles require explicit log groups and encrypted queues. | No subset meets the 5-minute SLO and fail-closed recovery together. They exist only when a tenant has a `native_grant` mapping. |
| Submodule `modules/abac-eligible-check` | FR-013 asks for a warning about the trust of operator-owned eligible roles. A scoped data source in a `check` is the only way to read a role that may not exist without failing the plan, and a `check` holds just one scoped data source, so `for_each` needs a module. | A top-level `data.aws_iam_role` fails the plan when a role is missing (analysis C2). |
| Attribute-role inline policies (`aws_iam_role_policy.abac`) | The module owns the attribute roles, so it attaches the existing reader persona document itself (FR-008). | Leaving them unattached, as with operator-owned personas, would make the roles unusable. |
| Named-resource grants (native method) | Lake Formation ABAC cannot use LF-tag policies (R2). The reconciler is limited to the tenant term by its grantable scope. | There is no tag-policy alternative for conditioned grants. |
