---

description: "Implementation tasks for Attribute-Based Access from Identity Session Tags"
---

# Tasks: Attribute-Based Access from Identity Session Tags

**Input**: Design documents from `/specs/004-abac-session-tags/`
**Prerequisites**: plan.md, spec.md (no research.md, architecture.md, modules.md, or quickstart.md)

**Organization**: Tasks run in this dependency order:

1. Sandbox Confirmation and Setup
2. Foundation: the mapping contract and its validation
3. Identity: attribute roles
4. Reconciler: the native grant method
5. Operations: outputs, cost, deployer, monitoring
6. Examples and contract tests
7. Verification harness
8. Polish

Like 001 and 003, this module has **no network tier**: every service is a Regional AWS public
endpoint, and the reconciler Lambda runs outside a VPC (plan, Networking). The tier that would hold
networking holds the tenant mapping contract instead, because every later tier depends on it.

## Format: `[ID] [P?] Description`

- **[ID]**: Sequential task number (T001, T002, T003...)
- **[P]**: Can run in parallel (different files, no dependencies) - optional
- **Description**: Clear action with exact file path included

## Path Conventions

- The module lives at the **repository root** (Registry layout). Do not use `iac/`.
- Submodules go in `modules/<name>/`, examples in `examples/<name>/`, Terratest in `test/`, and the
  verification harness in `verify/`.
- **All validation runs through `make` targets** (principles, Validate Before Merge). Never invoke
  `terraform`, `tflint`, `terraform-docs`, or `go test` directly.
- **Never run `terraform apply` or `terraform destroy` for the module itself.** Sandbox applies use
  only the `make verify-*` targets, and scratch configurations under the session scratchpad, and
  need the user's go-ahead.
- Every policy uses `aws_iam_policy_document`, never inline JSON. Reference other resources through
  resource attributes, module outputs, the platform contract, or inputs, never through ARNs built
  from naming conventions. The one exception is the fixture pattern already documented in
  `verify/fixture/platform.tf`. Follow the comment and section-header style in `AGENTS.md`.
- **Platform/tenant boundary** (001): everything in this feature is tenant-scoped and lives in
  `modules/tenant` or in submodules it calls. The root only passes the field through, adds
  contract defaults, and aggregates outputs.
- **Type parity**: the root `var.tenants` element type and `modules/tenant` `var.tenant` must stay
  identical. `test/tenancy_test.go` asserts this.
- **Tagging** (bd memory `data-tags-data-at-rest-only`): new roles, Lambda, queues, rules, and log
  groups get `common_tags` only, never `data_tags`.
- Requirement IDs (FR-xxx) refer to `spec.md`. R-, S- and Complexity Tracking references refer to
  `plan.md`.

---

## Phase 1: Sandbox Confirmation and Setup

**Purpose**: Confirm the undocumented AWS behaviors that the `native_grant` method (S1–S6) and the
session-tag trust (S7) depend on, then add the shared defaults and provider. Design changes found here are recorded in
`plan.md` before Phase 2 starts.

- [x] T001 Create `specs/004-abac-session-tags/sandbox-results.md` with one section for each plan
  sandbox item S1–S7. Each section has the fields *Command*, *Observed*, *Date*, and
  *Design impact*. Add a final section, *Decision*, with these choices:
  - `native_grant` kept;
  - `native_grant` kept with the IAMPrincipals + principal-ARN fallback;
  - `native_grant` rejected (plan, decision rule).
- [x] T002 Write a throwaway scratch configuration under the session scratchpad, not in the repo.
  Ask the user before applying it. It creates in sandbox `492637581429` (us-east-1):
  - a role `abac-s-eligible`, trusting the runner with `sts:AssumeRole` and `sts:TagSession`;
  - a role `abac-s-other` with the same trust;
  - one S3 Tables namespace with two Iceberg tables, `t_fin` and `t_mkt`;
  - LF-tags `s_domain=finance` on `t_fin` and `s_domain=marketing` on `t_mkt`;
  - a column on `t_fin` tagged `s_sens=restricted`.

  Record the resource names in `sandbox-results.md`. Every later sandbox task reuses this scratch
  setup, and T009 destroys it.
- [x] T003 Sandbox item **S1**. Using the AWS CLI as a data-lake admin, run
  `aws lakeformation grant-permissions` with:
  - principal = the `abac-s-eligible` role ARN;
  - resource = table `t_fin`;
  - `--permissions SELECT DESCRIBE`;
  - `--condition '{"Expression":"context.iam.principalTags.hasTag(\"Department\") && [\"Finance\",\"FinOps\"].contains(context.iam.principalTags.getTag(\"Department\"))"}'`.

  Then, through Athena `SELECT` on `t_fin`, check that:
  - the eligible role assumed with `Department=Finance` reads the table;
  - the same role with `Department=Sales` or no tag is denied;
  - `abac-s-other` with `Department=Finance` is denied.

  Record whether a role-ARN principal with a condition is accepted, and whether `contains` works.
  If it is rejected, retry with an `||` chain.

  Repeat the grant with the ownership marker appended:
  `&& "lakehouse-abac:s" == "lakehouse-abac:s"`. Then run `aws lakeformation list-permissions` on
  `t_fin` and record whether `Condition.Expression` comes back **verbatim** and whether access is
  unchanged. This decides plan R5: marker, or the DynamoDB ledger fallback. Also record whether any `context` attribute exposes
  the principal ARN: try `context.iam.principalArn` and the variants listed in
  `aws lakeformation analyze-access` output. This decides R3.

  **Already found by S8 (plan, 2026-12-31)**: a role-ARN principal with a condition is rejected,
  and no condition can reference the ARN. Run the Athena checks with the grant to
  `<account>:IAMPrincipals`, the condition prefixed with the eligibility term for tenant `s`
  (`lakehouse:abac-eligible:s = true`), and that IAM tag on `abac-s-eligible` only. Record whether
  the role's IAM tag appears in `principalTags` for a real session, and that `abac-s-other` with
  `Department=Finance` is denied.
- [x] T004 Sandbox item **S2**. Deploy a one-line scratch Lambda on `python3.13` `arm64` that prints
  `boto3.__version__`. It also calls `botocore` model introspection to check that the
  `GrantPermissions` input shape has a `Condition` member. Record the result. If `Condition` is
  missing, record the minimum boto3 version that has it, to be bundled in T027.
- [x] T005 Sandbox item **S3**. With only the S1 conditioned table grant, run Athena
  `SHOW TABLES` and `SELECT` as the eligible session. Then:
  1. add a conditioned `DESCRIBE` on the namespace database, and retry;
  2. add a conditioned `DESCRIBE` on catalog `<account>:s3tablescatalog/<bucket>`, and retry.

  Record the minimum set of grants that lets Athena list and query the table.
- [x] T006 Sandbox item **S4**. Grant the eligible role, with the same condition, `SELECT` on
  `TableWithColumns` for `t_fin` excluding the restricted column. Check that:
  - `SELECT *` returns only the granted columns;
  - selecting the restricted column fails.

  If a conditioned `TableWithColumns` is rejected, repeat with a column-only data cells filter, and
  record which shape works (plan R4).
- [x] T007 Sandbox items **S5** and **S6**. Measure S5 first, then check S6.
  1. **S5**: Create a scratch EventBridge rule with source `aws.lakeformation` / `aws.glue`,
     `detail-type` "AWS API Call via CloudTrail", and event names `AddLFTagsToResource`,
     `RemoveLFTagsFromResource`, `CreateTable`, `DeleteTable`, and `UpdateTable`. Its target is a
     CloudWatch Logs group. Relabel `t_mkt`, create and drop a third table, then record for each
     event:
     - the event-to-log latency;
     - the `detail.requestParameters` shape, the catalog ID and database fields used for tenant
       filtering in T030.
  2. **S6**: Give a scratch role `abac-s-grantor` (not a data-lake admin) `SELECT` and `DESCRIBE`
     with grant option through an LF-tag expression covering `s_domain=finance`. As that role:
     - make the S1 conditioned grant on `t_fin`, which must succeed;
     - make it on `t_mkt`, which must fail.
- [x] T008 Sandbox item **S7** (session-tag trust; analysis S3, S4; D15). In the T002
  scratch configuration, add a role `abac-s-attr` whose trust is the rendered
  `modules/abac-trust-policy` statements. Write them by hand for now, to the plan Security text,
  with eligible principal = `abac-s-eligible`, `tag_key = Department`, and
  `tag_values = ["Finance","FinOps"]`.

  From a runner session that acts as the tag source, check each case:
  1. `abac-s-eligible` with **non-transitive** `Department=Finance` assumes `abac-s-attr`, and
     should succeed;
  2. the same with `Department=Sales`, which should be denied;
  3. the same with `Department=Finance` passed as a **transitive** tag. Record whether the chained
     `AssumeRole` is treated as `sts:TagSession` and blocked by the Deny;
  4. an `abac-s-eligible` session that tries `sts:AssumeRole` on its own role with
     `Department=Finance` (self-tag). Record the result with and without the recommended eligible
     trust from plan Security (`abac_trust_statements`);
  5. where an IAM SAML or OIDC provider exists in the sandbox, or a scratch OIDC provider can be
     created, whether `aws:FederatedProvider` is present on the chained call and can restrict it.
     If neither is available, record "unverified" and keep D1 at "provenance at the eligible
     principal".
  6. under the default `native_grant` (D15): a scratch role `abac-s-tagger` with
     `sts:TagSession` permission assumes `abac-s-eligible` directly with self-set
     `EmployeeId=other` and `Department=Finance`, and an `abac-s-eligible` session chains into
     `abac-s-eligible` with the same tags. Record both, with and without the
     `abac_trust_statements` fragment on `abac-s-eligible`. With the fragment both must be denied;
     this is the FR-013 release gate.

  Record every result in the S7 section of `specs/004-abac-session-tags/sandbox-results.md`.
- [x] T080 Sandbox item **S9** (describe-only mappings, plan S9). In the T002 scratch setup, grant
  `DESCRIBE` only on `t_fin`: once through an LF-tag expression to `abac-s-eligible`, once to
  `IAMPrincipals` with the eligibility condition. Check with `aws lakeformation analyze-access` and
  from Athena that the table is listed, record which column metadata `glue:GetTable` returns
  (including the `s_sens=restricted` column), and that `SELECT` is denied. Record the result in
  `sandbox-results.md` under S9.
- [x] T009 Record the T003–T008 results in `specs/004-abac-session-tags/sandbox-results.md` and fill
  in its *Decision* section.
  - **If S1 or S6 failed**: update `plan.md`, Research Findings R3 and Complexity Tracking,
    following the decision rule.
    - Skip T024–T032, T069, T074, and T076 entirely, drop `row_filter` from T075 and the row-filter
      cases from T079, and make `attribute_role` the schema default (T014
      rule 12, spec FR-011).
    - Skip only the native-only parts of these tasks:
      - T033: `reconciler_function_arn` is always null;
      - T037: no reconciler cost line;
      - T038: drop the `AbacPassReconcilerRole`, `AbacReconcilerLambda`, `AbacEvents`,
        `AbacQueue`, and `AbacLogs` statements;
      - T039: drop both key-policy statements;
      - T041: no `native_grant` mapping;
      - T043: drop `TestAbacNativeCreatesReconciler` and `TestAbacMethodSwitch`;
      - T047–T055: drop the `abac_ng` persona, the reconciler fixture, the equivalence case,
        re-derivation, and the teardown check.
    - Implement the validation in T014 that rejects `method = "native_grant"`.
  - **If the S1 marker check failed**: switch T025 and T026 to the DynamoDB ledger (plan R5
    fallback), and add the ledger table to T027 (`main.tf`, `iam.tf`), T038, and T037.
  - Update R1, R4, and R5 in `plan.md` with the confirmed expression, column-grant, and ownership
    shapes.
  - Using the S7 results (T008), update plan R6 and spec deviation D1, and amend
    `spec.md` FR-012 with a dated note: either provenance through `aws:FederatedProvider`, or
    provenance at the eligible principal. Set the `federated_providers` behavior of T018
    accordingly.

  Then, with the user's go-ahead, destroy the T002 scratch configuration.
- [x] T010 Amend `plan.md` (Security and Project Structure) to add the pure-data submodule
  `modules/abac-trust-policy`. It renders the attribute-role trust policy and has no resources, so
  `modules/tenant` and `verify/fixture/abac.tf` use one definition (FR-017 tests the shipped
  policy). Add a row to Complexity Tracking with the justification *"harness tests the shipped trust
  document, not a copy"*.
- [x] T011 [P] Edit `versions.tf`, `modules/tenant/versions.tf`, and every `examples/*/versions.tf`
  to add `archive = { source = "hashicorp/archive", version = ">= 2.7" }`. Run `make test-providers`
  so the offline provider cache and lock files include it.
- [x] T012 Edit `locals.tf`:
  - Add to every `environment_defaults` entry:
    - `abac_session_duration_seconds`: 43200 for None, Ephemeral, Development, and Testing; 3600
      for UAT, Production, and MissionCritical;
    - `abac_reconciler_log_retention_days`: 30 for Baseline, 365 for Enhanced; None uses
      `var.monitoring_config.log_retention_days` if that field exists, otherwise 30;
    - `abac_reconcile_schedule = "rate(15 minutes)"`.
  - In `effective_config`, let a non-null `var.abac_config.session_duration_seconds`,
    `reconciler_log_retention_days`, or `reconcile_schedule` override the environment default
    (same null-check pattern as the existing overrides). For None, use these overrides or the
    Baseline values, following the `unreferenced_days` precedent.
  - Add to `local.platform_contract.effective` the three fields, plus:
    - `abac_permissions_boundary_arn = var.account_settings_config.permissions_boundary_arn`;
    - `abac_role_budget = var.abac_config.role_budget`;
    - `abac_trust_policy_max_chars = var.abac_config.trust_policy_max_chars`.
  - Comment that adding contract fields is a minor change.
- [x] T013 Edit `modules/tenant/variables.tf` `var.platform.effective` to accept the six new fields
  as `optional(...)`, with the Baseline defaults (`43200`, `30`, `"rate(15 minutes)"`, `""`,
  `1000`, `2048`), so contracts published by v0.5.0 still parse. In the same task, edit the root
  `variables.tf` to add `abac_config` exactly as in plan Environment Configuration, with
  validations:
  - `role_budget` is in 1..5000;
  - `trust_policy_max_chars` is in 1..4096;
  - `session_duration_seconds` is null or in 3600..43200;
  - `reconciler_log_retention_days` is null or a CloudWatch Logs retention value;
  - `reconcile_schedule` is null or matches `^(rate|cron)\(`. Run `make check`. This is the setup checkpoint.

**Checkpoint**: Sandbox decision recorded and plan amended. Providers and contract defaults are in
place.

---

## Phase 2: Foundation Tier (Mapping Contract, FR-001 to FR-004, FR-007)

**Purpose**: The `attribute_mappings` input and every plan-time rule. Everything after this reads
the normalized locals defined here.

- [x] T014 Edit `modules/tenant/variables.tf` `var.tenant` to add `attribute_mappings` exactly as in
  plan Security, *Mapping schema*, with default `{}`. Add `validation` blocks, each with an
  `error_message` naming `Tenant ${var.name}`, the mapping key, and the offending value or list
  (Success Criteria: Code Validation). A mapping fails when:
  1. `session_tag_key` does not match
     `^[A-Za-z0-9 _.:/=+\-@]{1,128}$` (ASCII approximation of the IAM tag-key class);
  2. `session_tag_key` starts with `aws:` (case-insensitive) or `lakehouse:`;
  3. `label` is not in `["domain","sensitivity","regulation"]`. The message names data zone and
     tenant labels explicitly as never drivable (FR-003);
  4. `values` is empty, or any tag value is empty, or any translated list is empty;
  5. a translated value is not in the platform vocabulary:
     - `domain`: `var.platform.lf_tags.domain.values`;
     - `sensitivity`: `var.platform.lf_tags.sensitivity.values`;
     - `regulation`: `keys(var.platform.lf_tags.regulations)`;
  6. a translated sensitivity value is above `var.tenant.sensitivity` (rank by index);
  7. a translated regulation, or a static `regulations` entry, is not in `var.tenant.regulations`;
  8. `sensitivity_values` is null when `label != "sensitivity"`, or contains a value that is not a
     platform value or that is above the ceiling;
  9. `domains` contains a value that is not a platform domain;
  10. a `zones` entry is not one of the tenant's zones;
  11. `eligible_principals` is empty, or an entry does not match
      `^arn:aws[a-z-]*:iam::${var.platform.account_id}:(role|user)/[^*?]+$`. Identity-store
      principals are rejected by this pattern (spec Assumptions);
  12. `method` is not in `["attribute_role","native_grant"]`. If T009 rejected `native_grant`,
      only `attribute_role` is allowed, and the message cites `sandbox-results.md`. The schema
      default is `native_grant` (D13); if T009 rejected it, the default is `attribute_role`;
  13. two mappings drive the same `label` from different `session_tag_key`s and their
      `eligible_principals` intersect (ambiguous derivation). The message names both mappings;
  14. an eligible principal is the principal of any reader named in `var.tenant.row_filters`
      (row-filter bypass, plan Security);
  15. a `trusted_tag_sources` entry does not match
      `^arn:aws[a-z-]*:iam::[0-9]{12}:(saml-provider|oidc-provider|role)/.+$`;
  16. there are more than 20 mappings, or a mapping has more than 100 tag values (NFR Scalability).
- [x] T015 Edit the root `variables.tf` `var.tenants` element type to add the identical
  `attribute_mappings` field. Do not duplicate the per-mapping validations: the tenant module is
  the single validation point for them. Extend the description with one line on attribute
  mappings.

  Add the one cross-tenant rule (plan, *Attribute role budget*; analysis F1) as a `validation` on
  `var.abac_config` in `variables.tf`. It fails when
  `sum([for t in values(var.tenants) : sum(concat([0], [for m in values(t.attribute_mappings) : length(distinct(flatten(values(m.values)))) if m.method == "attribute_role"]))])`
  exceeds `var.abac_config.role_budget`. The message gives the total, the budget, and the top three
  tenants by count, and points to the IAM role quota.
- [x] T016 Edit `modules/tenant/locals.tf` to add the normalized mapping locals:
  - `abac_mappings`: each mapping with `zones` defaulted to `sort(tolist(local.zones))`, `method`
    and `domains` as given, `sensitivity_values` resolved, and `label_key`. The `label_key` is the
    platform LF-tag key for `domain` or `sensitivity`. For `regulation` it is null, because each
    translated regulation selects its own key.
  - `abac_label_values`: per mapping, `distinct(flatten(values(m.values)))`.
  - `abac_tag_values_for`: map `"<mapping>/<label value>" => sort([tag values whose translation contains that label value])`.
  - `abac_role_entries`: for `attribute_role` mappings only, keyed `"<mapping>/<label value>"`,
    each with `mapping`, `label_value`, `zones`, `tag_key`, `tag_values`, `eligible_principals`,
    and the reader-shaped dimensions (`sensitivity_values`, `regulations`, `domains`):
    - for `label = "domain"`, `domains = [label_value]`;
    - for `label = "sensitivity"`, `sensitivity_values = [label_value]`;
    - for `label = "regulation"`, `regulations = setunion(static, [label_value])`.
  - `abac_native_mappings`: the `native_grant` subset. `abac_native_enabled = length(...) > 0`.
  - `abac_mapped_tag_keys`: the distinct `session_tag_key`s of all mappings in the tenant.
  - `abac_role_name`: per role entry,
    `substr("${local.name_prefix}-${var.name}-abac-${mapping}-${slug(label_value)}", 0, 55)`
    plus `-${substr(md5(key),0,8)}` when it was truncated. Here `slug` lowercases and replaces
    characters outside `[a-z0-9-]` with `-`.
- [x] T066 Edit `modules/tenant/variables.tf` and the root `variables.tf` to add
  `require_session_tags = optional(map(list(string)), {})` to the mapping object (plan Security, D4).
  Add T014-style validations: each key passes rules 1 and 2, differs from `session_tag_key`, and has
  a non-empty list of non-empty values. In `modules/tenant/locals.tf`, carry `require_session_tags`
  into `abac_mappings` and `abac_role_entries`, and add its keys to `abac_mapped_tag_keys`.
- [x] T067 Add `variable "abac_attribute_mappings"` (`map(map(<mapping object>))`, default `{}`) to
  the root `variables.tf` and `modules/tenant/variables.tf` (plan *Generated mappings input*, FR-001,
  D2). Root: pass each tenant `{ (name) = try(var.abac_attribute_mappings[name], {}) }`, and
  validate that every key is in `var.tenants`. Tenant: rewrite the T014 and T066 validations to range
  over `merge(var.tenant.attribute_mappings, try(var.abac_attribute_mappings[var.name], {}))`, and
  add rules: no mapping name in both maps, and no key other than `var.name`. Point `abac_mappings`
  in `locals.tf` at the merged map, recording `source = "configured" | "generated"`.
- [x] T075 Edit `modules/tenant/variables.tf` and the root `variables.tf` to add `access`
  (default `"read"`) and `row_filter` to the mapping object (plan Security), with the plan's
  validations: `access` values; `row_filter` only with `native_grant` and `read`; non-empty
  `columns` with RLS attachment types; expression length at most 2,048; referenced
  `${context.iam.<key>}` not `aws:` or `lakehouse:`; and the union rule (an eligible principal of a
  row-filter mapping is not a static reader, a row-filtered reader, or an eligible principal of
  another mapping with a different filter in overlapping zones). In `locals.tf`, add referenced keys
  to `abac_mapped_tag_keys` and carry `access` and `row_filter` into the normalized locals.
- [x] T017 Run `make check` and `make test-validation`. Existing validation tests must still pass.
  This is the foundation checkpoint.

**Checkpoint**: The mapping contract is accepted in both entry points, and the normalized locals
exist.

---

## Phase 3: Identity Tier (Attribute Roles, FR-005, FR-006, FR-008 to FR-010, FR-012)

**Purpose**: The `attribute_role` fallback method: IAM roles, their trust, their read-only policy,
and their LF-tag grants.

- [x] T018 [P] Create the pure-data submodule `modules/abac-trust-policy/` (from T010):
  - `versions.tf`: Terraform `>= 1.11`, `hashicorp/aws >= 6.59.0`.
  - `variables.tf`: `eligible_principals` (list), `tag_key` (string), `tag_values` (list),
    `mapped_tag_keys` (list), `federated_providers` (list, default `[]`), and `partition`
    (string).
  - `main.tf`: `data "aws_iam_policy_document" "this"` with three statements:
    - **AllowEligibleWithMappedTag**: `Allow`, actions `sts:AssumeRole` and
      `sts:SetSourceIdentity`, principals `AWS` = `eligible_principals`, condition
      `StringEquals aws:PrincipalTag/<tag_key>` = `tag_values`. When `federated_providers` is
      non-empty, it adds a second condition, `StringEquals aws:FederatedProvider` =
      `federated_providers` (plan D1, used only if S7 confirmed it).
    - **DenyMappedSessionTags**: `Deny`, action `sts:TagSession`, principals `AWS` =
      `eligible_principals`, condition `ForAnyValue:StringEquals aws:TagKeys` = `mapped_tag_keys`.
    - **DenyWithoutMappedTag**: `Deny`, action `sts:AssumeRole`, principals `AWS` =
      `eligible_principals`, condition `Null aws:PrincipalTag/<tag_key> = "true"`.
  - `outputs.tf`: `json` and `length` (`length(data...json)`).
  - `README.md`: generated by terraform-docs, plus one paragraph on why it is a separate module.
- [x] T019 Create `modules/tenant/abac.tf` with section headers per `AGENTS.md`:
  - `module "abac_trust"`, `for_each = local.abac_role_entries`, source `../abac-trust-policy`. Its
    `federated_providers` are the mapping's `trusted_tag_sources` when all of them are
    `saml-provider/` or `oidc-provider/` ARNs **and** the T009 decision enabled D1 enforcement.
    Otherwise it gets `[]`.
  - `aws_iam_role.abac`, `for_each = local.abac_role_entries`:
    - `name = local.abac_role_name[each.key]`, `path = "/lakehouse/abac/"`;
    - `assume_role_policy = module.abac_trust[each.key].json`;
    - `max_session_duration = local.effective.abac_session_duration_seconds`;
    - `permissions_boundary` = the contract `abac_permissions_boundary_arn` when it is non-empty;
    - `tags = merge(local.tags, { "lakehouse:tenant" = var.name, "lakehouse:mapping" = each.value.mapping, "lakehouse:label-value" = each.value.label_value })`.

    Add two `lifecycle.precondition`s:
    - `module.abac_trust[each.key].length <= local.effective.abac_trust_policy_max_chars`. The
      default is 2,048, the default IAM quota. The message names the tenant, mapping, label value,
      and length, and tells the operator to split the mapping or raise the quota and
      `abac_config.trust_policy_max_chars` (plan R6, analysis F2).
    - `length(local.abac_role_entries) <= local.effective.abac_role_budget`. This is the
      per-tenant budget, which also covers standalone tenants (analysis F1).
  - `aws_iam_role_policy.abac`, `for_each = local.abac_role_entries`: policy =
    `data.aws_iam_policy_document.persona["abac/${each.key}"].json`.
  - `time_sleep.abac_role_propagation`: `create_duration = "15s"`, triggers = the role ARNs, only
    when `length(local.abac_role_entries) > 0`.
- [x] T020 Edit `modules/tenant/iam-documents.tf`: extend `local.personas` with
  `{ for k in keys(local.abac_role_entries) : "abac/${k}" => { persona = "reader" } }`, so attribute
  roles get exactly the reader document: no DML workgroup, no write, label, or grant actions
  (FR-008). Keep `output "persona_policy_json"` excluding the `abac/` keys, because the module
  attaches those itself. Filter them in `modules/tenant/outputs.tf`.
- [x] T021 Edit `modules/tenant/locals.tf` and `modules/tenant/permissions.tf` so attribute roles
  reuse the reader grant resources:
  - In `locals.tf`, rename the current `reader_grants` to `static_reader_grants`. Define
    `reader_grants = merge(local.static_reader_grants, { for k, e in local.abac_role_entries : "abac/${k}" => { principal_arn = aws_iam_role.abac[k].arn, zones = e.zones, sensitivity_values = e.sensitivity_values, regulations = e.regulations, domains = e.domains } })`.
  - The `for_each` keys stay known at plan, because they come from config keys.
  - Extend `reader_row_filter_keys` so `abac/` entries get `[]`. T014 rule 14 guarantees that no
    eligible principal is row-filtered, and attribute roles are never row-filter readers.
  - In `permissions.tf`, add `time_sleep.abac_role_propagation` to the `depends_on` of
    `aws_lakeformation_permissions.reader_database` and `reader_table`.
  - Check that `local.reader_expressions` yields, for a domain mapping:
    tenant term + zones + sensitivity + every regulation key `["no"]` (or `["no","yes"]` for
    static regulations) + `domain = [label_value]`.
  - **No-mapping invariance**: with `attribute_mappings = {}`, the resource addresses
    `aws_lakeformation_permissions.reader_*["<reader key>"]` must stay unchanged, so no `moved`
    blocks are needed. T042 checks this.
- [x] T022 Edit `modules/tenant/abac.tf` to add the `sts:SourceIdentity` passthrough. The trust
  statement allows `sts:SetSourceIdentity` (T018), so a source identity set at federation survives
  role chaining into the attribute role (FR-015, plan R9). Comment the reason.
- [x] T068 Edit `modules/abac-trust-policy/` to add `required_tags` (`map(list(string))`, default
  `{}`). **AllowEligibleWithMappedTag** adds `StringEquals aws:PrincipalTag/<K2>` per key;
  **DenyMappedSessionTags** covers the required keys (passed in `mapped_tag_keys` by T066); add one
  **DenyWithoutRequiredTag** `Null` statement per required key. Pass `each.value.require_session_tags`
  from `module "abac_trust"` in `modules/tenant/abac.tf`. The T019 trust-size precondition covers the
  larger document.
- [x] T077 Edit the synthetic `reader_grants` entries from T021 so an `attribute_role` mapping with
  `access = "describe"` gets `DESCRIBE` only on tables (databases unchanged). Add a plan-only
  assertion to T043's test list.
- [x] T023 Run `make check` and `make lint`. This is the identity checkpoint.

**Checkpoint**: Attribute roles plan with correct trust, policy, and LF-tag grants. Tenants without
mappings are unchanged.

---

## Phase 4: Reconciler Tier (Native Grant Method, FR-011, FR-018, FR-019, NFR Performance and Availability)

**Purpose**: `modules/abac-reconciler` and its tenant wiring. Skip T024–T032 if T009 rejected
`native_grant`. T009 lists the native-only parts of later tasks that are skipped too.

- [x] T024 Edit `modules/tenant/locals.tf` to add `abac_desired_state`, used only when
  `local.abac_native_enabled`. It is an object rendered to `desired.json`:
  - `version = 1`, `tenant = var.name`, `account_id`;
  - `tenant_tag = { key = local.tenant_tag_key, value = "member" }`;
  - `zone_key`;
  - `zones = { for z in local.zones : z => { catalog_id = local.catalog_id[z], database = var.name } }`;
  - `lf_keys = { sensitivity, domain, regulations }`;
  - `sensitivity_order = var.platform.lf_tags.sensitivity.values`;
  - `mappings`: per native mapping, `session_tag_key`, `label`, `values`, `zones`,
    `eligible_principals`, `sensitivity_values`, `regulations`, and `domains`.

  Use stable key ordering (`sort`) so the JSON, and therefore the code hash, only changes when the
  config does.
- [x] T025 [P] Create `modules/abac-reconciler/src/reconciler.py` (standard library plus boto3
  only) with a `handler(event, context)` and these pure functions, each unit-testable:
  - `load_desired(path)`: validates `version` and the required fields. Raises `ConfigError` on any
    problem, and the handler then makes **no** grant or revoke calls (fail closed).
  - `cedar_condition(tenant, tag_key, tag_values)`: uses the expression form confirmed in T003. It
    escapes `"` and `\`, sorts the values, and always appends the ownership marker
    `&& "lakehouse-abac:<tenant>" == "lakehouse-abac:<tenant>"` (plan R5).
  - `is_owned(grant, tenant)`: true only when `grant["Condition"]["Expression"]` ends with that
    tenant's marker.
  - `effective_labels(table_tags, column_tags, database_tags)`: applies the 001 rules. Columns
    inherit table tags, tables inherit database tags, and a missing value falls back to the
    database (most restrictive) value. Table visibility is assessed at the table's rolled-up
    labels.
  - `matches(mapping, label_value, labels)`: true when tenant tag = member, zone ∈ mapping zones,
    the driven label = `label_value` (for regulation: that regulation key ∈ {no,yes} and all other
    regulation keys ∈ allowed), sensitivity ∈ allowed, and domain ∈ allowed (when restricted).
  - `desired_grants(state, tables)`: returns a set of
    `(principal, resource_type, resource_id, columns|None, permissions, condition)`:
    - per (mapping, eligible principal, table): `SELECT` on the matching columns
      (`TableWithColumns`, or a data filter per T006), plus `DESCRIBE` on the table. The
      condition ORs every tag value whose translated label values match the table;
    - plus `DESCRIBE` on each tenant database in the mapping zones, and on the catalog if T005
      requires it, conditioned on all of the mapping's tag values.
  - `actual_grants(lf, glue, state)`: enumerates **resources, not principals** (plan Compute step 5,
    analysis G1). It calls `list_permissions` with `Resource` = each tenant database, and each table
    listed by `glue.get_tables` in every zone in `state.zones` (plus the catalog if S3 requires
    it), with **no principal filter**, and keeps only entries where `is_owned` is true.
    - Unmarked grants are never returned, so static personas, attribute roles, and conditioned
      grants made by stewards by hand are never touched (analysis G2).
    - Grants to principals that are no longer in any mapping are still returned, so they are
      revoked.
    - `state.zones` lists every tenant zone, not only the current native-mapping zones, so a
      zone removed from a mapping is still cleaned up.
  - `reconcile(lf, glue, state, revoke_all=False)`: computes the diff, revokes first and then
    grants, and batches where `batch_*` is available. It never grants with
    `PermissionsWithGrantOption` (FR-008). With `revoke_all`, the desired set is empty.
  - The handler first maps `event.get("tf", {}).get("action") == "delete"` (sent by
    `aws_lambda_invocation` with `lifecycle_scope = "CRUD"`) to `revoke_all`. It then routes on
    `event.get("action")`:
    - `reconcile` (schedule or Terraform);
    - `revoke_all` (Terraform destroy);
    - otherwise an EventBridge CloudTrail event, which triggers a full tenant reconcile. It is
      simple and idempotent, and the tenant size keeps it within 300 s at the limits.
  - It emits one JSON log line with `granted`, `revoked`, `tables`, and `duration_ms`. On any AWS
    error it raises, so async retries and the DLQ take over, and puts the metric
    `Lakehouse/ABAC ReconcileErrors{Tenant}` = 1 through embedded metric format.
  - On every **successful** reconcile it puts `Lakehouse/ABAC ReconcileSuccess{Tenant}` = 1
    through embedded metric format. The staleness alarm in T027 uses it (analysis C7).
- [x] T026 [P] Create `modules/abac-reconciler/src/test_reconciler.py` (`unittest` plus
  `botocore.stub.Stubber`, offline). It covers:
  - malformed config → no AWS calls;
  - the Cedar escaping and value ordering;
  - the column inheritance and roll-up cases (a table-level restricted column hidden; an unlabeled
    column inheriting the database ceiling);
  - a regulation-driven match;
  - a changed tag translation → revoke old, grant new;
  - a removed mapping → revoke only marked grants;
  - **a principal removed from a mapping** (it is no longer in `desired.json`) → its marked grant
    is found by resource listing and revoked (analysis G1);
  - **a conditioned grant without the marker** (made by a steward) → left untouched, even when its
    principal and resource match a desired grant (analysis G2);
  - **another tenant's marker** → left untouched;
  - `revoke_all`, including the `tf.action = "delete"` routing;
  - an unconditioned grant in the list output that is left untouched;
  - two tenants' resources never mixed: the state lists only one tenant's catalogs.
- [x] T027 Create the `modules/abac-reconciler/` Terraform files:
  - `versions.tf`: `aws >= 6.59.0`, `archive >= 2.7`.
  - `variables.tf`:
    - `name` (function name), `tenant`, `account_id`, `partition`, `region`;
    - `desired_state` (any, encoded with `jsonencode`), `zone_catalog_ids` (map),
      `database_name`;
    - `kms_key_arn`, `log_retention_days`, `schedule_expression`;
    - `alarms_enabled`, `alarm_sns_topic_arn`;
    - `permissions_boundary_arn`, `tags`.

    Validate that `schedule_expression` matches `^(rate|cron)\(`.
  - `main.tf`:
    - `data "archive_file" "this"` with `source { filename = "reconciler.py", content = file("${path.module}/src/reconciler.py") }`
      and `source { filename = "desired.json", content = jsonencode(var.desired_state) }`, output
      under `${path.root}/.terraform/tmp/`. If T004 found boto3 too old, add a vendored boto3 layer
      built by a new `make abac-reconciler-deps` target and record it in `plan.md`.
    - `aws_lambda_function.this`: `python3.13`, `arm64`, 256 MB, 300 s,
      `reserved_concurrent_executions = 1`, `handler = "reconciler.handler"`, env
      `CONFIG_PATH = "desired.json"`, `logging_config.log_group` = the explicit log group,
      `dead_letter_config.target_arn` = the DLQ.
      - **No `kms_key_arn`**: the environment variables are not secret, and a customer key would
        need Lambda key grants (plan Compute, analysis S2).
      - Add a Checkov suppression with that justification, if Checkov flags it.
      - Add a validation in `variables.tf` that `name` ends with `-abac-reconciler`, so the key
        policy and deployer naming patterns (T038, T039) cannot drift.
    - `aws_lambda_function_event_invoke_config.this`: `maximum_retry_attempts = 2`,
      `on_failure` = the DLQ.
    - `aws_lambda_invocation.reconcile`: `lifecycle_scope = "CRUD"`,
      `input = jsonencode({ action = "reconcile", hash = data.archive_file.this.output_base64sha256 })`,
      and `terraform_key = "tf"`. Document that on destroy the Lambda receives `tf.action = "delete"`.
      The handler maps that to `revoke_all` (T025). Its `depends_on` lists the role policy and
      the log group.
  - `iam.tf`:
    - the execution role trust for `lambda.amazonaws.com`, with
      `aws:SourceAccount = var.account_id` and
      `ArnLike aws:SourceArn = arn:<partition>:lambda:<region>:<account>:function:<name>`
      (built from inputs, because the function depends on the role);
    - the inline policy per plan Security, *Reconciler IAM*:
      - LF actions on `*`, with a Checkov suppression comment;
      - Glue `GetCatalog`, `GetDatabase`, `GetTables`, and `GetTable` on the catalog, database, and
        table ARNs built from `zone_catalog_ids` and `database_name`;
      - `logs:CreateLogStream` and `PutLogEvents` on the log group ARN `:*`;
      - `sqs:SendMessage` on the DLQ;
      - `kms:GenerateDataKey` and `Decrypt` on `var.kms_key_arn`, with
        `kms:ViaService = sqs.<region>.amazonaws.com`, for sending to the DLQ. The log group is
        encrypted by the Logs service principal, so the role needs no Logs key grant.
  - `events.tf`:
    - `aws_cloudwatch_event_rule.catalog_changes`: event pattern sources
      `["aws.glue","aws.lakeformation","aws.s3tables"]`, `detail-type` "AWS API Call via
      CloudTrail", the event names from T007, and `detail.requestParameters` filtered to this
      tenant's database name and catalog IDs, using the field paths recorded in T007.
    - `aws_cloudwatch_event_rule.schedule` with `schedule_expression`.
    - Targets for both, and `aws_lambda_permission` for `events.amazonaws.com`, each with
      `source_arn` = its rule.
  - `monitoring.tf`:
    - `aws_cloudwatch_log_group.this`: `/aws/lambda/<name>`, retention, and KMS key;
    - `aws_sqs_queue.dlq`: `kms_master_key_id = var.kms_key_arn`,
      `message_retention_seconds = 1209600`, plus a queue policy that denies non-TLS access;
    - `aws_cloudwatch_metric_alarm.errors` and `dlq`, created only with `alarms_enabled`, with
      `alarm_actions = [var.alarm_sns_topic_arn]`.
    - `aws_cloudwatch_metric_alarm.stale` (NFR Availability, analysis C7), created only with
      `alarms_enabled`. It fires when `Sum(ReconcileSuccess)` < 1 over 2 consecutive 15-minute
      periods (30 minutes without a successful run), with `treat_missing_data = "breaching"` and
      the same alarm actions. Its description states that relabeled-up tables or columns may keep
      native grants until the reconciler recovers.
  - `outputs.tf`: `function_arn`, `role_arn`, `log_group_name`, `dlq_arn`.
- [x] T028 Edit `modules/tenant/abac.tf` to add `module "abac_reconciler"`:
  - `count = local.abac_native_enabled ? 1 : 0`, `source = "../abac-reconciler"`;
  - `name = "${local.name_prefix}-${var.name}-abac-reconciler"`;
  - `desired_state = local.abac_desired_state`;
  - `kms_key_arn = var.platform.kms_key_arn`;
  - `alarm_sns_topic_arn = var.platform.alarm_sns_topic_arn`;
  - `alarms_enabled = local.effective.alarms_enabled`;
  - retention, schedule, and boundary from `local.effective`.

  Add a precondition that the function name is at most 64 characters.
- [x] T029 Edit `modules/tenant/abac.tf` to give the reconciler its bounded grantable scope (FR-009,
  plan S6), with `count`-guarded resources that depend on `aws_lakeformation_resource_lf_tags.database`
  and `terraform_data.admin_guard`:
  - `aws_lakeformation_permissions.abac_reconciler_database`: principal = the reconciler role ARN,
    `permissions = ["DESCRIBE"]`, `permissions_with_grant_option = ["DESCRIBE"]`, `lf_tag_policy`
    DATABASE with the tenant term + **all tenant zones** (`sort(tolist(local.zones))`), not the
    native mappings' zones. Comment why: if the scope narrowed in place when a mapping drops a
    zone, the reconciler would lose sight of its own grants there before the invocation runs
    (plan Security, *Reconciler IAM*; analysis G3).
  - `aws_lakeformation_permissions.abac_reconciler_table`: the same for TABLE, with `SELECT` and
    `DESCRIBE` both granted and grantable.
  - If T005 requires catalog-level `DESCRIBE`, add a named `catalog_resource` grant on each zone
    catalog with `DESCRIBE` grantable, and comment it as a documented named-resource exception.
  - ~~`aws_lakeformation_permissions.abac_reconciler_tag`~~ (removed after T055; see awslkhs-33w4.3): `DESCRIBE` on the tenant tag key and the
    zone, sensitivity, domain, and regulation keys, so it can read resource LF-tags.

  Make `module.abac_reconciler`'s `aws_lambda_invocation` run after these grants: pass a
  `grants_ready` input (a list of the grant IDs) that the invocation's `input` includes. Destroy
  then runs `revoke_all` before the scope grants are removed. Comment the ordering (plan, State
  Management).
- [x] T030 Edit `modules/abac-reconciler/events.tf` with the exact CloudTrail field paths recorded
  in T007. Add a comment citing `sandbox-results.md` S5.
- [x] T031 Add the `test-abac-reconciler` target to `Makefile`:
  `cd modules/abac-reconciler/src && python3 -I -m unittest discover -v -s . -p 'test_reconciler.py'`
  (`-I` drops the current directory from `sys.path`, so a bare module name is not found). It fails with a
  message when `python3` is missing. Make `test` depend on it. Add `bandit -r modules/abac-reconciler/src -x test_reconciler.py`
  to `lint`. A missing tool fails with an install hint and does not count as a skip that passes.
- [x] T069 Edit the T024 `abac_desired_state` to carry each native mapping's `require_session_tags`,
  and `modules/abac-reconciler/src/reconciler.py` to AND them into the condition (plan R1): per key,
  `context.iam.principalTags.hasTag("K2") && [..].contains(context.iam.principalTags.getTag("K2"))`,
  placed before the ownership marker. In `test_reconciler.py`, add cases: two required keys, the
  marker still parsed with required tags present, and a change to required values replacing (revoke,
  then grant) the conditioned grants.
- [x] T074 Edit `reconciler.py` and `test_reconciler.py` for the R3 outcome (FR-007 amended):
  `desired_grants` grants to `<account>:IAMPrincipals`, one grant per (mapping, resource), not per
  eligible principal; `cedar_condition` takes the tenant and always starts with the eligibility
  term for `lakehouse:abac-eligible:<tenant>`, before the mapped and required tags and the marker;
  `access = "describe"` mappings get `DESCRIBE` only. Tests: the eligibility term is present and
  first; two eligible principals produce one grant; the marker still parses.
- [x] T076 Add RLS management to `reconciler.py` (plan Compute step 4a, FR-020): ensure policy
  `<prefix>-<tenant>-abac-<mapping>` with the mapping's expression and columns (update it when they
  change), and one LF-tag-expression attachment per eligible principal (tenant term + mapping
  zones). List the tenant's policies by name prefix; detach and delete the extra ones; `revoke_all`
  removes all. Extend the T027 execution role with `lakeformation:CreateRLSPolicy`,
  `UpdateRLSPolicy`, `DeleteRLSPolicy`, `GetRLSPolicy`, `ListRLSPolicies`, `AttachRLSPolicy`,
  `DetachRLSPolicy`, and `ListRLSPolicyAttachments`, and the T038 deployer if Terraform calls any.
  Tests: create, update on expression change, extra attachment removed, `revoke_all`, and a filter
  never attached as a default policy.
- [x] T032 Run `make test-abac-reconciler`, `make check`, and `make lint`. This is the reconciler
  checkpoint.

**Checkpoint**: A `native_grant` mapping plans a reconciler with bounded scope. Without one, no
reconciler resource exists.

---

## Phase 5: Operations Tier (Outputs, Trust Guidance, Cost, Deployer, FR-013 to FR-016)

**Purpose**: The access-review output, guidance for operator-owned principals, cost lines, and the
deployer permissions.

- [x] T033 [P] Edit `modules/tenant/outputs.tf` to add `output "attribute_mappings"` (FR-016). It is
  keyed by mapping and contains:
  - `session_tag_key`, `label`, `values`, `zones`, `eligible_principals`, `method`;
  - `static = { sensitivity_values, regulations, domains }`;
  - `access_roles`: a map of label value to role ARN, for `attribute_role`, or `{}`;
  - `reconciler_function_arn`: for `native_grant`, or null.
- [x] T034 [P] Edit `modules/tenant/outputs.tf` to add `output "abac_trust_statements"` (FR-013).
  It gives, per distinct eligible principal, the recommended trust-policy JSON fragment from a new
  `data.aws_iam_policy_document.eligible_trust_guidance` in `modules/tenant/abac.tf`:
  - **AllowTagSessionFromTrustedSources**: `sts:TagSession` for the union of that principal's
    mappings' `trusted_tag_sources`, with `aws:RequestTag/<key>` present. Use `Federated`
    principals for saml and oidc providers, and `AWS` for roles.
  - **DenyMappedTagsFromOthers**: deny `sts:TagSession` when `aws:TagKeys` contains a mapped key
    and the principal is not a trusted source.
  - **NonTransitiveMappedTags**: deny `sts:TagSession` when `sts:TransitiveTagKeys` contains a
    mapped key.

  Copy the format of `verify/docs/persona-trust-statement.json` in the output description.
- [x] T070 Edit `output "attribute_mappings"` from T033 to add `require_session_tags` and `source`
  (`configured` or `generated`) per mapping (FR-016), and the T034 `abac_trust_statements` to cover
  the required keys.
- [x] T078 Edit the T034 `abac_trust_statements` to deny `sts:TagSession` with
  `lakehouse:abac-eligible:*` from every principal, and the T035 check to warn when a `native_grant`
  eligible principal lacks the IAM tag `lakehouse:abac-eligible:<tenant> = true` (read from the
  scoped `data.aws_iam_role` tags). Add `output "abac_eligibility_tag"` (`{ key, value }`) to
  `modules/tenant/outputs.tf` and aggregate it at the root in T036.
- [x] T035 Add a `check "abac_eligible_trust"` block in `modules/tenant/abac.tf`, with a
  **scoped** data source inside it: `data "aws_iam_role" "eligible"`. A `check` block allows only
  one scoped data source, so iterating over roles needs one `check` per role. Generate them with a
  small internal submodule `modules/abac-eligible-check/` (one `check` with its scoped data
  source, `for_each` over the distinct eligible roles, users skipped), keyed by role name parsed
  from the ARN. This is the one parse of an input ARN, and it is documented.

  A scoped data source turns a missing or unreadable role into a **warning**, not a plan failure
  (analysis C2). Add a comment in `modules/tenant/dependencies.tf` recording this as the one
  documented exception to centralizing lookups there (principles: Make Dependencies Explicit).
  The check warns, and never fails, when
  a role's `assume_role_policy` allows `sts:TagSession` to a principal outside the declared
  `trusted_tag_sources`, or when `trusted_tag_sources` is empty. The message names the tenant,
  mapping, and role, and points to `abac_trust_statements`.
- [x] T036 Edit `outputs.tf` (root) to add:
  - `attribute_mappings = { for t, m in module.tenant : t => m.attribute_mappings }`;
  - `abac_trust_statements` aggregated the same way.

  Both are empty maps when `enabled = false` (FR-019).
- [x] T037 [P] Edit `modules/cost-estimation/variables.tf`, `locals.tf`, and `main.tf` to add
  `abac_reconciler_count` (number, default 0, validation ≥ 0). It produces:
  - a usage-based line `abac_reconciler`: Lambda requests and GB-seconds for about 3,000 scheduled
    runs plus 1,000 event runs a month at 2 s and 256 MB, priced from the Pricing API with the same
    lookup pattern as the existing lines (fallback constant rates documented in a comment);
  - CloudWatch Logs ingestion of about 50 MB a month;
  - an SQS line at about USD 0.

  Pass `abac_reconciler_count = local.abac_native_enabled ? 1 : 0` from `modules/tenant/main.tf`.
  Make the alarm count include the reconciler's alarms when alarms are enabled (three: errors,
  dead-letter queue, and staleness from T027).
- [x] T038 [P] Edit `modules/deployer/main.tf` (and `modules/deployer/variables.tf` only if a new
  scope flag is needed) to add these statements:
  - **AbacRoles**: `iam:CreateRole`, `DeleteRole`, `GetRole`, `UpdateRole`,
    `UpdateAssumeRolePolicy`, `TagRole`, `UntagRole`, `PutRolePolicy`, `GetRolePolicy`,
    `DeleteRolePolicy`, `ListRolePolicies`, `ListAttachedRolePolicies`,
    `ListInstanceProfilesForRole`, and `PutRolePermissionsBoundary`, on
    `arn:<p>:iam::<acct>:role/lakehouse/abac/<prefix>-*` and the reconciler role ARN pattern
    `role/<prefix>-*-abac-reconciler*`.
  - **AbacPassReconcilerRole**: `iam:PassRole` with `iam:PassedToService = lambda.amazonaws.com`.
  - **AbacReconcilerLambda**: Lambda create, get, update code and configuration, delete, tag,
    `PutFunctionConcurrency`, `Put/GetFunctionEventInvokeConfig`, `AddPermission`,
    `RemovePermission`, `InvokeFunction`, `ListVersionsByFunction`, and `GetPolicy`, on
    `function:<prefix>-*-abac-reconciler`.
  - **AbacEvents**: `events:PutRule`, `DeleteRule`, `DescribeRule`, `PutTargets`,
    `RemoveTargets`, `ListTargetsByRule`, `TagResource`, and `ListTagsForResource`, on
    `rule/<prefix>-*-abac-*`.
  - **AbacQueue**: SQS create, delete, get and set attributes, tag, and list tags, on
    `<prefix>-*-abac-*`.
  - **AbacLogs**: `logs:CreateLogGroup`, `DeleteLogGroup`, `PutRetentionPolicy`,
    `AssociateKmsKey`, `TagResource`, and `ListTagsForResource`, on `/aws/lambda/<prefix>-*-abac-*`;
    plus `DescribeLogGroups` on `*`.

  The statements go in a third managed policy, `<prefix>-<scope>-deployer-abac`, because the first two
  are near the 6,144-character quota. It is created only with the new `abac_enabled` flag (default
  false; T045), so a tenant pipeline without mappings still manages no IAM. Name every new resource in T027 and T028 so it matches these patterns. Use the
  `deppolicy:generate-deployer-policy` skill to cross-check the action list for the new resource
  types and record any additions.
- [x] T039 Edit `modules/key-policy-statements/` and the platform key policy call in `kms.tf` to
  allow:
  - `logs.<region>.amazonaws.com` to use the platform key, with
    `kms:EncryptionContext:aws:logs:arn` `ArnLike arn:<p>:logs:<region>:<acct>:log-group:/aws/lambda/<prefix>-*-abac-reconciler`;
  - **AbacReconcilerDlq**: `kms:GenerateDataKey` and `kms:Decrypt` for principal = the account root,
    only when **all** of these hold (analysis S1):
    - `kms:ViaService = sqs.<region>.amazonaws.com`;
    - `kms:CallerAccount = <account>`;
    - `ArnLike aws:PrincipalArn = arn:<p>:iam::<acct>:role/<prefix>-*-abac-reconciler`.

    No other principal in the account gains use of the platform key through SQS. Do **not** add a
    `kms:CallerAccount`-only statement.

  Keep the statements unconditional on tenant config, because the root cannot see standalone
  tenants. Comment that they grant only through the service and the reconciler naming pattern
  (plan Complexity Tracking; the pattern is enforced by the T027 name validation). Add a
  `test/complete_test.go` assertion that the rendered key policy has no SQS statement without the
  `aws:PrincipalArn` condition.
- [x] T040 Run `make check` and `make lint`. This is the operations checkpoint.

**Checkpoint**: Outputs, guidance, cost, deployer, and key policy cover every new resource.

---

## Phase 6: Examples and Contract Tests (Plan-Only Terratest)

- [x] T041 [P] Edit `examples/complete/tenants.auto.tfvars` to add to an existing tenant:
  - the spec Notes mapping `department_domain` (`Department`: `Finance → [finance]`,
    `FinOps → [finance, operations]`, `consumption` zone, `attribute_role`), with values from the
    platform domain vocabulary in `examples/complete/terraform.auto.tfvars`;
  - a second mapping `clearance_sensitivity` (`Clearance` → `sensitivity`, `native_grant`, a
    different eligible principal so T014 rule 13 does not trigger).

  Update `examples/complete/outputs.tf` to expose `attribute_mappings` and `abac_trust_statements`.
  *Done 2026-12-31*: both mappings are on `sales` (so the standalone copy stays identical), and the
  example vocabulary gains `operations`. Eligible principals and tag sources must be in the
  deployment account, so the examples write `ACCOUNT_ID` and `main.tf` substitutes it after test
  overrides are merged.
- [x] T042 [P] Edit `examples/standalone-tenant/tenants.auto.tfvars` and
  `examples/standalone-tenant/outputs.tf` to add the same `department_domain` mapping (FR-001
  parity).
- [x] T043 Create `test/abac_test.go` (plan-only, unique names per run, following the
  `helpers_test.go` patterns) with:
  - `TestAbacDescribeOnlyRole` (from T077): an `attribute_role` mapping with `access = "describe"`
    plans `reader_table["abac/..."]` with `DESCRIBE` only and `reader_database` unchanged.
  - `TestAbacNoMappingsUnchanged`: the defaults example and a tenant without mappings have no
    resource addresses containing `abac`, and their `reader_*` addresses are unchanged (Success
    Criteria 1).
  - `TestAbacAttributeRoleResources`: complete example. Check that:
    - there are exactly 2 `aws_iam_role.abac` (finance, operations), each with
      `path=/lakehouse/abac/` and the Enhanced/Baseline session duration;
    - the trust JSON contains `aws:PrincipalTag/Department` with `["FinOps","Finance"]` for
      finance and `["FinOps"]` for operations, the `sts:TagSession` deny, and no wildcard
      principal;
    - the `reader_table` grant for `abac/department_domain/finance` has the expression
      `domain=[finance]` and the tenant term.
  - `TestAbacNativeCreatesReconciler`: the complete example has one `module.abac_reconciler`, with
    the event rule pattern limited to the tenant database, `reserved_concurrent_executions = 1`, and
    the reconciler LF grants `permissions_with_grant_option` ⊆ `[SELECT, DESCRIBE]` and carrying
    the tenant term.
  - `TestAbacOnlyAttributeRoleNoReconciler`: no `abac_reconciler` resources when every mapping is
    `attribute_role` (Success Criteria Operational 3).
  - `TestAbacMethodSwitch`: plan with `attribute_role`, then switch the same mapping to
    `native_grant`. The plan destroys the `aws_iam_role.abac` entries and creates the reconciler
    (FR-011).
  - `TestAbacStandaloneParity`: the standalone example plans the same `aws_iam_role.abac` keys and
    trust documents as the complete example for the same mapping.
  - `TestAbacOutput`: the `attribute_mappings` output lists every mapping field from FR-016.
  - `TestAbacScaleLimits` (analysis F1): build a tenant through `tfvars` JSON with 20 mappings × 100
    tag values, mixing methods so the total attribute-role count stays under the default budget.
    The plan succeeds within the test timeout and the `aws_iam_role.abac` count equals the
    distinct label values. Then raise the count over `abac_config.role_budget`: the root
    validation fails with the total and budget in the message. A standalone tenant over budget
    fails the tenant precondition.
  - `TestAbacTrustSizeLimit` (analysis F2): a mapping whose rendered trust exceeds 2,048 characters
    fails with the default `trust_policy_max_chars`, and plans with `trust_policy_max_chars = 4096`.
  - `TestAbacZoneNarrowing` (analysis G3): narrow the `native_grant` mapping's `zones` from
    `[curated, consumption]` to `[consumption]`. The plan leaves
    `aws_lakeformation_permissions.abac_reconciler_*` unchanged (all tenant zones) and changes only
    the reconciler code hash and invocation.
  - `TestAbacEnabledFalse` (FR-019, analysis C6): the complete example with `enabled = false` plans
    no resource whose address contains `abac`, and `attribute_mappings` and
    `abac_trust_statements` are empty maps. Removing the tenant that holds the mappings from
    `tenants` plans the destroy of every `abac` and `abac_reconciler` resource of that tenant and
    of nothing else.
  - `TestAbacFixtureParity` (analysis C4): render the module's `reader_expressions["abac/department_domain/finance"]`
    and `persona_policy` for `abac/department_domain/finance` through a test-only output in
    `examples/complete/outputs.tf`. Render the harness fixture's equivalents through
    `verify/fixture/outputs.tf`, using the `make test-verify-fixture` plan. Assert that both are
    byte-equal after JSON normalization, so FR-017 tests the shipped logic.

  *Done 2026-12-31, with three notes*: `TestAbacFixtureParity` is deferred until T079 adds the
  fixture's ABAC half (follow-up bead). A plan-only run has no prior state, so
  `TestAbacMethodSwitch` compares the two methods' plans, and the tenant-removal half of
  `TestAbacEnabledFalse` is covered by `TestAbacNoMappingsUnchanged` (every ABAC address belongs to
  the tenant with mappings). The generated-input comparison is `TestAbacGeneratedMatchesConfigured`
  (T071), and the T044 and T071 validation cases are `TestAbacInvalidMappingsFailPlan`.
- [x] T044 Edit `test/validation_test.go` to add one table-driven case per T014 rule (16 rules).
  Each asserts that the error contains the tenant name, mapping key, and offending value.
- [x] T045 [P] Edit `test/tenancy_test.go` so the type-parity test covers `attribute_mappings`, and
  `test/deployer_test.go` so it asserts the new statements and that no new statement has
  `Resource: "*"` except the documented ones.
- [x] T071 Add a generated-input case to `examples/complete`: a `tenants/sales.abac.auto.tfvars.json`
  in the authztools shape (including `require_session_tags`), loaded by the plan's `fileset` locals
  block. In `test/abac_test.go`, assert it plans identically to the same mapping written in
  `attribute_mappings`, in both entry points. In `test/validation_test.go`, add cases for the T066
  and T067 rules (name in both maps, unknown tenant key, required key equal to the session key,
  empty required values).
- [x] T046 Add the `test-abac` target to `Makefile`
  (`go test -run 'TestAbac' ./...` in `test/`, with the same flags as existing targets) and add it
  to `help`. Run `make test-abac`, `make test-validation`, `make test-tenancy`, and
  `make test-deployer`. This is the contract checkpoint.

**Checkpoint**: Plan-only tests prove the contract, invariance, both methods, and the method switch.

---

## Phase 7: Verification Harness (`verify/`, FR-015, FR-017, SLOs)

**Purpose**: Sandbox proof of every FR-017 case for both methods, plus equivalence, revocation,
re-derivation latency, and audit completeness. Fixture applies run only through `make verify-*`,
with the user's go-ahead.

- [x] T047 Create `verify/fixture/abac.tf`:
  - Role `<prefix>-idp-sim`: the trusted tag source. The runner may assume it. It may
    `sts:AssumeRole` and `sts:TagSession` into the eligible roles with `Department` and
    `Clearance` tags.
  - Roles `<prefix>-abac-eligible-ar` and `<prefix>-abac-eligible-ng`: one eligible principal per
    method. Each trust follows the `abac_trust_statements` guidance: `sts:TagSession` with mapped
    keys only from `idp-sim`; self-assume denied.
  - Role `<prefix>-abac-other`: not eligible, assumable with the same tags.
  - Per method, the module pieces under test:
    - `attribute_role`: `module "abac_trust"` (source `../../modules/abac-trust-policy`) plus
      fixture roles with the reader persona policy and label grants built like
      `grants-label.tf`. Export the rendered expression and policy JSON in
      `verify/fixture/outputs.tf` (`abac_ar_expression`, `abac_ar_policy_json`). The
      `TestAbacFixtureParity` test (T043) asserts they equal the module's, so the copy cannot
      drift (analysis C4);
    - `native_grant`: `module "abac_reconciler"` (source `../../modules/abac-reconciler`) with a
      desired state for tenant alpha.

    Both use mapping `Department: Finance → [finance], FinOps → [finance, operations]` on tenant
    alpha.
  - Variables in `verify/fixture/variables.tf` to toggle the second-stage relabel used by
    re-derivation cases.
- [x] T048 Edit `verify/fixture/labels.tf` and the seed (`verify/internal/seed/`) to add tenant
  alpha tables in the curated zone:
  - `fin_orders` (domain finance);
  - `ops_metrics` (domain operations);
  - `mkt_leads` (domain marketing);
  - on `fin_orders`, a column `ssn` tagged above the mapping's sensitivity limit, and one column
    under an undesignated regulation.

  Tenant beta gets `fin_orders` (domain finance), for isolation.
- [x] T049 Edit `verify/fixture/outputs.tf` and `verify/internal/manifest/manifest.go` to export
  the new roles, attribute role ARNs, the reconciler function name, and the mapping, so the runner
  can resolve personas `abac_ar_*` and `abac_ng_*`.
- [x] T050 Edit `verify/internal/identity/identity.go` (and `identity_test.go`) to add:
  - `AssumeWithTags(ctx, viaRoleARN, targetRoleARN, tags map[string]string)`: the runner assumes
    `idp-sim`, which then assumes the target with session tags. This simulates federation;
  - `SelfTag(ctx, roleARN, tags)`: a tagged session tries `sts:AssumeRole` on its own role, or on
    an attribute role, with mapped tags. The case expects denial or no access gain;
  - `ChainToAttributeRole(ctx, eligibleCfg, attributeRoleARN, extraTags)`.

  Each session name follows the `lfverify-<run>-<persona>` pattern for CloudTrail attribution.
- [x] T051 Edit `verify/internal/ops/` and `verify/internal/runner/dispatch.go` to add these ops:
  - `assume_attribute_role` (expect allowed or denied);
  - `set_tag_and_select` (session with given tags → select);
  - `invoke_reconciler_wait` (relabel or create a table, then poll access every 15 s up to the
    5-minute SLO, recording the latency);
  - `audit_lookup` (CloudTrail `LookupEvents` for the case's access key ID and session ARN;
    requires `GetDataAccess` or `StartQueryExecution` records with session tags present on the
    `AssumeRole*` event).
- [x] T052 Edit `verify/matrix/full.yaml` to add personas `abac_ar` and `abac_ng`, with these cases
  for **each** (FR-017):
  1. `Department=Finance` reads `alpha/fin_orders` only: `ops_metrics` and `mkt_leads` are denied,
     and so is the count of other tables;
  2. `Department=FinOps` reads `fin_orders` and `ops_metrics`;
  3. a changed tag value at the next session, with no platform apply in between (FR-010,
     Operational Validation 1). Run it as two cases:
     - **3a** `abac-<m>-tag-unmapped`: a session with `Department=Finance` reads `fin_orders`. The
       next session with `Department=Marketing` (unmapped) reads nothing; `fin_orders` is
       denied;
     - **3b** `abac-<m>-tag-switch`: a session with `Department=Finance` reads `fin_orders` only.
       The next session with `Department=FinOps` reads `fin_orders` **and** `ops_metrics`. A
       session back to `Finance` loses `ops_metrics` again;
  4. a missing tag, and a tag with different case (`finance`), grant nothing (FR-006);
  5. `beta/fin_orders` is denied (FR-009);
  6. `SELECT ssn` and the undesignated-regulation column are denied, and `SELECT *` excludes them;
  7. a self-set tag (eligible session self-assume with `Department=Finance`) is denied or gains
     nothing, and so is a role-chained tag from a non-trusted role;
  8. `INSERT`, `ALTER`, `AddLFTagsToResource`, and `GrantPermissions` are denied (FR-008);
  9. `abac-other` with `Department=Finance` gains nothing, and cannot assume an attribute role
     (FR-007).

  Add these cases too:
  - `abac-equivalence`: the visible tables and columns of `abac_ar` and `abac_ng` match for
    `Finance` and `FinOps`;
  - `abac-ng-rederive`, in the scenario phase: create `alpha/fin_new` labeled finance, which must
    be reachable within 5 minutes; relabel `fin_new` to marketing, which must be unreachable within
    5 minutes (NFR Performance, SLO Re-derivation);
  - `abac-audit`: every read in cases 1–2 has CloudTrail records with the session ARN and tag
    values (SLO Audit completeness);
  - `abac-latency`: planning time for case 1 is within 2 s of the static reader `alpha_reader` on
    the same table (NFR Performance).

  Each case carries `rule:` text citing the FR.
- [x] T072 Edit `verify/fixture/abac.tf` and `verify/matrix/full.yaml` to give the `abac_ng` mapping
  a required tag (`Employment = ["Employee"]`) and add cases (FR-017, D15):
  - a session without `Employment`, or with `Employment=Contractor`, reads nothing through the
    mapping;
  - a self-set `EmployeeId` or `Department` on the eligible role, directly or chained, is denied
    when the role follows `abac_trust_statements`. A grant here fails the run (FR-013 release gate).
- [x] T079 Edit `verify/fixture/abac.tf`, the seed, and `verify/matrix/full.yaml` (FR-017, FR-007,
  FR-020): tag the `abac_ng` eligible role with `lakehouse:abac-eligible:<tenant> = true`; give one
  native mapping a row filter `employee_id = ${context.iam.EmployeeId}` over a seeded table with an
  `employee_id` column and a second table without it; add a describe-only mapping, which must use
  `method = "attribute_role"` (a conditioned `DESCRIBE` on a named table is rejected, sandbox S3).
  Cases:
  - a role with the mapped tag but no eligibility tag reads nothing;
  - a session that sets the eligibility key as a session tag is denied by the trust fragment;
  - `EmployeeId=e1` reads only `e1` rows; no `EmployeeId` reads no rows; the table without the
    column returns no rows;
  - the describe-only (attribute role) mapping lists the table and every `SELECT` is denied.
- [x] T053 Edit `verify/internal/matrix/matrix.go`, `matrix_test.go`, and `testdata/full_valid.yaml`
  so the new ops and personas validate. Update `verify/matrix/embed_test.go` counts. Run
  `make test-verify`.
- [x] T054 Add the `verify-abac-teardown-check` step to the `verify-down` flow in `Makefile`. It
  runs after the fixture removes the native mapping, and checks with `lakeformation list-permissions`
  that no conditioned grant remains for the eligible principals (Operational Validation 6, FR-018).
  *Phase 7 implementation notes (2026-12-31)*:
  - **Module, not copies (T047)**: alpha's mappings go through `module "lakehouse"` at stage 2, so
    the sandbox exercises the shipped attribute roles, reconciler, and trust guidance directly. The
    fixture-copy outputs and `TestAbacFixtureParity` (awslkhs-c23q.1) are unnecessary: there is no
    copy to drift. The eligible roles exist from stage 1, because an attribute role's trust names
    them and IAM rejects a principal that does not exist yet. Their trust is the module's
    `abac_trust_statements` appended to an allow that also lets the role itself and `abac_other`
    tag sessions, so the guidance is what the denial cases test.
  - **Module change found by the fixture**: the eligible-role `check` block (T035) cycles with any
    caller's `depends_on = [module.lakehouse]`, which the fixture uses throughout. New
    `abac_config.eligible_trust_check` (default true) turns it off; the fixture sets false.
  - **Mappings**: `dept_ar` and `dept_ng` (T072 required tag on `dept_ng`); T079's row filter is
    `emp_rows` and the describe-only mapping is `dept_describe`, both in `alpha/raw` so they never
    overlap `dept_ng` (rule 14). The eligibility case uses the tag source persona `abac_idp`.
  - **Ops (T051)**: `set_tag_and_select` became the case field `session_tags`, so any op runs in
    a tagged session; `assume_attribute_role` also covers the self-tag and chained-tag attempts
    (`SelfTag`). Added `abac_equivalence` and `abac_latency` for the equivalence and latency cases,
    and `within_seconds` for native positive cases (reconciler SLO). Each case is a new session.
    The report's `Observed` gains `latency` (durations only, never values; FR-030 guard updated).
  - **T053**: `embed_test.go` has no counts; `TestFullMatrixAbacCoverage` guards the FR-017 cases
    for both methods instead.
  - **T054**: `lfverify abac-teardown-check` lists conditioned grants to `<account>:IAMPrincipals`
    on the run's catalogs; `verify-down` records a failure and still finishes the teardown.

- [x] T055 With the user's go-ahead, run `make verify-new-run`, `make verify-up`,
  `make verify-seed`, `make verify-full`, and the teardown in sandbox `492637581429`. Record the
  run ID, pass/fail per new case, the re-derivation latencies, and the planning-time delta in
  `specs/004-abac-session-tags/sandbox-results.md`. If a case fails, fix the module, or change the
  expectation deliberately with a dated note. Never loosen an expectation to make a run pass.
  - Done 2027-01-01: run `68a551` passed 303 of 303 with a clean teardown; results and the earlier
    runs `6cc59a`, `e86023`, `e834cf`, `0fd91a` are in `sandbox-results.md`. One expectation changed
    deliberately (`abac-ng-rows-no-column` → denied, dated note there; FR-020 amended).

**Checkpoint**: Every FR-017 case passes for both methods, along with equivalence, re-derivation,
audit, and teardown.

---

## Phase N: Polish and Cross-Cutting Concerns

- [x] T056 [P] Edit `README.md` to add an **Attribute Mappings** section:
  - the domain-membership example from the spec Notes;
  - the method comparison (attribute role vs native grant: assumption step, compute, coverage
    latency);
  - the fail-closed rules;
  - the eligibility rules;
  - the role-count and trust-size limits (IAM role quota; 4,096-character trust policy; split
    mappings);
  - why `authorized_session_tag_values` stays empty (FR-014, R7).
- [x] T057 [P] Edit `README.md` to add **Trusted Session Tag Prerequisites** (FR-013):
  - the identity provider emits the mapped keys;
  - eligible role trust per `abac_trust_statements`;
  - the recommended SCP denying `sts:TagSession` with mapped keys outside the identity provider
    path (text only, out of scope to deploy);
  - non-transitive mapped keys.

  Also extend **Audit Trail Prerequisites** with the STS events and a CloudTrail Lake / Athena
  correlation query from `AssumeRoleWithSAML.principalTags` to `GetDataAccess` by `accessKeyId`
  (FR-015).
- [x] T073 [P] Edit `README.md` to add **Generated Mappings** (FR-001, D2): the
  `abac_attribute_mappings` shape, the `fileset` locals block for several tenant files (Terraform
  neither auto-loads `tenants/*.auto.tfvars.json` nor merges a variable across files), `-var-file`
  for a standalone tenant, verifying attestations before plan, and never editing the files by hand.
  Document `require_session_tags` and that `native_grant` is the default. Also document: the
  reserved eligibility tag `lakehouse:abac-eligible:<tenant> = true` and the SCP prerequisite
  (deny `sts:TagSession` with `lakehouse:*`; limit `iam:TagRole`/`iam:UntagRole` on that key);
  `row_filter` with dynamic attributes, its fail-closed behaviour and union rule; and
  `access = "describe"`.
- [x] T058 [P] Create `modules/abac-reconciler/README.md`: purpose, triggers, idempotency, the
  fail-closed behavior, the destroy-time revoke and how to recover from a failed one, and the DLQ
  and alarm runbook. Add terraform-docs markers.
- [x] T059 [P] Edit `verify/README.md` and `verify/docs/user-guide.md` to describe the ABAC
  personas, the `idp-sim` tag source, and the new ops.
- [x] T060 [P] Edit `.github/workflows/terraform-ci.yml` to run `make test-abac-reconciler`, with a
  Python 3.13 setup step and bandit installed. `make test-abac` is already covered by `make test`.
- [x] T061 [P] Edit `AGENTS.md` to add the `modules/abac-reconciler`, `modules/abac-trust-policy`, and `modules/abac-eligible-check`
  submodules and the Python reconciler conventions (stdlib + boto3, offline unit tests).
- [x] T062 Run `make pre-commit` (format, check, lint, docs) and fix every finding. This
  regenerates the terraform-docs sections in the root and submodule READMEs.
- [x] T063 Run `make security-scan`. Fix HIGH and CRITICAL findings, or add inline suppressions
  with a justification (Lake Formation `*` resources, Lambda outside a VPC, no X-Ray). Record the
  suppressions in the PR description.
- [x] T064 Run `make validate`, the full gate. All targets must pass; a skipped tool does not count
  as passing.
- [x] T065 Mark the Success Criteria checkboxes in `spec.md` that the evidence from T043–T055
  supports. Note any spec deviation in a new **Spec Deviations** section of `plan.md`, with a date.

---

## Dependencies and Execution Order

### Phase Dependencies

- **Phase 1 (Sandbox and Setup)** has no dependencies. T003–T008 depend on T002, T009 depends on
  T003–T008, and T013 depends on T012.
- **Phase 2 (Foundation)** depends on Phase 1, because T009 may restrict the `method` validation.
- **Phase 3 (Identity)** depends on Phase 2.
- **Phase 4 (Reconciler)** depends on Phase 2. It can run in parallel with Phase 3, except that
  T028 and T029 edit `modules/tenant/abac.tf` after T019. Skip it if T009 rejected `native_grant`.
- **Phase 5 (Operations)** depends on Phases 3 and 4.
- **Phase 6 (Contract tests)** depends on Phase 5.
- **Phase 7 (Harness)** depends on Phases 3 and 4 for the modules it sources, and on Phase 6 being
  green. T055 needs the user's approval for the sandbox apply.
- **Phase N (Polish)** depends on all of the above. T062–T064 run last, in order.
- **Amendment tasks (2026-12-31, `authztools-integration.md`)**: T066 and T067 run after T016 and
  before T017. T068 follows T018 and T019. T069 follows T025 and T026. T070 follows T033 and T034.
  T071 follows T041–T043. T072 runs with T047–T052, and T073 with T056. After S8 (2026-12-31):
  T080 runs with T003–T008; T075 after T067; T077 after T021; T074 and T076 after T069; T078
  after T034 and T035; T079 with T072.

### Provisioning Order Inside a Tenant Apply

1. Platform contract (root)
2. Tenant LF-tags and database labels (existing)
3. `aws_iam_role.abac` + `aws_iam_role_policy.abac`
4. `time_sleep.abac_role_propagation`
5. `aws_lakeformation_permissions.reader_*["abac/..."]`
6. Reconciler role, log group, DLQ, and Lambda
7. Reconciler grantable LF scope (T029)
8. `aws_lambda_invocation.reconcile`, which makes the native grants
9. EventBridge rules and targets

Destroy runs in reverse: the invocation's delete runs `revoke_all` before steps 7 and 6 are
removed.

### Parallel Opportunities

- **Phase 1**: T011 runs in parallel with T002–T009, because it touches different files.
- **Phase 3 and Phase 4**: T018 (`modules/abac-trust-policy`) and T025 and T026 (Python source and
  tests) are independent of each other and of the tenant edits.
- **Phase 5**: T033 and T034 (tenant outputs) are sequential within `outputs.tf`, but each can run
  in parallel with T037 (cost-estimation) and T038 (deployer), which touch different modules.
- **Phase 6**: T041, T042, and T045 touch different files.
- **Phase N**: T056–T061 are all documentation or CI and touch different files.

Example parallel batch after T017:

```text
T018  modules/abac-trust-policy/*
T025  modules/abac-reconciler/src/reconciler.py
T026  modules/abac-reconciler/src/test_reconciler.py
```

### Validation Checkpoints

| After | Gate |
|-------|------|
| T013 | `make check` (setup) |
| T017 | `make check`, `make test-validation` (foundation) |
| T023 | `make check`, `make lint` (identity) |
| T032 | `make test-abac-reconciler`, `make check`, `make lint` (reconciler) |
| T040 | `make check`, `make lint` (operations) |
| T046 | `make test-abac`, `make test-validation`, `make test-tenancy`, `make test-deployer` (contract) |
| T053 | `make test-verify` (harness unit) |
| T055 | `make verify-full` in the sandbox (harness) |
| T064 | `make validate` (release gate) |

### Environment Order

Sandbox `492637581429` (Development, Baseline) through the `verify` fixture comes first. Consumers
then promote through their own Development, UAT, and Production deployments by bumping the module
version (v0.6.0). The module adds no environment-specific files: `environment_type` selects the
session and log defaults.

## Notes

- [P] tasks touch different files and have no dependency within the phase.
- T066–T073 were added on 2026-12-31 for the authztools integration (beads `awslkhs-xrgu.3`,
  `.4`, `.6`, `.7`), and T074–T080 after sandbox S8 (beads `awslkhs-xrgu.1`, `.2`, `.9`). Their IDs are not in execution order; the Dependencies section places them.
- The `native_grant` tasks (T024–T032, T069, plus the native-only parts listed in T009) are conditional
  on the T009 decision.
- Commit after each phase checkpoint, using conventional commits, for example
  `feat(tenant): attribute mappings from session tags`. Commit only when the user asks.
- This repo tracks work in beads: use the `iac-tasks-to-beads` skill to load this file into `bd`.
