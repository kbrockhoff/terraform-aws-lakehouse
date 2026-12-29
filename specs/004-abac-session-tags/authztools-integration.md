# authztools Integration: Cedar Policy to Lakehouse ABAC

**Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md) | **Date**: 2026-12-29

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
        R1["User signs in at IdP<br/>SAML/OIDC asserts session tags, e.g. Department=FinOps"]
        R2["Eligible federated role session"]
        R3a["attribute_role: assume the per-label-value role<br/>trust checks aws:PrincipalTag"]
        R3b["native_grant: Lake Formation evaluates the<br/>Cedar condition on principalTags"]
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
| **D3** | **Blocking** | **Principal model.** `authztools` maps each policy principal to its own IAM role (`role_arn: …/{id}`; two principals may not share a role). Principal attributes come from the committed `entities.json`, and the soundness proof pins them to that snapshot. In 004, many people share one eligible role and their attributes come from session tags per session. That breaks both the one-role-per-principal rule and the snapshot pinning. | `authztools` `config.py` and `translator.py` (bindings); 004 FR-005, FR-007, FR-010 | Add a session-tag principal kind to the Lake Formation target, modelled on the AgentCore `claims` design. The principal becomes the end user with tag-sourced attributes, and the proof must hold for every attribute value, not snapshot values. The eligible IAM role becomes a carrier, recorded as a trust-base assumption. `intent.md` open question 3 ("Lake Formation ABAC scope") is still unresolved and should be closed by this. |
| **D4** | High | **Rules that combine two attributes.** The reference policy grants on `domains.contains(domain) && classification <= clearance`, two session-derived attributes ANDed together. A 004 mapping drives exactly one label, and separate mappings add access together. Two mappings would therefore grant more than the rule allows. `attribute_role` (one role per single label value) cannot express the combination at all. | 004 FR-002, FR-003; reference `policies.cedar` lines 11–28 | Either extend `native_grant` to take several tag conditions ANDed together (the Lake Formation condition language is Cedar, so it fits), or have the translator refuse or fold such rules closed and report them. Don't let separate mappings stand in for a conjunction. |
| **D5** | High | **List-valued and ranked attributes.** Cedar uses `domains: Set<Domain>`, `regions: Set<Region>` and a numeric `clearance` rank. 004 assumes single-valued session tags; a list is handled by one value translating to several labels, or by several keys. The rank needs a downward closure (clearance 2 → public, internal, confidential), and the lakehouse sensitivity vocabulary is an ordered list of strings, not `Long` ranks. `intent.md` §8 hole 4 already warns that JSON-array tags matched with `like` over-match. | 004 Assumptions; `authztools` schema and `intent.md` §8 | Fix an encoding in the target config: one tag key per set member (`Domain_finance=true`), or a closed set of tag values that each translate to a whole set. Generate rank closures in the translator. Map Cedar ranks to lakehouse sensitivity values by name in config. |
| **D6** | High | **Row filters.** `authztools` emits a data cells filter per principal from `principal.regions`. 004 puts attribute-derived row filters out of scope, and requires that no eligible principal is a row-filtered reader. Lake Formation ABAC does support conditioned grants on data filters. | 004 Out of Scope, T014 rule 14; `authztools` README (data cells filters) | For now, the translator marks row rules over session attributes untranslatable and folds them closed, so the rows are denied. That is reported and acknowledged in the policy config. Consider a later 004 extension: conditioned data-filter grants under `native_grant`. |
| **D7** | Medium | **Writes and boolean column gates.** `authztools` maps `write → INSERT, DELETE`, and its PII rule gates a `pii` column tag on `principal.pii_access`. 004 is read-only (FR-008) and drives only domain, sensitivity or regulation, so it has no PII-flag mapping. | 004 FR-003, FR-008; `authztools` `lakeformation.yaml` | Writes through session attributes are untranslatable (folded closed). Express PII as a lakehouse sensitivity or regulation label, so `pii_access` becomes a regulation or sensitivity mapping; otherwise mark it untranslatable. |
| **D8** | Medium | **Tenant isolation.** The `authztools` schema and grants have no tenant concept: its tag expressions never include the lakehouse tenant key. 004 requires every grant to carry the tenant term and forbids deriving tenant or zone from session tags. A Cedar rule like `principal.tenant == resource.tenant` would mean tenant comes from a session tag. | 004 FR-003, FR-009; `authztools` tag expressions | Add `tenant` as a resource attribute bound to the lakehouse tenant key. Add a lint rule refusing any principal-attribute condition on tenant or zone, and a standard invariant ("never cross-tenant") proved by SymCC. |
| **D9** | Medium | **Grants the proof and drift can't see.** Lake Formation adds every grant together. The soundness proof models only `authztools`' own plan plus `account_state`, and `f78.6` (declaring module grants as account facts) is still open. Attribute-role grants and reconciler grants aren't in that model either, so `authztools lakeformation drift` (planned, `1bp.6`) would report them as foreign grants. | `authztools` `f78.6`, `1bp.6`; 004 FR-016 | Generate the account state from the module's `attribute_mappings` output and from reconciler-owned grants, identified by the ownership marker. Treat marker-carrying grants as owned in drift. |
| **D10** | Medium | **Proof of the reconciler's output.** The soundness proof covers what is attested at plan time. Under `native_grant`, the actual per-table grants are worked out at runtime from live table tags, so the attested artifact (`desired.json`) isn't the grant set Lake Formation enforces. | 004 plan R5, Compute; shared workflows §5 (plan-to-apply integrity) | Prove the reconciler's *algorithm*: model "conditioned grant on every table whose labels match" as a tag-expression grant with a principal-tag condition, and prove it once. Then attest `desired.json`. The reconciler's unit tests and the 004 equivalence harness case cover the code. |
| **D11** | Low | **Attestation in the lakehouse pipeline.** `authztools` requires the apply job to verify that every deployed file is an attested subject. The lakehouse pipeline has no attestation step. | Shared workflows §5; 004 tasks have no attestation step | Add an `attestation verify --subject tenants/<t>.abac.auto.tfvars.json` gate to the lakehouse deployment workflow. Optionally record the bundle digest in the tenant's `attribute_mappings` output, for access reviews (FR-016). |
| **D12** | Low | **Data lake settings and catalogs.** Already tracked in `f78`: `authztools` writes data lake settings authoritatively (`f78.1`), uses a single `catalog_id` (`f78.3`, `f78.4`), creates its own tag keys (`f78.5`), and replaces all tags on a resource, including database tags (`f78.2`). Any of these would also strip 004's tenant and database labels. | `authztools` `emit.py`; lakehouse 003 account settings | No new action if D1 is resolved as recommended, because `authztools` then emits no Lake Formation resources for lakehouse accounts. Otherwise all six `f78` children are prerequisites. |

## What to do first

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
