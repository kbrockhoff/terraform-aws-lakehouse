# Sandbox Results: Attribute-Based Access from Identity Session Tags

**Plan**: [plan.md](./plan.md), *Sandbox Confirmation* | **Tasks**: T002–T009, T080

Sandbox account `492637581429` (dev-green), `us-east-1`. Each section records what was run, what
was observed, when, and what it changes in the design. "Pending" means not run yet.

## Scratch setup (T002)

- **Command**: Pending. The scratch configuration lives under the session scratchpad, never in the
  repo, and is applied only with the user's go-ahead.
- **Resources**: Pending (roles `abac-s-eligible`, `abac-s-other`; S3 Tables namespace with `t_fin`
  and `t_mkt`; LF-tags `s_domain`, `s_sens`).

## S1: Conditioned grant shape and eligibility (T003)

- **Command**: Partly run on 2026-12-31 during S8, through the Lake Formation API from the AWS MCP
  server (SSO administrator, temporary data-lake-admin entry, full cleanup). Access was evaluated
  with `AnalyzeAccess` and simulated session tags (`ContextAttributes`).
- **Observed**:
  - `GrantPermissions` with a `Condition` to a role ARN is rejected: "Condition attribute cannot be
    passed for the principal type: IAM_ROLE".
  - Conditions naming the caller's ARN (`context.iam.principalArn`, `context.aws.principalArn`,
    `principal == …`) are rejected: "Unsupported condition expression".
  - A grant to `492637581429:IAMPrincipals` with `context.iam.principalTags.hasTag("EmployeeId")`
    is accepted, and gives SELECT to **any** role with the tag.
  - Adding an eligibility tag to the condition
    (`… && context.iam.principalTags.hasTag("lakehouse-eligible")`) allows the tagged eligible role
    and denies another role that carries only the mapped tag.
  - Still pending: an Athena query from a real tagged session; whether a role's IAM tags appear in
    `principalTags` for a real session; `contains` on a set literal; the ownership marker returned
    verbatim by `ListPermissions`.
- **Date**: 2026-12-31 (partial)
- **Design impact**: R3 outcome in `plan.md`. Native grants go to `IAMPrincipals`, and every
  condition requires the reserved role tag `lakehouse:abac-eligible:<tenant> = true` (spec FR-007,
  amended; user decision 2026-12-31).

## S2: Lambda runtime boto3 supports `Condition` (T004)

- **Command**: Pending.
- **Observed**: Pending. (The AWS MCP server's boto3 has the `Condition` member and every RLS
  operation; the Lambda runtime's boto3 is not checked.)
- **Date**: —
- **Design impact**: —

## S3: Catalog-level DESCRIBE for conditioned table grants (T005)

- **Command**: Pending.
- **Observed**: Pending.
- **Date**: —
- **Design impact**: —

## S4: Conditioned `TableWithColumns` hides other columns (T006)

- **Command**: Pending.
- **Observed**: Pending.
- **Date**: —
- **Design impact**: —

## S5: CloudTrail to EventBridge to reconciler latency (T007)

- **Command**: Pending.
- **Observed**: Pending.
- **Date**: —
- **Design impact**: —

## S6: Non-admin grantable scope can make conditioned grants (T007)

- **Command**: Pending. Re-scope to grants to `IAMPrincipals` (R3 outcome).
- **Observed**: Pending.
- **Date**: —
- **Design impact**: —

## S7: Session-tag trust (T008)

- **Command**: Pending. Includes case 6: a self-set `EmployeeId` or `Department` on the eligible
  role, directly and chained, with and without the `abac_trust_statements` fragment, and the
  reserved eligibility key set as a session tag.
- **Observed**: Pending.
- **Date**: —
- **Design impact**: —

## S8: Per-user row filters (D6)

- **Command**: Run 2026-12-31 through the Lake Formation API from the AWS MCP server. Temporary
  data-lake-admin entry; scratch Glue database `abac_s8_db`, table `t_emp`, LF-tag
  `abac_s8_scope`, roles `abac-s8-reader`, `abac-s8-eligible`, `abac-s8-other`. Everything was
  deleted and the data lake settings were restored and compared equal.
- **Observed**:
  - RLS policy `employee_id = ${context.iam.EmployeeId}` (dynamic user attribute) is accepted,
    status `VALID`.
  - The same policy attached through an LF-tag expression (`ResourceType = TABLE`) to the eligible
    role, with no condition, is accepted. `AnalyzeAccess` for a session tagged `EmployeeId=e1`
    returns row filter `employee_id = 'e1'`.
  - An RLS attachment with a `Condition` is rejected for a role principal, and for `IAMPrincipals`
    on an LF-tag resource ("attribute expressions for TBAC resources not supported").
  - A data cells filter row expression with `${context.iam.EmployeeId}` is rejected ("cannot be
    parsed").
  - A default RLS policy `FALSE` on a table is accepted. Not usable by the module: a default
    applies to every principal with SELECT, static personas included.
  - No CloudFormation resource type for RLS policies was found; Terraform provider support is
    unverified.
- **Date**: 2026-12-31
- **Design impact**: spec FR-020 (row filters for native mappings) and plan Compute step 4a. The
  reconciler manages one RLS policy per row-filtered mapping and one LF-tag-expression attachment
  per eligible principal.

## S9: Describe-only mappings (T080)

- **Command**: Pending.
- **Observed**: Pending.
- **Date**: —
- **Design impact**: —

## Decision

- [ ] `native_grant` kept, as specified.
- [ ] `native_grant` kept with the `IAMPrincipals` + principal-ARN fallback. **Not possible**:
      conditions cannot reference the caller's ARN (S1).
- [x] `native_grant` kept with grants to `IAMPrincipals` and the reserved eligibility tag
      `lakehouse:abac-eligible:<tenant> = true` in every condition (user decision 2026-12-31;
      spec FR-007 amended). To be confirmed by the remaining S1 checks from a real session.
- [ ] `native_grant` rejected (plan, decision rule).
