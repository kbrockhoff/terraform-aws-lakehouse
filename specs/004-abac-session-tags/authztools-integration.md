# authztools Integration: Cedar Policy to Lakehouse ABAC

**Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md) | **Date**: 2026-12-29 | **Revised**: 2026-12-30 (principal model)

This document compares the 004 spec and plan with `authorization-aidlc-tools` (`authztools`). The
sources are its README, the Lake Formation translator (`src/authztools/translate/lakeformation/`),
`docs/guide/policy-repository.md`, `docs/design/shared-workflows.md`, ADR-0002, `intent.md`, and
beads epic `authztools-f78` ("deploy into terraform-aws-lakehouse accounts").

The target model: data access rules are written in Cedar, stored in git, linted and formally
verified, and then turned into Lake Formation configuration.

## Summary

The two designs don't fit together yet:

- `authztools` treats every policy principal as its own IAM role, with fixed attributes from a
  committed snapshot. 004 has many people sharing one federated role, with their attributes
  arriving as session tags at sign-in.
- Neither repo has a step that turns Cedar rules into 004 mappings.
- `authztools` plans to own all Lake Formation configuration in lakehouse accounts, while 004 has
  the lakehouse module and its reconciler creating grants.

## Principal model

`authztools` principals can be users, groups or IAM roles. On AWS the Lake Formation principal is
always an IAM role, but the attributes come from the **user who assumed the role** for that
session. For example:

- A data analyst role exists per S3 Tables namespace. Many users assume it.
- Each user carries an `employee_id` attribute, which may drive a Lake Formation row filter.
- Each user carries a `department` attribute, which may drive access to LF-tagged columns.

This is the model 004 already uses: a shared, eligible role carries the session, and per-user
attributes arrive as IdP-asserted session tags. In Cedar:

- the principal is the user: `principal is User in Role::"<namespace>_analyst"`;
- the IAM role is a group-like entity, and the target config maps *that* entity to an ARN;
- `principal.department`, `principal.employee_id` and similar attributes are declared as
  session-tag-sourced, like the AgentCore target's `claims` block;
- tenant and zone are fixed by the role and namespace, never by a session tag.

Consequences, reflected in the table below:

- D3 is no longer blocking for 004; it becomes an `authztools` change.
- `native_grant` is the primary method (D13), because users assume the analyst role itself.
- Per-user row filters are a new requirement (D6), pending sandbox item S8.
- Tag provenance (FR-012) becomes security-critical (D15).

## Proposed flow

The flow assumes one decision that still needs confirming (D1): `authztools` stays the authority
for the *policy*, and generates the lakehouse module's inputs (`attribute_mappings`) instead of its
own Lake Formation resources. The module stays the only writer of Lake Formation configuration in
lakehouse accounts. Discrepancies are marked ⚠ D#.

```mermaid
flowchart TD
    subgraph repo["Policy repository (git)"]
        A1["Author (person or AI agent) edits Cedar:<br/>schema.cedarschema, policies.cedar, invariants"]
        A2["targets/lakehouse.yaml<br/>session-tag encoding, tenant, zones,<br/>eligible principals, trusted tag sources ⚠D2 D5"]
        A3["data/entities.json snapshot<br/>tables and labels only, no per-person attributes ⚠D3"]
        A4["data/lf-account-state.yaml<br/>module personas, other tenants, IAMAllowedPrincipals ⚠D9"]
    end

    A1 & A2 & A3 & A4 --> PR["Pull request"]

    subgraph check["authz-check job: no cloud access"]
        C1["authztools lint cedar<br/>L0 to L4, plus a new rule: tenant or zone never from principal attributes ⚠D8"]
        C2["authztools verify: SymCC invariants<br/>tenant isolation, sensitivity ceiling, read-only ABAC,<br/>for EVERY session-tag value ⚠D3"]
        C3["authztools translate lakehouse-abac (new mode) ⚠D1 D2<br/>allowed session-tag values x label lattice -> attribute_mappings<br/>multi-attribute rules -> native_grant or fold ⚠D4<br/>row filters, write, pii-gated columns -> untranslatable, folded closed ⚠D6 D7"]
        C4["I6 soundness proof<br/>module semantics model + account state => source ⚠D9 D10"]
        C5["authztools report: verdict, access diff, SARIF"]
        C1 --> C2 --> C3 --> C4 --> C5
    end

    PR --> C1
    C5 -->|"verdict fails"| X1(["PR blocked; authztools explain replays the counterexample"])
    C5 -->|"verdict passes"| REV{{"Review: policy diff + access diff"}}
    REV -->|merge to main| SIGN["Sign bundle, cosign keyless<br/>subject: tenants/&lt;tenant&gt;.abac.auto.tfvars.json"]

    subgraph deploy["Lakehouse deployment pipeline: terraform-aws-lakehouse"]
        D1["attestation verify<br/>generated tfvars is an attested subject ⚠D11"]
        D2["terraform plan, root or standalone tenant<br/>plan-time checks FR-004, role budget, trust size"]
        D3{{"Environment approval"}}
        D4["terraform apply<br/>attribute roles + LF-tag grants (attribute_role)<br/>reconciler + desired.json (native_grant)"]
        D5["Reconciler Lambda: conditioned named grants<br/>on table and catalog events + every 15 min ⚠D10 D11"]
        D1 --> D2 --> D3 --> D4 --> D5
    end

    SIGN --> D1

    subgraph runtime["AWS runtime"]
        R1["User signs in at IdP<br/>SAML/OIDC asserts session tags, e.g. department, employee_id"]
        R2["Assumes the namespace's data analyst role<br/>trust pins which tag keys may be set ⚠D15"]
        R3b["native_grant (primary) ⚠D13: Lake Formation evaluates<br/>conditions on principalTags on the analyst role<br/>columns: department -> domain-tagged columns ⚠D14<br/>rows: employee_id filter grant, if S8 confirms ⚠D6"]
        R3a["attribute_role (fallback): chain into a<br/>per-label-value role; trust checks aws:PrincipalTag"]
        R4["Athena query -> Lake Formation decision -> CloudTrail"]
        R1 --> R2 --> R3a & R3b --> R4
    end

    D4 -.-> R3a
    D5 -.-> R3b

    subgraph assure["Continuous assurance"]
        V1["lfverify full run, sandbox: FR-017 cases"]
        V2["authztools lakeformation drift, nightly ⚠D9<br/>must accept module and reconciler grants as owned"]
        V3["Drift issue (authz-drift label)"]
        V2 -->|drift| V3
    end

    D4 --> V1
    D4 --> V2
    R4 -.->|audit evidence| V2
```

## Discrepancies

| ID | Severity | Discrepancy | Where | Suggested resolution |
|---|---|---|---|---|
| **D1** | **Blocking** | **Who owns Lake Formation configuration.** The `authztools-f78` decision is that `authztools` stays the single Lake Formation authority and adapts to the lakehouse module. Its output writes Lake Formation tags, tag assignments, grants and data lake settings directly. 004 makes the module and its reconciler create grants (attribute roles, reconciler grants), and nothing in `authztools` creates IAM roles, trust policies or a reconciler. | `authztools` `f78` epic, `emit.py`; 004 FR-011, plan Compute and Security | Decide the split before implementing either side. Recommended: `authztools` owns the policy and emits module inputs (a new `translate lakehouse-abac` target). The module stays the only writer of Lake Formation resources in lakehouse accounts. Update `f78` to match. |
| **D2** | **Blocking** | **Where mappings are written.** 004 has tenants write `attribute_mappings` by hand in HCL tfvars, with the tag-value translation (`Finance → [finance]`) in Terraform. In the intended flow the rules are Cedar in git, so hand-written mappings become a second, unchecked source of truth. | 004 FR-001/FR-002; `authztools` Cedar source | Make `attribute_mappings` a *generated* artifact. The Cedar policy says what access a value grants; `targets/lakehouse.yaml` says how IdP values encode Cedar attributes (like the AgentCore target's `claims` block). Add a 004 note that the input is designed to be machine-generated, and a validation or README rule against hand edits when a policy repo owns the tenant. |
| **D3** | Medium (`authztools` change; was Blocking) | **Principal model.** `authztools` maps each policy principal to its own IAM role (`role_arn: …/{id}`; two principals may not share a role), and principal attributes come from the committed `entities.json`, which the soundness proof pins. With the user-in-role model (see Principal model), many users share one role and their attributes come from session tags. 004 already works this way, so no 004 change is needed. | `authztools` `config.py` and `translator.py` (bindings); 004 FR-005, FR-007, FR-010 | In `authztools`: model the IAM role as a group-like entity (`User in Role::"…"`) and map `role_arn` to that role entity, not to each user. Declare user attributes as session-tag-sourced, like AgentCore's `claims`. Proofs must hold for every attribute value, so `entities.json` lists roles and resources, and users only as test fixtures. This should close `intent.md` open question 3 ("Lake Formation ABAC scope"). |
| **D4** | High | **Rules that combine two attributes.** The reference policy grants on `domains.contains(domain) && classification <= clearance`, two session-derived attributes ANDed together. The user-in-role model makes these likely: "department X sees its tagged columns, and only rows for the user's own employee id". A 004 mapping drives exactly one label, and separate mappings add access together. Two mappings would therefore grant more than the rule allows. `attribute_role` (one role per single label value) cannot express the combination at all. | 004 FR-002, FR-003; reference `policies.cedar` lines 11–28 | Either extend `native_grant` to take several tag conditions ANDed together (the Lake Formation condition language is Cedar, so it fits), or have the translator refuse or fold such rules closed and report them. Don't let separate mappings stand in for a conjunction. |
| **D5** | High | **List-valued and ranked attributes.** Cedar uses `domains: Set<Domain>`, `regions: Set<Region>` and a numeric `clearance` rank. 004 assumes single-valued session tags; a list is handled by one value translating to several labels, or by several keys. The rank needs a downward closure (clearance 2 → public, internal, confidential), and the lakehouse sensitivity vocabulary is an ordered list of strings, not `Long` ranks. `intent.md` §8 hole 4 already warns that JSON-array tags matched with `like` over-match. | 004 Assumptions; `authztools` schema and `intent.md` §8 | Fix an encoding in the target config: one tag key per set member (`Domain_finance=true`), or a closed set of tag values that each translate to a whole set. Generate rank closures in the translator. Map Cedar ranks to lakehouse sensitivity values by name in config. |
| **D6** | **Blocking** (was High) | **Per-user row filters.** Row filtering by `employee_id` is a requirement, but 004 puts attribute-derived row filters out of scope (`spec.md` Out of Scope) and requires that no eligible principal is a row-filtered reader. As far as we know, data cells filter row expressions are static and cannot reference the caller's principal tags; this is unverified. | 004 Out of Scope, T014 rule 14; module `permissions.tf` (named filter grants); `authztools` README (data cells filters) | Run sandbox item **S8** first: can Lake Formation filter rows by a principal tag? If filter expressions are static, choose among: (a) one filter per `employee_id` value, granted with a `principalTags.employee_id` condition and managed by the reconciler (scales with headcount; check filter quotas); (b) restrict row rules to coarse attributes such as department or region; (c) enforce per-employee rows outside Lake Formation, reported as untranslatable. Then move row filters from Out of Scope into a 004 extension. Until then the translator folds such rules closed. |
| **D7** | Medium | **Writes and boolean column gates.** `authztools` maps `write → INSERT, DELETE`, and its PII rule gates a `pii` column tag on `principal.pii_access`. 004 is read-only (FR-008) and drives only domain, sensitivity or regulation, so it has no PII-flag mapping. | 004 FR-003, FR-008; `authztools` `lakeformation.yaml` | Writes through session attributes are untranslatable (folded closed). Express PII as a lakehouse sensitivity or regulation label, so `pii_access` becomes a regulation or sensitivity mapping; otherwise mark it untranslatable. |
| **D8** | Medium | **Tenant isolation.** The `authztools` schema and grants have no tenant concept: its tag expressions never include the lakehouse tenant key. 004 requires every grant to carry the tenant term and forbids deriving tenant or zone from session tags. A Cedar rule like `principal.tenant == resource.tenant` would mean tenant comes from a session tag. | 004 FR-003, FR-009; `authztools` tag expressions | Add `tenant` as a resource attribute bound to the lakehouse tenant key. Add a lint rule refusing any principal-attribute condition on tenant or zone, and a standard invariant ("never cross-tenant") proved by SymCC. |
| **D9** | Medium | **Grants the proof and drift can't see.** Lake Formation adds every grant together. The soundness proof models only `authztools`' own plan plus `account_state`, and `f78.6` (declaring module grants as account facts) is still open. Attribute-role grants and reconciler grants aren't in that model either, so `authztools lakeformation drift` (planned, `1bp.6`) would report them as foreign grants. | `authztools` `f78.6`, `1bp.6`; 004 FR-016 | Generate the account state from the module's `attribute_mappings` output and from reconciler-owned grants, identified by the ownership marker. Treat marker-carrying grants as owned in drift. |
| **D10** | Medium | **Proof of the reconciler's output.** The soundness proof covers what is attested at plan time. Under `native_grant`, the actual per-table grants are worked out at runtime from live table tags, so the attested artifact (`desired.json`) isn't the grant set Lake Formation enforces. | 004 plan R5, Compute; shared workflows §5 (plan-to-apply integrity) | Prove the reconciler's *algorithm*: model "conditioned grant on every table whose labels match" as a tag-expression grant with a principal-tag condition, and prove it once. Then attest `desired.json`. The reconciler's unit tests and the 004 equivalence harness case cover the code. |
| **D11** | Low | **Attestation in the lakehouse pipeline.** `authztools` requires the apply job to verify that every deployed file is an attested subject. The lakehouse pipeline has no attestation step. | Shared workflows §5; 004 tasks have no attestation step | Add an `attestation verify --subject tenants/<t>.abac.auto.tfvars.json` gate to the lakehouse deployment workflow. Optionally record the bundle digest in the tenant's `attribute_mappings` output, for access reviews (FR-016). |
| **D13** | High | **Primary method.** Users assume the namespace's analyst role itself. Under `attribute_role` they would have to chain into a second, per-label-value role, so the role in the grant is no longer the analyst role. 004 presents the two methods as equal options. | 004 FR-005, plan Security | Make `native_grant` the default and primary method in the 004 spec and plan. Keep `attribute_role` as a fallback for Regions or features without conditioned grants. |
| **D14** | Medium | **Department on column tags.** Tag-expression grants already evaluate column tags (`modules/tenant/permissions.tf:204`), and writer pipelines label columns. But FR-003 allows mappings to drive only domain, sensitivity or regulation; there is no department key. | 004 FR-003; module `lf-tags.tf` | Decide: map `department` onto `domain` values (simplest, no new key), or allow a tenant-defined label key, with its own vocabulary and pipeline labelling (cleaner if departments don't line up with data domains). Record the decision in the spec. |
| **D15** | High | **Tag provenance is security-critical.** If a user can set their own `employee_id` or `department` session tag, they can read another employee's rows or another department's columns. FR-012 and deviation D1 cover provenance, but not as a must-test security boundary. | 004 FR-012, plan R6 and D1, sandbox S7 | The analyst role's trust policy allows `sts:TagSession` only for keys the IdP asserts. Extend S7 so a user tries to set their own `employee_id` and is denied. In `authztools`, record "session tags come only from the IdP" as a trust-base assumption, with a lint rule. |
| **D12** | Low | **Data lake settings and catalogs.** Already tracked in `f78`: `authztools` writes data lake settings authoritatively (`f78.1`), uses a single `catalog_id` (`f78.3`, `f78.4`), creates its own tag keys (`f78.5`), and replaces all tags on a resource, including database tags (`f78.2`). Any of these would also strip 004's tenant and database labels. | `authztools` `emit.py`; lakehouse 003 account settings | No new action if D1 is resolved as recommended, because `authztools` then emits no Lake Formation resources for lakehouse accounts. Otherwise all six `f78` children are prerequisites. |

## Resolution status (2026-12-31)

These are amended in `spec.md`, `plan.md` and `tasks.md` (T066–T073):

| ID | Resolution |
|---|---|
| D2 | FR-001 accepts a generated input, `abac_attribute_mappings` (tenant, then mapping name), in the authztools shape, in both entry points. FR-004 validations apply to it, and a name defined in both maps fails. Plan: *Generated mappings input*. |
| D4 | FR-002 adds `require_session_tags`, ANDed into the condition. FR-006 says a conjunction must be one mapping. Attribute roles carry it too, as extra `aws:PrincipalTag` trust conditions, because IAM ANDs condition keys. authztools currently assumes conjunctions need `native_grant`. |
| D13 | `native_grant` is the default. `attribute_role` is the fallback, and becomes the default if S1 or S6 fails. |
| D15 | FR-013 makes self-tagging a release gate. Under the default method the eligible role is the only barrier, so S7 (T008 case 6) and harness T072 test self-set `EmployeeId` and `Department` on it. |

Found while resolving D2: Terraform auto-loads `*.auto.tfvars.json` only from the root module
directory, and a variable set by several files takes the last file's value whole. authztools'
per-tenant files (`tenants/<tenant>.abac.auto.tfvars.json`) therefore cannot simply be dropped in.
Consumers merge them with a `fileset` locals block (plan, *Generated mappings input*).

After sandbox S8 (2026-12-31, `plan.md` S8):

| ID | Resolution |
|---|---|
| D6 | FR-020: native mappings may declare a row filter. Lake Formation RLS policies support dynamic attributes (`employee_id = ${context.iam.EmployeeId}`), attached by LF-tag expression to each eligible role; a missing tag matches no rows. The reconciler manages them (no Terraform or CloudFormation resource). |
| D14 | Department maps onto the domain label; no tenant-defined keys (FR-003). |
| xrgu.9 | Describe-only mappings allowed (`access = "describe"`); sandbox S9 checks column metadata. |
| xrgu.10 | Several keys driving one label stay refused; set membership uses closed tag values (FR-004). |

S8 also found that Lake Formation accepts a grant `Condition` only for `<account>:IAMPrincipals`,
and conditions cannot reference the caller's ARN. Native-method eligibility is therefore a reserved
role tag, `lakehouse:abac-eligible:<tenant> = true`, required in every condition (FR-007 amended).
For authztools this is a binding assumption: "only the named roles carry the eligibility tag".

Still open: the regulation semantics (`awslkhs-xrgu.8`).

## What to do first

**Revised 2026-12-30** for the principal model. The original list follows this one.

1. Run sandbox item S8 (per-user row filtering via principal tags). It decides whether
   `employee_id` filtering can happen in Lake Formation at all.
2. Amend 004:
   - make `native_grant` the default (D13);
   - move row filters from Out of Scope to an extension that depends on S8 (D6);
   - allow conditions on several attributes (D4);
   - decide department → domain vs a new label key (D14);
   - extend S7 to test self-asserted tags (D15).
3. In `authztools`: the user-in-role principal model with session-tag-sourced attributes (D3),
   and the tag-provenance assumption and lint (D15).

Original list:

1. **Decide D1, D2 and D3 together.** They decide whether 004 needs changes at all. With the
   recommended split, 004 needs only small amendments:
   - generated mappings (D2);
   - multi-attribute native conditions (D4);
   - owned-grant drift semantics (D9).

   Most of the work moves to `authztools`:
   - a `lakehouse-abac` translate target;
   - a session-tag principal kind;
   - a tenant lint rule and invariant;
   - the module semantics model.
2. **If you choose that split, update `authztools-f78`** so its decision record says "single
   policy authority; the lakehouse module enforces" instead of "single Lake Formation authority".
   Then file beads in both repos for D4–D11.
3. **The 004 sandbox tasks are unaffected** and can go ahead. S1 and S7 especially, since D4 and
   D10 depend on how Lake Formation's conditions behave.
