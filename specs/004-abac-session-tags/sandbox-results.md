# Sandbox Results: Attribute-Based Access from Identity Session Tags

**Plan**: [plan.md](./plan.md), *Sandbox Confirmation* | **Tasks**: T002–T009, T080

Sandbox account `492637581429` (dev-green), `us-east-1`, 2026-12-31. Queries ran in Athena from
real `AssumeRole` sessions with session tags, using local SSO credentials (profile `dev-green`).
Grants were made with the Lake Formation API. Everything was removed afterwards (see *Cleanup*).

## Scratch setup (T002)

- **Command**: a throwaway Terraform configuration under the session scratchpad (never in the
  repo), applied with the user's go-ahead.
- **Resources**:
  - table bucket `abac-s-tables-492637581429`, namespace `abac_s`, Iceberg tables `t_fin` and
    `t_mkt` (columns `id`, `employee_id`, `region`, `secret`, `amount`; three rows each; rows 1 and 3
    have `employee_id = e1`);
  - LF-tags `s_domain` (`finance`, `marketing`) and `s_sens` (`public`, `restricted`): `t_fin`
    is `finance`, `t_mkt` is `marketing`, both `public`, and `t_fin.secret` is `restricted`;
  - Lake Formation registration of `bucket/*` with federation, as `modules/catalog-integration`
    does;
  - roles:
    - `abac-s-eligible`, carrying the role tag `lakehouse:abac-eligible:s = true`, with permissive
      self-assume (no trust fragment);
    - `abac-s-eligible2`, with the same tag and a trust that follows `abac_trust_statements`;
    - `abac-s-other`, without the tag;
    - `abac-s-attr-finance`, with plan trust statements 1 to 3;
    - `abac-s-reconciler`, non-admin;
  - Athena workgroup and results bucket;
  - EventBridge rule writing to a log group, for S5.
- **Lake Formation admin**: the SSO administrator role was added as data-lake admin with
  `PutDataLakeSettings` from a saved copy of the original settings (no admins,
  `CROSS_ACCOUNT_VERSION = 4`, `SET_CONTEXT = TRUE`), and restored from that copy afterwards.
- **Setup finding**: before registration, the account's `s3tablescatalog` bucket catalogs were
  IAM-federated. Glue calls needed `s3tables:GetTableBucket` from the caller, and LF grants had no
  effect. The module's registration is a prerequisite for both methods.

## S1: Conditioned grant shape and eligibility (T003)

- **Command**: conditioned grants to `492637581429:IAMPrincipals` with
  `hasTag/getTag("lakehouse:abac-eligible:s") == "true" && hasTag/getTag("Department") == "finance" && "lakehouse-abac:s" == "lakehouse-abac:s"`.
  The grants were `SELECT` on `TableWithColumns` of `t_fin` (all but `secret`) and `DESCRIBE` on
  `abac_s`, plus the module's one-time catalog `DESCRIBE`. Each case then ran a query as the
  session shown.
- **Observed**:

  | Session | Result |
  |---|---|
  | `abac-s-eligible`, `Department=finance` | 3 rows |
  | `abac-s-eligible`, `Department=marketing` | Denied ("Required Describe on abac_s") |
  | `abac-s-eligible`, no session tag | Denied |
  | `abac-s-other`, `Department=finance` (no eligibility role tag) | Denied |
  | `abac-s-other`, `Department=finance` + **session tag** `lakehouse:abac-eligible:s=true` | **3 rows** |
  | `abac-s-eligible`, `Department=finance` + session tag `lakehouse:abac-eligible:s=false` | Denied |

  - A role's IAM tags appear in `principalTags`, and a session tag overrides a role tag with the
    same key.
  - A conditioned grant on an LF-tag expression is rejected: "Granting permissions to attribute
    expressions for Tag-based Access Control (TBAC) resources is not supported".
  - `ListPermissions` returns the condition verbatim, ownership marker included.
  - A set literal works: `["marketing", "sales"].contains(context.iam.principalTags.getTag("Department"))`
    allowed `sales` and `marketing` and denied `finance`.
  - Earlier API-only findings (S8 run): conditions on a role-ARN principal are rejected, and
    conditions cannot reference the caller's ARN.
- **Design impact**: confirms the R3 outcome (IAMPrincipals + reserved eligibility tag), R1
  (`contains`), and R5 (marker; no ledger). The `other`-role case shows that any role whose trust
  allows unrestricted `sts:TagSession` can claim eligibility, so the SCP denying `sts:TagSession`
  with `lakehouse:*` keys is required (plan R6 outcome, spec FR-012 note).

## S2: Lambda runtime boto3 supports `Condition` (T004)

- **Command**: a throwaway `python3.13` arm64 function, invoked once, then deleted with its role.
  It inspected the runtime's bundled boto3 service model.
- **Observed**: boto3 `1.43.127`. `GrantPermissions` and `RevokePermissions` have `Condition`.
  `CreateRLSPolicy`, `AttachRLSPolicy`, `DetachRLSPolicy`, `DeleteRLSPolicy`, `GetRLSPolicy`,
  `ListRLSPolicies`, `ListRLSPolicyAttachments`, and `UpdateRLSPolicy` are all present.
- **Design impact**: the reconciler uses the runtime's boto3; no bundled SDK layer is needed.

## S3: Catalog-level DESCRIBE for conditioned table grants (T005)

- **Observed**:
  - Without catalog `DESCRIBE`: `CATALOG_NOT_FOUND`.
  - With only a conditioned catalog `DESCRIBE`: the query succeeds.
  - With the module's unconditioned one-time catalog `DESCRIBE` to `IAMPrincipals`: the query
    succeeds.
  - Database `DESCRIBE` is required ("Required Describe on abac_s"); a conditioned one works.
  - Conditioned `DESCRIBE` alone on a named table is rejected ("Permissions modification is
    invalid"), and is not needed: column `SELECT` plus database `DESCRIBE` is enough.
- **Design impact**: the reconciler grants conditioned database `DESCRIBE` and column `SELECT`,
  and no catalog or table `DESCRIBE` (plan R2 outcome; Compute native grants).

## S4: Conditioned `TableWithColumns` hides other columns (T006)

- **Observed**: the conditioned `TableWithColumns` grant is accepted. `SELECT *` returns only the
  granted columns, and `SELECT secret` fails with `COLUMN_NOT_FOUND`. Another domain's table
  (`t_mkt`) gives `TABLE_NOT_FOUND`.
- **Design impact**: column restriction works with named grants; the data cells filter fallback
  in R4 is not needed.

## S5: CloudTrail to EventBridge to reconciler latency (T007)

- **Command**: an EventBridge rule on "AWS API Call via CloudTrail" from `aws.lakeformation`,
  `aws.glue`, and `aws.s3tables` delivered to CloudWatch Logs. The account has the Control Tower
  organization trail, multi-Region, with management events.
- **Observed** (time from call to log ingestion):

  | Event | Latency |
  |---|---|
  | `lakeformation:AddLFTagsToResource` | 8.8 s and 9.9 s (two runs) |
  | `glue:CreateTable` (Athena `CREATE TABLE`) | 6.3 s |
  | `s3tables:CreateTable` (emitted by the same Athena `CREATE TABLE`) | 15.4 s |
  | `s3tables:CreateTable` (S3 Tables API) | 4.4 s; **no** `glue:CreateTable` event followed |

- **Design impact**: well within the 5-minute SLO. The rule must match `aws.s3tables` events as
  well as Glue ones, because API-created tables emit no Glue event (plan R8 outcome).
- **Field paths** (`cloudtrail lookup-events`; the rule in `modules/abac-reconciler/events.tf` matches
  them, checked with `events test-event-pattern` on 2026-12-31):

  | Event | Field paths |
  |---|---|
  | `s3tables:CreateTable`, `DeleteTable` | `requestParameters.{name, namespace, tableBucketARN}` |
  | `glue:CreateTable` through Iceberg REST (Athena) | `requestParameters.{prefix: "catalogs/<acct>:s3tablescatalog:<bucket>", namespace, name}` |
  | `glue:DeleteTable` (classic API) | `requestParameters.{databaseName, name}` |
  | `lakeformation:AddLFTagsToResource` | `requestParameters.resource.{table, tableWithColumns, database}.{catalogId, databaseName or name}` |

  The tenant's namespace is its database name in every zone, so the rule matches `namespace`,
  `databaseName`, `resource.table.databaseName`, `resource.tableWithColumns.databaseName`, or
  `resource.database.name` equal to the tenant name.

## S6: Non-admin grantable scope can make conditioned grants (T007)

- **Command**: `abac-s-reconciler` got `SELECT` and `DESCRIBE` with grant option on the LF-tag
  expression `s_domain = finance`, and `DESCRIBE` with grant option on `abac_s`. It then made
  grants to `IAMPrincipals` with a condition.
- **Observed**:
  - In scope: conditioned `TableWithColumns` on `t_fin` and conditioned database `DESCRIBE` are
    accepted. Revoking its own grant works.
  - Out of scope: a grant on `t_mkt` is refused ("Insufficient Glue permissions to access table
    t_mkt").
  - The role first needed `lakeformation:GetDataAccess` in IAM: S3 Tables federation vends
    credentials even for Glue metadata calls.
  - `ListPermissions` on a table returned an empty list to the non-admin reconciler, even for
    grants it had just made. With a principal filter, it was denied. On the database it listed
    everything.
  - With the reconciler added to `ReadOnlyAdmins` (temporarily), `ListPermissions` returned every
    grant on the table, conditions included. An out-of-scope grant was still refused.
- **Design impact**: the grantable-scope design holds. The reconciler needs
  `lakeformation:GetDataAccess` and a **read-only admin** entry, so it can find its marked
  grants. `modules/account-settings` owns the data-lake settings, so the entry must be added
  there (plan R5 outcome; follow-up bead).

## S7: Session-tag trust (T008)

- **Command**: role chains starting from the SSO administrator (the trusted source).
- **Observed**:

  | Case | Result |
  |---|---|
  | A: `eligible(Department=finance)` → `attr-finance` | Allowed |
  | B: `eligible(Department=marketing)` → `attr-finance` | Denied |
  | C: `eligible(Department=finance, transitive)` → `attr-finance` | **Denied** (the chained call is a `TagSession`, denied by statement 2) |
  | C2: `eligible(no tag)` → `attr-finance` | Denied |
  | D: no fragment, `eligible(marketing)` → `eligible(Department=finance)` | **Allowed; native query returns 3 rows** |
  | D2: D, then → `attr-finance` | **Allowed** |
  | E: fragment, `eligible2(marketing)` → `eligible2(Department=finance)` | Denied |
  | E2: fragment, trusted source → `eligible2(Department=finance)` | Allowed; 3 rows |
  | F: fragment, trusted source sets `lakehouse:abac-eligible:s` | Denied |
  | F2: fragment, trusted source sets `Department` as transitive | Denied |
  | G: no fragment, self-chain with `lakehouse:abac-eligible:s=false` | Allowed; access lost (denial of service only) |

  - `aws:FederatedProvider` was **not tested**: the sandbox has no SAML or OIDC provider.
- **Design impact**:
  - The FR-013 release gate passes with the fragment. Without it, self-tagging defeats both
    methods.
  - Attribute-role trust cannot distinguish a self-set tag, so the eligible role's trust is the
    boundary for `attribute_role` too.
  - Provenance is enforced at the eligible principal (D1 stands; FR-012 note). `federated_providers`
    is always `[]` (T018).

## S8: Per-user row filters (D6)

- **Command**: first run 2026-12-31 through the AWS MCP server with simulated tags
  (`AnalyzeAccess`, scratch Glue database). The real-session check ran in the T002 setup:
  - RLS policy `abac-s-rls-emp` = `employee_id = ${context.iam.EmployeeId}`, attachment column
    `employee_id`;
  - attached through the LF-tag expression `s_domain = finance` (`ResourceType = TABLE`) to
    `abac-s-eligible2`, with no condition.
- **Observed**:

  | Session | `SELECT id, employee_id FROM t_fin` |
  |---|---|
  | `eligible2`, `EmployeeId=e1` | rows 1 and 3 |
  | `eligible2`, `EmployeeId=e2` | row 2 |
  | `eligible2`, no `EmployeeId` | no rows (fails closed) |
  | `eligible` (no attachment), `EmployeeId=e1` | all 3 rows |

  - From the first run: RLS conditions on role or TBAC attachments are rejected; data cells
    filters reject dynamic attributes; a default RLS `FALSE` applies to every principal; no
    CloudFormation resource type for RLS was found. Terraform support is unverified.
- **Design impact**: spec FR-020 and plan Compute step 4a are confirmed. A missing user attribute
  yields no rows, not all rows.

## S9: Describe-only mappings (T080)

- **Observed**:
  - Conditioned `DESCRIBE` alone to `IAMPrincipals` is rejected on a named table and on
    `TableWithColumns` ("Permissions modification is invalid"). It is accepted on `TableWildcard`,
    and together with `SELECT` on a named table.
  - With conditioned database `DESCRIBE` and `TableWildcard` `DESCRIBE` for `Department=marketing`:
    - `SHOW TABLES` lists `t_fin` and `t_mkt`, and `DESCRIBE t_mkt` returns every column;
    - `glue:GetTables` returns both tables with every column name, including the restricted
      `secret`;
    - `SELECT` is denied ("Principal does not have any privilege on specified resource").
  - Not run: the LF-tag-expression `DESCRIBE` to a role (the `attribute_role` path). It is a
    plain LF-TBAC grant with no condition.
- **Design impact**: a native describe-only mapping would expose every table and column name in
  the namespace, not the matching data. `access = "describe"` therefore requires
  `method = "attribute_role"` (new validation; spec FR-002 and plan Compute amended).

## T055: Full harness run (Phase 7)

- **Run**: `68a551`, 2027-01-01, sandbox `492637581429` (dev-green), `make verify-full` (stage 1
  apply, seed, stage 2 apply, matrix, mapping removal, teardown check, destroy, cleanup). 1435 s.
- **Result**: 303 of 303 cases pass (72 spec 004 cases, 231 spec 003 cases); teardown status 0;
  `abac-teardown-check` found no conditioned grants to `IAMPrincipals` after the native mappings
  were removed (FR-018).

  | Persona | Cases | Pass | Cases run |
  |---|---|---|---|
| `abac_ar` | 29 | 29 | `abac-ar-finance-reads`, `abac-ar-finance-no-operations`, `abac-ar-finance-no-marketing`, `abac-ar-finance-no-general`, `abac-ar-finance-lists-no-operations`, `abac-ar-finance-no-operations-role`, `abac-ar-finops-finance`, `abac-ar-finops-operations`, `abac-ar-finops-no-marketing`, `abac-ar-tag-unmapped-before`, `abac-ar-tag-unmapped-after`, `abac-ar-tag-switch-finance`, `abac-ar-tag-switch-finops`, `abac-ar-tag-switch-back`, `abac-ar-missing-tag`, `abac-ar-tag-case`, `abac-ar-other-tenant`, `abac-ar-restricted-column`, `abac-ar-regulated-column`, `abac-ar-select-star`, `abac-ar-self-tag`, `abac-ar-insert`, `abac-ar-alter`, `abac-ar-add-lf-tags`, `abac-ar-grant`, `abac-ar-describe-lists`, `abac-ar-describe-no-select`, `abac-ar-audit`, `abac-ar-latency` |
| `abac_idp` | 2 | 2 | `abac-idp-tags-eligible`, `abac-idp-eligibility-session-tag` |
| `abac_ng` | 37 | 37 | `abac-ng-finance-reads`, `abac-ng-finance-no-operations`, `abac-ng-finance-no-marketing`, `abac-ng-finance-no-general`, `abac-ng-finance-lists-no-operations`, `abac-ng-finops-finance`, `abac-ng-finops-operations`, `abac-ng-finops-no-marketing`, `abac-ng-tag-unmapped-before`, `abac-ng-tag-unmapped-after`, `abac-ng-tag-switch-finance`, `abac-ng-tag-switch-finops`, `abac-ng-tag-switch-back`, `abac-ng-missing-tag`, `abac-ng-tag-case`, `abac-ng-no-employment`, `abac-ng-contractor`, `abac-ng-other-tenant`, `abac-ng-restricted-column`, `abac-ng-regulated-column`, `abac-ng-select-star`, `abac-ng-self-tag`, `abac-ng-self-tag-employee-id`, `abac-ng-self-tag-employment`, `abac-ng-attribute-role`, `abac-ng-insert`, `abac-ng-alter`, `abac-ng-add-lf-tags`, `abac-ng-grant`, `abac-ng-rows-e1`, `abac-ng-rows-no-employee-id`, `abac-ng-rows-no-column`, `abac-equivalence-finance`, `abac-equivalence-finops`, `abac-ng-rederive`, `abac-ng-audit`, `abac-ng-latency` |
| `abac_other` | 4 | 4 | `abac-other-native`, `abac-other-attribute-role`, `abac-other-chained-tag`, `abac-other-chained-employee-id` |

- **Re-derivation** (`abac-ng-rederive`, relabel a table while the reconciler runs): reachable
  after 19.1 s, unreachable after 19.1 s (SLO Re-derivation: within 5 minutes).
- **Planning time** (median of 3 `COUNT(*)` on `alpha/curated.fin_orders`, serial phase):

  | Case | ABAC session | Static reader (`reader_single`) | Delta |
  |---|---|---|---|
  | `abac-ar-latency` (attribute role) | 119 ms | 110 ms | +9 ms |
  | `abac-ng-latency` (native grant) | 129 ms | 132 ms | -3 ms |

  Both are within the 2000 ms budget (NFR Performance).
- **Audit** (FR-015, SLO Audit completeness): the read and its role assumption appeared in
  CloudTrail after 160 s (`abac-ar-audit`) and 157 s (`abac-ng-audit`).
- **Earlier runs and what they changed** (same day):
  - `6cc59a`: stage 2 failed: `PutDataLakeSettings` rejected the reconciler role as a read-only
    admin before it existed. The platform root now creates the role first. The teardown check
    also failed: `ListPermissions` refuses a principal filter without a resource.
  - `e86023`: the reconciler's `CreateRLSPolicy` was denied, and its LF-tag `DESCRIBE` grants could
    not be revoked. Probes (below) led to the CLI grant step and dropping the tag grants.
  - `e834cf`: 271 of 303. Fixed: a quoted `${context.iam.EmployeeId}` in the fixture's row filter
    matched no row (now rejected at plan); `abac_other`'s trust put the session-name condition on
    `sts:TagSession`; S3 Tables throttling (429) now retries.
  - `0fd91a`: 296 of 303. `ListPermissions` and the latency cases failed under the parallel pool's
    load and now run serially. `abac-ng-rows-no-column` was denied, as in `e834cf`.
- **Expectation changed (2027-01-01, user decision)**: `abac-ng-rows-no-column` now expects
  `denied`. A table that the row filter's LF-tag attachment matches, but that lacks the filter's
  column, is denied outright in runs `e834cf`, `0fd91a`, and `68a551`, not read as 0 rows. Both
  outcomes fail closed; spec FR-020 is amended to match (awslkhs-33w4.4).
- **RLS permission probes** (2027-01-01, temporary role as a read-only admin, removed afterwards):
  - `CreateRLSPolicy` needs `CREATE_RLS_POLICY` on the catalog. The error message names
    `CREATE_RLS`, which Lake Formation rejects as a grant. The creator then holds `ALTER`, `DROP`,
    `DESCRIBE`, and `ASSOCIATE` on its own policy.
  - Tag-based `AttachRLSPolicy` needs `MANAGE_TAG_POLICY` on each LF-tag value of the expression
    (listed as `GRANT_WITH_LF_TAG_EXPRESSION`); revoking by `MANAGE_TAG_POLICY` works.
  - hashicorp/aws 6.75.0 and `AWS::LakeFormation::PrincipalPermissions` (awscc) both reject
    `CREATE_RLS_POLICY`, so the module grants it through the AWS CLI
    (`terraform_data.abac_reconciler_rls`).
  - A read-only admin reads LF-tags without grants. `ListPermissions` on a tag for it returns
    extra `TagValues = ["*"]` records, which break `aws_lakeformation_permissions` refresh and
    revoke.
- **Rerun after the PR #15 review fixes** (`c8859ee`: row filters attached to every
  native-eligible principal and put in place before grants, per-key trust sources): run `6479fe`,
  2027-01-01, dev-green, 1487 s. 303 of 303 cases pass; the destroy and cleanup completed and the
  data-lake settings were restored. The teardown check itself failed: the new target check looked
  for `target.json` in `out/<run>` under the repository root instead of beside the manifest
  (awslkhs-xrgu.25). After the fix, `make verify-abac-teardown-check RUN_ID=6479fe` passed the
  target check and found no conditioned grants, though this rerun came after the destroy rather
  than at the mapping-removal step.

## Cleanup

Done 2026-12-31, after all items:
- Every API-made grant (catalog, database, tables, wildcard, reconciler scope) was revoked, and
  the RLS policy was detached and deleted.
- `terraform destroy` removed the scratch configuration. The three tables created outside
  Terraform were deleted first.
- The data-lake settings were restored from the saved copy and compared equal.
- Verified empty afterwards:
  - LF registrations, LF-tags, table buckets, and `abac-s*` roles;
  - resources tagged `purpose = 004-sandbox-scratch`.

## Decision

- [ ] `native_grant` kept, as specified.
- [ ] `native_grant` kept with the `IAMPrincipals` + principal-ARN fallback. **Not possible**:
      conditions cannot reference the caller's ARN (S1).
- [x] `native_grant` kept with grants to `IAMPrincipals` and the reserved eligibility tag
      `lakehouse:abac-eligible:<tenant> = true` in every condition (user decision 2026-12-31;
      spec FR-007 amended). S1 and S6 pass from real sessions. Conditions:
  - the reconciler is a Lake Formation read-only admin and has `lakeformation:GetDataAccess` (S6);
  - an SCP denies `sts:TagSession` with `lakehouse:*` keys (S1, S7);
  - eligible roles follow `abac_trust_statements` (S7, release gate);
  - describe-only mappings use `attribute_role` (S9).
- [ ] `native_grant` rejected (plan, decision rule).
