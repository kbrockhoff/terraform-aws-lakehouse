# Access Verification Harness (`lfverify`)

`lfverify` proves that Lake Formation grants on S3 Tables give each persona exactly the access
intended. It does not read grant definitions. It assumes each persona's IAM role and attempts
real Glue, Lake Formation, Athena, and S3 Tables calls, then compares every outcome with a
declared expectation matrix. Specification: [`specs/002-lf-access-verification`](../specs/002-lf-access-verification/spec.md).

This README is for contributors and full-mode sandbox runs. Operators who only run probe mode
against a deployment should use the standalone executable from the
[latest release](https://github.com/kbrockhoff/terraform-aws-lakehouse/releases/latest) and the
[user guide](docs/user-guide.md), which ships in every release archive.

It covers two grant styles:

- **Label**: LF-tag expressions. This is the style this module uses.
- **Named**: grants on named catalogs, databases, tables, and columns.

It covers these personas:

- `admin` and `roadmin` (read-only administrator);
- `meta_reader` and `meta_writer` (metadata only);
- `reader_multi`, `reader_single`, `writer_multi`, and `writer_single`;
- `reader_cols`, `reader_rows`, and `reader_cells` (column, row, and cell restrictions);
- an unauthorized `control`.

## Modes

| | Full mode | Probe mode |
|---|---|---|
| Target | A disposable fixture in an allow-listed sandbox account | An existing deployment, production included |
| Changes | Deploys and destroys the fixture; temporarily owns the data-lake settings | None, by construction |
| Writes, grants, drops | Attempted | Verified by inspecting effective permissions |
| Data in reports | Synthetic fixture data, column names and counts only | Column names and counts only; query error text is withheld, keeping only the error code and request ID |
| Command | `make verify-full` | `make verify-probe MATRIX=…` |

### Full-mode safety rules

- **Allow-listed accounts only.** Full mode runs only in accounts listed in
  [`sandbox-accounts.txt`](sandbox-accounts.txt) or in `LFVERIFY_SANDBOX_ACCOUNTS`. It refuses
  when `LFVERIFY_ENV` is `Production` or `MissionCritical`.
- **No foreign admins.** Full mode refuses when the account's data-lake admins include anyone
  other than the runner, because that means another deployment owns the catalog integration.
  The fixture deploys this module with `catalog_integration_config.enabled = true`, so the
  account must not hold another module deployment.
- **Settings are restored.** Preflight saves the data-lake settings to
  `out/<run-id>/settings.before.json`. Teardown writes them back and verifies them.
  Destroying the settings resource does not restore earlier values.
- **Teardown always runs.** `verify-full` tears down even when the run fails, and it exits
  non-zero when the run passed but teardown or the settings restore failed. The exception is a
  run that preflight refused: nothing was deployed, so `verify-down` stops without touching
  Terraform.
- **Teardown stays in the checked account.** A passing preflight records the account and Region
  it checked in `out/<run-id>/target.json`. `verify-down` (through `lfverify check-target`) and
  `lfverify cleanup` refuse unless the current credentials point at that account and Region, so
  a teardown run with other credentials can neither deploy elsewhere nor restore the saved
  settings into another account.
- **Prefixed names.** Every fixture name starts with `lfv-<run-id>`, and every fixture resource
  carries the `LfverifyRun` tag.

### Probe-mode safety rules

- **Read-only runner.** The runner must be read-only in IAM. Preflight simulates about 50
  mutating actions, each against `*` and against the target's own resources of that service (persona
  roles, Glue catalogs, databases, and tables, table buckets, workgroups, results buckets, and keys,
  taken from the matrix and the variables below), and aborts if any is allowed, or if the
  simulation returns no result for an action. The runner must also be listed in the target
  deployment's `governance_config.read_only_admin_principal_arns`.
- **Existing trust only.** Persona roles must already trust the runner for session names
  `lfverify-*`. The harness never edits trust policies.
- **Read-only sessions.** Every persona session carries a read-only session policy, so even a
  writer persona cannot write. Athena still needs to store results: set
  `LFVERIFY_PROBE_RESULTS_BUCKETS` and `LFVERIFY_PROBE_KMS_KEYS` (comma-separated) to the
  workgroups' result buckets and keys.
- **Capped scans.** Queries return at most `query_row_limit` rows, and the run stops querying
  after `scan_cap_bytes`.
- **Proof of no change.**
  - `snapshot` captures the catalogs, LF-tags, assignments, filters, permissions, and settings
    before and after the run, and `diff` fails on any difference.
  - `make verify-probe-audit RUN_ID=…` lists non-read-only CloudTrail events from the run's
    sessions. Query starts (`StartQueryExecution`) are counted separately rather than treated as
    changes: CloudTrail marks them as not read-only, but probe mode runs read-only queries by
    design. Run it at least 15 minutes after the probe, because CloudTrail delivers events
    late.

## Prerequisites

- Go 1.26, Terraform >= 1.11, the AWS CLI, and `openssl`.
- An AWS session (`AWS_PROFILE=…`) for the runner:
  - **Full mode**: the runner becomes the fixture owner and a data-lake admin, and needs to
    create IAM roles, S3 Tables, Glue, Lake Formation, Athena, S3, and KMS resources, and, for
    the ABAC reconciler, Lambda, CloudWatch Logs and alarms, SQS, and EventBridge resources.
  - **Probe mode**: the runner needs `ReadOnlyAccess`, `sts:AssumeRole` on the persona roles,
    `iam:SimulatePrincipalPolicy` on itself, and `lakeformation:GetDataAccess`. Lake Formation
    requires `GetDataAccess` to list permissions on federated S3 Tables databases;
    `ReadOnlyAccess` lacks it.
- Optional: `RUNNER_ROLE_ARN` when the role running Terraform is not the runner. By default the
  fixture uses the session's role.
- **Full mode**: `LFVERIFY_CATALOG_KEY_ARN`, a long-lived KMS key that encrypts the account's Glue
  Data Catalog metadata (spec 003, FR-013). The fixture owns the account-wide settings, and catalog
  metadata outlives every run, so the fixture never creates or deletes this key. Create it once per
  sandbox account. Its policy holds three statements:
  - account-root access;
  - `kms:CreateGrant` for Glue, conditioned on `kms:EncryptionContext:glue_catalog_id`;
  - a deny of `kms:ScheduleKeyDeletion` and `kms:DisableKey` to every principal.

  Fixture roles get key access through their own IAM policies, so the key policy never names them.
- Optional: `CATALOG_KEY_ACCESS_MODE=per_caller` runs the fixture in per-caller catalog encryption
  mode. The default is `service_role`.
- Optional: `IDENTITY_CENTER_INSTANCE_ARN=<arn:aws:sso:::instance/ssoins-...>` connects Lake Formation
  to that Identity Center instance (spec 003 FR-032), and case `admin-identity-center` then requires
  it. Without it, the case only reports the live integration. The fixture deletes the integration on
  teardown, so use it only in an account where nothing else depends on one.
- Optional: `CONSUMER_PROFILE=<aws profile>` turns on the spec 003 sharing cases (persona
  `consumer`). Requirements for the profile's account:
  - it is a second sandbox account in the same organization and Region, listed in
    `sandbox-accounts.txt`;
  - the profile's role is already a Lake Formation data-lake admin there.

  Set `LFVERIFY_CONSUMER_ADMIN_ARN` to that role's ARN, and `make verify-up` (or
  `make verify-consumer-admin`) adds it as a data-lake admin in the consumer account. It keeps
  every other admin and setting, and the admin stays after the run.

  The fixture shares tenant alpha with that account, then creates a resource link, an Athena
  workgroup, and LF-tag grants there. It never edits the consumer's data-lake settings, which
  would remove that account's other admins. Without the profile, the consumer persona is skipped.
  With `RELEASE=true`, lfverify fails instead of skipping it.

  | Sandbox account | Region | Alias | Key ARN |
  |-----------------|--------|-------|---------|
  | 492637581429 | us-east-1 | `alias/lfverify-catalog` | `arn:aws:kms:us-east-1:492637581429:key/f665a6a9-28b7-4b06-8781-198a087c42c6` |

## Make targets

| Target | Does |
|---|---|
| `make test-verify` | Offline vet and unit tests. Part of `make validate` |
| `make lint-verify` | gosec, pinned and run through `go run`. Part of `make lint`. Every finding fails; a suppression needs `#nosec <rule> -- <reason>` |
| `make test-verify-fixture` | Plan-only Terratest of the fixture at both stages and with overlays. Part of `make test` |
| `make verify-full` | New run ID → preflight → apply stage 1 → seed → apply stage 2 → run → destroy → cleanup |
| `make verify-up`, `verify-seed`, `verify-run`, `verify-down` | The same steps one at a time. They use the last run ID, or `RUN_ID=…` |
| `make verify-detect` | Applies each misconfiguration overlay and requires at least one failing case, and for `missing_grant` one in each style (Detection SLO) |
| `make verify-cleanup RUN_ID=…` | Sweeps an interrupted run by prefix and restores the settings |
| `make verify-abac-teardown-check RUN_ID=…` | Fails if conditioned ABAC grants remain on the run's catalogs. `verify-down` runs it after the stage 1 apply removes the mappings (spec 004 FR-018) |
| `make verify-probe MATRIX=…` | `lfverify probe`: preflight → snapshot → run → snapshot → diff |
| `make verify-dist VERSION=…` | Release archives for linux, darwin, and windows on amd64 and arm64, with `SHA256SUMS`, in `verify/out/dist/`. CI runs it with `VERSION=ci` |
| `make verify-probe-audit RUN_ID=…` | CloudTrail change events from the probe's sessions |

`make validate` and `make test` never run the live `verify-*` targets.

## Releases

`.github/workflows/lfverify-release.yml` publishes the executables (spec FR-032 to FR-036).
`release-please.yml` calls it with the tag when a release is created. Its jobs run in order:

1. `make test-verify` and `make lint-verify`;
2. `make verify-dist VERSION=<tag>`;
3. smoke tests: on Linux (amd64, arm64), macOS (arm64, amd64), and Windows (amd64), each job
   verifies its archive against `SHA256SUMS` and runs `version`, `example-matrix`, and `help`;
4. upload of the archives and `SHA256SUMS` to the release, only when every smoke test passed.

Pull requests that touch `verify/` and manual runs are dry runs: steps 1 to 3 only. Windows
arm64 is cross-compiled but not smoke-tested, because there is no generally available runner.

Each archive contains the executable, `LICENSE`, `docs/` (the [user guide](docs/user-guide.md)
and the example IAM documents), and `probe.example.yaml`, which the executable also embeds
(`lfverify example-matrix`). `lfverify version` reports the tag and commit set with
`-ldflags -X`; local builds report `dev`.

The matrix's drop cases remove `scratch` at the end of a run; the runner then re-creates and
re-seeds it, so the fixture stays whole for teardown. Its labels and the metadata writer's grant
on it are not restored, so use `verify-full` rather than repeated `verify-run` for clean runs.

## Matrix format

Matrices are YAML. Unknown fields are errors, so a typo cannot silently drop an expectation.
See [`matrix/full.yaml`](matrix/full.yaml) and [`matrix/probe.example.yaml`](matrix/probe.example.yaml).

```yaml
mode: full            # or probe
defaults:             # optional; these are the defaults
  settle_seconds: 120          # wait after the last fixture apply before negative checks
  scenario_settle_seconds: 30  # wait after each scenario setup before negative checks
  positive_retry_seconds: 120  # retry window for positive checks (grant propagation)
  query_row_limit: 10          # probe mode
  scan_cap_bytes: 1073741824   # probe mode
personas:
  - key: reader_cols           # full mode: a fixture persona; probe mode: also role_arn
    cases:
      - id: rc-schema
        style: both            # label, named, or both (default)
        phase: static          # static (default, parallel), scenario, or boundary
        op: get_table
        resource: { tenant: alpha, table: orders }   # probe: catalog_id, database, table, workgroup
        expect: allowed        # allowed, denied, rejected, absent, or inspect (probe)
        expect_columns: [order_id, region, amount, attrs, order_date]
        rule: GetTable returns only the columns the caller may see
```

The operations are:

- **catalog**: `list_catalogs`, `list_databases`, `get_database`, `list_tables`, `get_table`;
- **query**: `select`, `select_columns`, `count`;
- **data writes**: `insert`, `update`, `delete`;
- **metadata writes**: `create_table`, `alter_table`, `drop_table`;
- **permissions**: `grant`, `revoke`, `add_lf_tags`, `create_lf_tag`, `create_filter`,
  `list_permissions`;
- **settings**: `get_settings`, `put_settings`;
- **storage bypass**: `storage_read`;
- **rule boundaries**: `grant_columns_with_write`, `grant_exclude_partition`,
  `create_filter_map_column`.

Optional checks are:

- `expect_columns` and `absent_columns`;
- `expect_rows` (`count`, plus `key_column`/`keys` in full mode only);
- `row_predicate` (`{column, op: eq|ne|in|lt|gt, values}`), evaluated in memory;
- `max_rows`;
- `expect_permissions`, used with `expect: inspect`;
- `setup`, a scenario mutation that is applied and reverted around the case:
  `relabel_column_restricted`, `relabel_table_restricted`, `late_table`, or `all_rows_filter`;
- `denied_by: lake_formation`, used with `expect: denied` (not on `storage_read`): the case fails
  unless the evidence is Lake Formation's (its permission messages, or "not found" for an object
  that exists). An IAM refusal (`not authorized to perform: <action>`) or a generic access denial,
  such as S3 refusing the results location, fails;
- `resource.via: named` (full mode, `style: label` query cases): runs the query through the
  named baseline's workgroups, which every persona reaches, so a label-style denial comes from
  Lake Formation rather than the module's workgroup-scoped IAM policy.

### Attribute-based access (spec 004)

Tenant alpha's attribute mappings are configured through the module itself at stage 2
([`fixture/abac.tf`](fixture/abac.tf)): `dept_ar` (attribute roles) and `dept_ng` (native grants,
requiring `Employment=Employee`) map `Department` to the domain label, `emp_rows` filters
`alpha/raw` rows by the `EmployeeId` session tag, and `dept_describe` is describe-only. The
fixture adds a tag source (`abac_idp`), one eligible role per method (`abac_ar`, `abac_ng`), and a
role that is not eligible (`abac_other`). The eligible roles' trust policies are the module's
`abac_trust_statements` appended to an allow that also lets the role itself and `abac_other` tag
sessions, so the guidance, not a missing allow, is what the denial cases test. The fixture turns
off `abac_config.eligible_trust_check`, because its `depends_on = [module.lakehouse]` cycles with
the check.

ABAC cases run in full mode with `style: label` and take these fields:

- `via` on a persona: the tag source persona. The runner assumes it, and it assumes the persona
  with the case's `session_tags`. Every case is a new session, so tag-switch cases in the
  scenario phase really are "the next session";
- `session_tags`: the session tags of the case's session;
- `attribute_role: <mapping>/<label value>`: chains the session into that attribute role first;
- `within_seconds`: the positive retry window of the case (native grants appear after the
  reconciler runs), or the SLO of the ops below (at most 900).

The ABAC operations are:

- `assume_attribute_role` with `assume: {role, tags}`: one AssumeRole attempt from the case's
  session into an attribute role (`<mapping>/<label value>`) or a persona's role, setting `tags`.
  The self-tag and chained-tag cases expect `denied`;
- `invoke_reconciler_wait` with `relabel: {from, to}` (scenario phase): creates
  `<table>_<run>` labeled `from`, waits until the session reads it, relabels it `to`, and waits
  until it cannot, each within `within_seconds` (default 300). The latencies are in the report;
- `audit_lookup`: reads the table, then requires the read's `StartQueryExecution` or
  `GetDataAccess` record under the session's access key and the `AssumeRole` record that issued
  the key with the session tags, within `within_seconds` (default 900);
- `abac_equivalence` with `compare: {persona, attribute_roles}`: the tables and columns the
  session sees must equal the union of what `compare.persona` sees through the attribute roles
  that accept the same tags;
- `abac_latency` with `compare: {persona, max_delta_ms}`: the median planning time of three
  counts as the session must be within `max_delta_ms` of the static persona's.

These four use `expect: match`; `assume_attribute_role` uses `allowed` or `denied`.

### Updating expectations

Each expectation encodes a documented Lake Formation rule, cited in `rule:`. When AWS behavior
changes, or a first run shows that an undocumented case behaves differently, change the
expectation deliberately and add a `note:` with the observation and its date. Never loosen an
expectation just to make a run pass. Fix the fixture or the module instead.

## Reports

Each run writes `verify/out/<run-id>/`:

- `report.json`: every case, with its expected and observed outcome, status, reason, and
  evidence (error code and request ID).
- `junit.xml`: one test suite per persona and style. Failures are JUnit failures, and cases that
  did not run are JUnit errors.
- `report.md`: a summary table per persona.
- `detect.json`, `snapshot.*.json`, `diff.txt`: written by `detect`, `snapshot`, and `diff`.

The statuses are `pass`, `fail`, `not-run`, and `verified-by-inspection`. Any `fail` or
`not-run` exits 1. A case is `not-run` when its call fails for a reason other than
authorization, such as `INTERNAL_ERROR_QUERY_ENGINE`, so an engine fault never counts as a pass.

## Interrupted runs

`make verify-cleanup RUN_ID=<id>` works even without Terraform state. It deletes, in order:

1. the ABAC reconcilers' resources (spec 004): `lfv-<id>-*` EventBridge rules (targets first),
   Lambda functions, SQS queues, and CloudWatch alarms, and `/aws/lambda/lfv-<id>-*` log groups;
2. `lfv-<id>-*` RLS policies, detached from every attachment first;
3. data cells filters;
4. grants to `lfv-<id>-*` roles, and grants to `<account>:IAMPrincipals` on the run's catalogs
   (the reconciler's conditioned grants);
5. `lfv-<id>-*` LF-tags;
6. table buckets, with their tables and namespaces;
7. workgroups;
8. results buckets;
9. the account integration (the `bucket/*` registration and the `s3tablescatalog` federated
   catalog), but only when the registration's role carries the run prefix, so another
   deployment's integration is never touched;
10. persona roles, including the reconciler execution roles;
11. KMS keys tagged `LfverifyRun=<id>`, scheduled for deletion with the 7-day minimum window.

It then restores the data-lake settings from `settings.before.json`.

## Behavior confirmed in the first sandbox run

The plan lists four behaviors the documentation leaves open (plan.md, Risks). The matrix marks
the affected cases with `note: confirm`:

1. Whether read-only administrators can see the S3 Tables bucket catalogs.
2. Whether a data-lake admin who did not create a table has implicit DESCRIBE or SELECT on it.
3. Whether iceberg-go appends work through the S3 Tables Iceberg REST endpoint.
4. The Athena error text for column-level denial. `select *` omitting the column and
   `COLUMN_NOT_FOUND` both count as denied.

Two open issues affect expected results:

- `awslkhs-cdq`: Athena `INSERT` into S3 Tables fails in the sandbox, so writer
  data cases report `not-run`.
- `awslkhs-fysh` (fixed): before the fix, a row-filtered reader in the label style also held the
  module's tag-based table grant, so row and cell filters restricted nothing. Runs `36ea41` and
  `24b160` recorded the failures.
