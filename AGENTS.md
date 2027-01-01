# AWS Lakehouse Terraform Module Guide for AI Agents

Provisions a multi-tenant, Apache Iceberg-based lakehouse platform on AWS for analytics workloads, with governed access,
compliance-ready defaults (SOC 2, HIPAA, PCI DSS, GDPR), and cost-efficient serverless querying. Configuration
defaults derive from `environment_type`. Design principles are in `.specify/memory/principles.md`; they take
precedence over this guide when the two conflict.

## Components

### Tenancy
- Each tenant is one S3 Tables namespace (Lake Formation database) per zone it uses
- `modules/tenant` provisions everything tenant-scoped; the root applies it per `tenants` map entry, or a tenant pipeline calls it standalone with its own state (`git::...//modules/tenant`)
- The tenant submodule depends on the platform only through the typed `platform_contract` output and never modifies platform-owned resources; tenant validation lives only in the submodule
- Tenants are isolated: data, query results, and (for designated tenants) keys, table buckets, and results buckets are tenant-scoped
- Tenant provisioning pipelines are platform-operated Lake Formation admins (FR-001a)

### Storage Layers
- Raw, curated, and consumption (gold) data zones; one shared, KMS-encrypted table bucket per zone with a deny-only TLS and key policy
- Dedicated per-zone table buckets when `dedicated_storage = true` or the tenant is compliance-designated (designated tenants also get their own key and results bucket)
- Unreferenced-file removal per bucket from environment defaults; compaction and snapshot management use the S3 Tables per-table defaults
- Shared Athena results bucket: public access blocked, SSE-KMS with bucket keys, expiring and unversioned, no per-tenant policy statements

### Account Integration
- `modules/catalog-integration` (one owner per account and Region, `catalog_integration_config.enabled`): the Lake Formation data-access role and the `bucket/*` registration with federation
- `modules/account-settings` (one owner per account and Region, `account_settings_config.owner`, null follows `catalog_integration_config.enabled`): authoritative data-lake settings (cross-account version 4, `SET_CONTEXT`, explicit external-engine opt-ins, studio admins), Glue catalog encryption with a dedicated catalog key in `service_role` (default) or `per_caller` key-access mode, the optional catalog resource policy, the optional Lake Formation Identity Center integration (`identity_center`), and `s3tablescatalog`, created by an apply-time AWS CLI step only when missing and never deleted (not in state; `lfverify` checks it)
- Non-owner deployments keep owner-only inputs at their defaults and are guarded by `terraform_data.settings_guard` (deployer and studio admins, encryption on, cross-account version for shares); secondary deployments also set `catalog_integration_config.enabled = false` and pass the owner's data-access role
- Ownership hand-over uses `removed { lifecycle { destroy = false } }`, because destroying the settings resets encryption to `DISABLED` and empties the admins
- `studio_config` adds SageMaker Unified Studio roles as data-lake admins; the module creates no studio resources
- One-time CLI grants the provider cannot express yet (README, "Required one-time grants"): bucket catalog `DESCRIBE`, and platform tag permissions for non-creator admins

### Governed Access
- LF-tags: per-tenant `<prefix>-tenant-<name>` and, per row-filtered reader, `<prefix>-tenant-<name>-rf-<reader>` (no/yes; both owned by the tenant submodule), and platform-owned `<prefix>-sensitivity`, `<prefix>-reg-<regulation>` (yes/no per regulation), `<prefix>-domain`, and `<prefix>-zone`
- Tenant databases carry the tenant's most restrictive labels plus their zone (fail closed); writer pipelines and stewards label tables and columns with roll-up (pipeline contract)
- Grants are account-level `lf_tag_policy` grants, one per persona and resource type; every expression includes the tenant and zone terms (Lake Formation rejects grants scoped to a bucket catalog)
- Column-level control through those tags; domain is an optional reader filter; row filters (data cells filters) are the only named-resource grants
- Only platform admins can ASSOCIATE the tenant and zone keys; stewards and writers label within `L(T)`; stewards grant within their tenant
- Persona IAM policy documents are outputs; the module never attaches them
- Every table bucket denies direct table data access (`DenyDirectTableAccess`) except to the Lake Formation data-access role, AWS service principals, and `governance_config.direct_access_exempt_principal_arns`
- Attribute mappings (spec 004, `modules/tenant/abac.tf`): session tags select label values. `attribute_role` creates one IAM role per label value with normal LF-tag grants; `native_grant` (default) uses `modules/abac-reconciler` to grant conditioned `SELECT` on named tables to `<account>:IAMPrincipals`. Every native condition requires the reserved principal tag `lakehouse:abac-eligible:<tenant>`; an SCP denying `sts:TagSession` with `lakehouse:*` keys is a documented prerequisite. Row filters are RLS policies; `terraform_data.abac_reconciler_rls` grants the reconciler `CREATE_RLS_POLICY` through the AWS CLI, because no provider supports it
  - `modules/abac-reconciler`: the Python 3.13 Lambda (`src/reconciler.py`, standard library plus boto3 only, boto3 imported inside the handler), its DLQ, EventBridge rules, and alarms. Unit tests in `src/test_reconciler.py` run offline with fakes (`make test-abac-reconciler`); bandit runs in `make lint` (`make lint-reconciler`)
  - `modules/abac-trust-policy`: renders attribute-role trust policies; creates no resources
  - `modules/abac-eligible-check`: plan-time warnings (check blocks) when an eligible role lacks the trust statements or the eligibility tag
- Cross-account sharing (`modules/tenant/sharing.tf`): same-Region, read-only LF-tag grants with grant option to accounts approved in `sharing_config`, plus tag `DESCRIBE` so consumers re-grant by tag; row-filtered tables and unlisted regulations are excluded, and designated tenants need `compliance_acknowledged`

### Query Engine Setup
- One Athena workgroup per tenant with enforced configuration, encrypted tenant-prefixed results (or the designated tenant's results bucket), and a scan cutoff overridable per tenant
- `query_failures` and `scanned_bytes` alarms per tenant when alarms are enabled, routed to the platform SNS topic

### Operations
- `modules/cost-estimation`: idle fixed monthly estimates for the platform and each tenant, compliance cost, and usage rates from the AWS Price List
- `modules/deployer`: least-privilege `platform` or `tenant` scope policies (split into two managed policies) attached to an existing role; never called by the root
- `modules/key-policy-statements`: the key policy statements every module-created key shares (named `KeyAdministrators` from `encryption_config.key_administrator_arns`, a read-only `AccountReadOnly` root, optional break-glass deletion, direct-access exemptions); called by the root, `modules/account-settings`, and `modules/tenant`. The root's `key_administrators_guard` fails the plan unless the deploying role is listed and every entry is in the account

### Module Files
- Root: `variables.tf`, `locals.tf` (environment defaults, effective config, `platform_contract`), `dependencies.tf`, `main.tf` (account settings, catalog integration, guards, `module.tenant`), `kms.tf`, `lf-tags.tf`, `table-buckets.tf`, `query.tf`, `alarms.tf`, `cost-estimation.tf`, `outputs.tf`
- `modules/tenant`: `variables.tf` (all tenant validation), `locals.tf`, `kms.tf`, `storage.tf`, `lf-tags.tf`, `permissions.tf`, `sharing.tf`, `query.tf`, `iam-documents.tf`, `alarms.tf`, `abac.tf`, `main.tf`, `outputs.tf`
- Examples: `defaults`, `complete`, `secondary`, `standalone-tenant`, `deployer`; tests in `test/` are plan-only (`make test`)

### Access Verification Harness
- `verify/` holds `lfverify`, a Go CLI in its own Go module that proves the Lake Formation grants give each persona exactly the intended access by assuming persona roles and attempting real calls (spec `specs/002-lf-access-verification`, guide `verify/README.md`)
  - `cmd/lfverify` (subcommands `probe`, `example-matrix`, `preflight`, `seed`, `run`, `detect`, `snapshot`, `diff`, `audit`, `cleanup`, `check-target`, `probe-matrix`, `version`, `help`; each command's `--help` lists only the flags in `commandFlags`, so keep that map current); `internal/` packages `matrix`, `classify`, `identity`, `ops`, `predicate`, `runner`, `seed`, `inspect`, `snapshot`, `preflight`, `manifest`, `report`
  - `matrix/full.yaml` (full-mode expectations) and `matrix/probe.example.yaml`; change an expectation only deliberately, with a dated `note:`, never to make a run pass
  - `fixture/`: a Terraform root that calls this module (`source = "../.."`) plus a named-resource baseline, applied in two stages (`stage` 1, then 2 after `seed`), with `inject` overlays for detection
  - `sandbox-accounts.txt`: the full-mode allow-list
  - `docs/`: the operator user guide and example IAM documents, shipped in every release archive; keep it in step with CLI changes
  - `matrix/embed.go`: embeds `probe.example.yaml` in the executable
- Releases: `make verify-dist VERSION=<v>` builds the six platform archives and `SHA256SUMS`; `.github/workflows/lfverify-release.yml` tests, builds, smoke-tests, and attaches them to each release (called from `release-please.yml`), and dry-runs on pull requests touching `verify/`
- Persona keys, shared by the fixture, the manifest, matrix files, and session names: `admin`, `roadmin`, `meta_reader`, `meta_writer`, `reader_multi`, `reader_single`, `writer_multi`, `writer_single`, `reader_cols`, `reader_rows`, `reader_cells`, `control`, `steward` (held in reserve; not in the matrix)
- `make test-verify` (offline unit tests) runs in `make validate`; `make test-verify-fixture` (plan-only) runs in `make test`; `make lint-verify` (gosec, pinned) runs in `make lint`. A gosec suppression needs `#nosec <rule> -- <reason>`
- Live `verify-*` targets (`verify-full`, `verify-detect`, `verify-probe`, and the step targets) deploy into or read from real accounts and never run from `make validate` or `make test`. Full mode runs only in allow-listed sandbox accounts and refuses production

## Terraform Module Guide

### Core Principles

* **One Responsibility:** Each module should have a single, clear purpose.
* **Composition over Configuration:** Build focused modules that work together, not all-in-one solutions.
* **Minimal, Predictable Interfaces:** Expose only essential variables and outputs. Avoid leaking implementation details.
* **Fail Fast:** Validate inputs and stop early on errors.
* **Clear Documentation:** Explain purpose, usage, and design decisions.

### Module Design

**Good Examples:**

```hcl
# Single-purpose modules
module "vpc" { source = "./modules/vpc" name = var.name cidr_block = var.cidr }
module "db" { source = "./modules/rds" name = "${var.name}-db" subnets = module.vpc.db_subnets }
```

**Avoid:**

```hcl
module "monolith" { create_vpc = true; create_db = true; create_lb = true; ... }
```

### Interfaces

* **Inputs:** Only what's needed; group related config in objects; use sensible defaults and validation.
* **Feature Flags:** Use booleans for optional resources.
* **Outputs:** Only what's useful for composition—IDs, endpoints, etc.
  *Don’t expose internal resource details.*

### Patterns

* **Consistent Naming & Tagging:** Use predictable names and common tags.
* **Version Pinning:** Lock Terraform and provider versions in `versions.tf`.
* **Centralize Data Sources:** Place all external data lookups in one file and pass results to submodules.

### File Structure

```
/main.tf           # Core logic
/variables.tf      # Inputs
/outputs.tf        # Outputs
/locals.tf         # Computed values
/versions.tf       # Version constraints
/dependencies.tf   # Data sources
/examples/         # Usage demos
/modules/          # Optional submodules
/test/             # Automated tests
/verify/           # Access verification harness (lfverify)
```

### AWS Best Practices

* Use `aws_iam_policy_document` instead of inline JSON for policies.
* Default to encryption with customer-managed KMS.
* Create log groups explicitly.

### Avoid

* **God Modules:** Don’t build modules that do everything.
* **Too Many Inputs:** Limit options; use environment-based defaults.
* **Implicit Dependencies:** Accept IDs as inputs, not naming assumptions.
* **Tight Coupling:** Modules shouldn’t assume other modules’ structure.

### Documentation & Testing

* Provide clear examples and rationale in `README.md`.
* Use `terraform-docs` for reference docs.
* Ensure modules are easily testable (`terraform plan` with example configs).

### Release & CI/CD

* Tag releases on `main` with semantic versioning.
* Use GitHub Actions (or similar) to run format, validate, and test steps automatically.

### AI Agent Checklist

* [ ] Single responsibility & clear purpose
* [ ] Minimal, validated inputs and meaningful outputs
* [ ] Predictable naming/tagging
* [ ] Centralized external dependencies
* [ ] Example configs and docs provided
* [ ] Tested for `plan` success and edge cases

---

**Summary:**
Favor small, focused modules with clear interfaces and strong defaults. Compose modules for complex scenarios. Document intent and usage. Avoid monolithic, over-configured designs. **Simplicity and clarity beat feature-completeness.**

## Terraform Style Guide

*Based on the [Gruntwork](https://docs.gruntwork.io/guides/style/terraform-style-guide/) and [HashiCorp](https://developer.hashicorp.com/terraform/language/style) guides. Focus: simple, reasoning-friendly infrastructure.*

### Core Principles

* **Choose simple over easy:** Each component should have one clear responsibility; prefer clarity over shortcuts.
* **Explicit over implicit:** Make all dependencies and resource relationships obvious.
* **Localize change:** Changes should not require understanding distant code.
* **Composition over configuration:** Build small, independent modules with clear interfaces and minimal assumptions.

### Understanding Terraform Behavior

* Be able to answer:

  * What will be created?
  * In what order?
  * What changes if a variable changes?
  * What external dependencies exist?
* Make dependencies explicit (avoid hidden dependencies through naming/data sources).
* Ensure changes to variables affect only what is expected.

### Design Patterns

* **Module boundaries:** Each module should have a single reason to change (e.g., VPC, compute).
* **Interface design:** Use variables/outputs to define clear, minimal contracts.
* **Data flow:** Ensure values flow in one direction and are derived in locals when needed.

### Syntax and Style

* **Formatting:** Enforced by `terraform fmt` (2-space indent, 120-char lines, blank lines between resources, trailing newline).
* **Naming:** Use `snake_case` and descriptive names with consistent prefixes.
* **Comments:** Use `#` for comments, `----` for section headers, and always explain non-obvious code.
* **Variables:** Always provide descriptions and types; prefer explicit objects over free-form maps; add validation as needed.

### Avoiding Complexity

* **No implicit dependencies:** Reference resources directly, not by naming convention.
* **Avoid nested conditionals:** Use locals to simplify boolean logic.
* **No magic values:** Use variables and data sources, not hardcoded strings or numbers.
* **Single-purpose modules:** Avoid modules overloaded with flags for optional features.

### AI Agent Guidelines

* **Prioritize:** Reasoning clarity, localized change, explicit dependencies, clean interfaces, correct syntax.
* **Generate self-explanatory code:** Comment rationale for settings and explain resource decisions.
* **When refactoring:** Preserve behavior, extract complexity to locals, make dependencies explicit, and clarify logic.
* **Testing:** Verify behavioral correctness, dependency resolution, and predictable change impact.

---

**Remember:** Simple code enables reliable change and long-term maintainability.


## Terraform Test Guide

### Testing Philosophy

* **Test the module contract**: Focus on configuration, planning, outputs, and edge cases—not cloud provider itself.
* **Simple over comprehensive**: One concern per test; avoid brittle “cover everything” tests.
* **Plan-only preferred**: Validate `terraform plan` outputs, not real cloud provider state (avoid unnecessary costs).

### Test Design

* **Single responsibility**: One aspect per test (e.g., defaults, feature flags).
* **Clear failures**: Assertions should explain what’s wrong.
* **Test independence**: Use unique names and don’t share state.
* **Focus on essentials**: Test desired behaviors, not implementation details.

### Repository Organization

* **modules/**: Terraform modules
* **examples/**: Minimal (`defaults/`), full (`complete/`) and other common usage examples
* **test/**: Terratest Go tests for examples
* **verify/**: Access verification harness, with its own Go module and Terraform fixture; live runs only through `verify-*` make targets

Each example needs: `main.tf`, `variables.tf`, `outputs.tf`, `versions.tf`, `terraform.auto.tfvars`, `README.md`

### Test Implementation Pattern

* Use a unique name per test run
* Use `terraform.Plan` for validation
* Use clear, scenario-specific test names
* Organize with shared utilities in `test/shared_test.go`

**Test template:**

```go
func TestModuleExample(t *testing.T) {
    t.Parallel()
    testID := fmt.Sprintf("test-%d", time.Now().Unix())
    terraformOptions := &terraform.Options{
        TerraformDir: "../examples/defaults",
        Vars: map[string]interface{}{"name": testID},
        RetryableTerraformErrors: getRetryableErrors(),
        MaxRetries: 3,
        TimeBetweenRetries: 5 * time.Second,
    }
    defer terraform.Destroy(t, terraformOptions)
    terraform.Init(t, terraformOptions)
    planOutput := terraform.Plan(t, terraformOptions)
    assert.Contains(t, planOutput, "module.main.aws_kms_key.main[0]")
}
```

**Shared helpers:**

```go
func generateTestName(prefix string) string { /* unique Brockhoff Terraform module names */ }
func getBaseTerraformOptions(dir string) *terraform.Options { /* common options */ }
func getRetryableErrors() map[string]string { /* retry logic for transient errors */ }
```

### Test Types

* **Configuration validation**: Plan succeeds, expected resources created.
* **Feature flag**: Feature is present/absent based on input.
* **Input validation**: Bad inputs fail early.

### Error Handling

* **Retry only transient errors** (timeouts, cloud provider throttling); fail on permanent ones (validation, permissions).

### CI/CD

* Use unique resource names, plan-only tests, and timeouts to control cost and conflicts.
* Run with `make test`.

### AI Agent Guidelines

* **Review**: Is test purpose clear? Will failures be obvious? Are tests isolated and focused on contracts?
* **Generate**: Name tests after scenarios and expected outcomes. Test only what the module promises.
* **Maintain**: Preserve test intent; update assertions as needed; keep tests isolated.
* **Debug**: Check assertion error, inspect plan, validate inputs, run plan manually if needed.

### Anti-Patterns

* **Don’t**: Test all input combinations, implementation details, or write complex, multi-scenario tests in one function.
* **Do**: Test key use cases, contract, and keep logic clear.

### Key Points

1. Test what the module promises, not the cloud provider.
2. One simple, clear purpose per test.
3. Failures must be obvious and actionable.
4. Prefer plan-only tests for speed and cost.
5. All tests must be independent.

---

**Goal:** Simple, essential, and maintainable contract tests for Terraform modules.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:46cd31e7 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/core-concepts/sync-concepts.md for details and anti-patterns.

## Agent Context Profiles

The managed Beads block is task-tracking guidance, not permission to override repository, user, or orchestrator instructions.

- **Conservative (default)**: Use `bd` for task tracking. Do not run git commits, git pushes, or Dolt remote sync unless explicitly asked. At handoff, report changed files, validation, and suggested next commands.
- **Minimal**: Keep tool instruction files as pointers to `bd prime`; use the same conservative git policy unless active instructions say otherwise.
- **Team-maintainer**: Only when the repository explicitly opts in, agents may close beads, run quality gates, commit, and push as part of session close. A current "do not commit" or "do not push" instruction still wins.

## Session Completion

This protocol applies when ending a Beads implementation workflow. It is subordinate to explicit user, repository, and orchestrator instructions.

1. **File issues for remaining work** - Create beads for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **Handle git/sync by active profile**:
   ```bash
   # Conservative/minimal/default: report status and proposed commands; wait for approval.
   git status

   # Team-maintainer opt-in only, unless current instructions forbid it:
   git pull --rebase
   bd dolt push
   git push
   git status
   ```
5. **Hand off** - Summarize changes, validation, issue status, and any blocked sync/commit/push step

**Critical rules:**
- Explicit user or orchestrator instructions override this Beads block.
- Do not commit or push without clear authority from the active profile or the current user request.
- If a required sync or push is blocked, stop and report the exact command and error.
<!-- END BEADS INTEGRATION -->

<!-- BEGIN BEADS CODEX SETUP: generated by bd setup codex -->
## Beads Issue Tracker

Use Beads (`bd`) for durable task tracking in repositories that include it. Use the `beads` skill at `.agents/skills/beads/SKILL.md` (project install) or `~/.agents/skills/beads/SKILL.md` (global install) for Beads workflow guidance, then use the `bd` CLI for issue operations.

### Quick Reference

```bash
bd ready                # Find available work
bd show <id>            # View issue details
bd update <id> --claim  # Claim work
bd close <id>           # Complete work
bd prime                # Refresh Beads context
```

### Rules

- Use `bd` for all task tracking; do not create markdown TODO lists.
- Run `bd prime` when Beads context is missing or stale. Codex 0.129.0+ can load Beads context automatically through native hooks; use `/hooks` to inspect or toggle them.
- Keep persistent project memory in Beads via `bd remember`; do not create ad hoc memory files.

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/core-concepts/sync-concepts.md for details and anti-patterns.
<!-- END BEADS CODEX SETUP -->
