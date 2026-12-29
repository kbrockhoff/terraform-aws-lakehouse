# Infrastructure Specification: Attribute-Based Access from Identity Session Tags

**Spec ID**: `004-abac-session-tags`
**Created**: 2026-12-05
**Status**: Draft (clarified 2026-12-05: Q1 domain, sensitivity, and regulation are mappable;
Q2 only sessions of principals a mapping names are eligible; Q3 both evaluation methods,
selectable per mapping)
**Input**: User description: "add attribute-based access control and use of session-tags. each tenant
should be able to supply mappings between session tags and platform-level lf-tags. an example of
this would be a session tag specifying the domain an identity is a member of"

## Executive Summary *(mandatory)*

This specification adds attribute-based access control (ABAC) to the `001-governed-lakehouse`
platform. Today a tenant grants data access to named roles, and each reader persona lists its
allowed sensitivity, regulation, and domain label values statically. Under this change, a tenant can
also declare **attribute mappings**: rules that translate a session tag carried by an identity's
session (for example `Department=Finance`, asserted by the organization's identity provider at
sign-in) into values of the platform's own data labels (for example `domain = finance`).

An identity's access to a tenant's data is then derived from who the identity is, as asserted by a
trusted identity source, instead of from a separate role per team, domain, or clearance. When an
identity's attributes change at the identity provider, its data access changes at its next session
without any change to the platform configuration.

The change keeps every guarantee of the existing access model:

- tenant isolation is never derived from a session tag;
- unmapped or missing attributes grant nothing (fail closed);
- mappings are bounded by the declaring tenant's own scope;
- every attribute-derived grant is auditable and verified by the access-verification harness from
  `002-lf-access-verification`.

## Problem Statement *(mandatory)*

### Current State

The platform (specs `001` to `003`) provides:

- platform-owned data labels for **sensitivity**, **regulation** (one label per regulation),
  **data zone**, and **domain**, plus one tenant-owned isolation label per tenant;
- tenant reader personas, each bound to one named principal, with static lists of allowed zones,
  sensitivity values, regulations, and domains;
- label-expression grants, so new tables are covered automatically once labeled;
- an account setting for authorized session tag values, which is declared empty (`003`);
- optional integration of the permission service with a workforce identity center (`003` FR-032).

Gaps:

- **Role explosion.** Giving finance analysts finance-domain data and marketing analysts
  marketing-domain data requires one role and one reader persona per domain, per tenant. The number
  of roles grows with domains × sensitivity tiers × tenants.
- **Attributes already exist but are ignored.** Organizations already assert department, domain,
  clearance, and similar attributes as session tags when users federate in. The platform cannot use
  them, so the same facts are maintained twice: once in the identity provider, once in the platform configuration.
- **Slow and error-prone access changes.** When a person moves teams, their data access changes only
  after someone edits the role mapping or tenant configuration and applies it. Stale access persists
  in the meantime.

### Desired State

- Each tenant declares zero or more attribute mappings as part of its tenant definition. A mapping
  names a session tag key, the platform label it drives, and how tag values translate into label
  values.
- An identity whose session carries a mapped tag reads exactly the tenant data whose labels match
  the translated values, within the limits set by the tenant (zone, sensitivity ceiling,
  regulations), and nothing else.
- Static reader personas continue to work unchanged. Tenants that declare no mappings see no change.
- Only session tags from a trusted identity source can drive access. A principal cannot raise its
  own access by setting its own tags.

### Business Impact

- **Benefits:**
  - Fewer roles and reader personas. Access scales with attributes, not with domain × tier × tenant
    combinations.
  - Joiner/mover/leaver changes at the identity provider take effect at the next session with no
    platform change, which shortens the stale-access window auditors ask about (SOC 2 CC6.2/CC6.3,
    HIPAA minimum necessary).
  - One source of truth for organizational attributes.
- **Risks if not implemented:** continued role sprawl, inconsistent access between the identity
  provider and the lakehouse, and pressure to grant broad roles for convenience.
- **Change risk:** a mis-trusted tag source would let identities grant themselves access. The
  requirements below treat tag trust and fail-closed translation as part of the security floor.

## Infrastructure Requirements *(mandatory)*

### Functional Requirements

#### Mapping Definition

- **FR-001**: Each tenant definition MUST accept an optional set of attribute mappings, keyed by
  mapping name. An empty set (the default) MUST leave the tenant's access exactly as it is today.
  Mappings MUST be accepted the same way whether the tenant is applied with the platform or as a
  standalone tenant deployment.
- **FR-002**: Each attribute mapping MUST declare:
  - the **session tag key** it reads;
  - the **platform label** it drives;
  - a **value translation**: an explicit map from session tag values to one or more label values of
    that platform label. A tag value MAY translate to several label values (for example, one tag
    value standing for membership in two domains);
  - the **zones** it applies to (default: the tenant's zones);
  - the **eligible principals** whose sessions it applies to (FR-007);
  - the **evaluation method** (FR-011), defaulting to attribute-scoped identity;
  - the remaining access dimensions that the mapping does not drive (allowed sensitivity values,
    regulations, and domains), with the same meaning and defaults as a static reader persona.
- **FR-003**: A mapping MAY drive exactly one of these platform labels: **domain**,
  **sensitivity**, or **regulation**. A regulation mapping translates tag values into regulation
  names, and the identity can read data labeled "yes" for those regulations. Data zone and tenant
  isolation labels MUST NOT be drivable by a session tag; a mapping naming them MUST fail at plan
  time.
- **FR-004**: Mapping validation MUST fail at plan time, before any resource changes, when:
  - the session tag key is not a valid session tag key, or is reserved by the cloud provider;
  - a translated label value is not one of the platform's configured values for that label;
  - a translated sensitivity value is above the tenant's sensitivity ceiling, or a translated
    regulation is not one of the tenant's regulations;
  - a zone is not one of the tenant's zones;
  - two mappings in the same tenant drive the same platform label from different session tag keys
    for the same eligible identities (ambiguous derivation);
  - the mapping names a session tag key that the platform has reserved for its own use;
  - the driven label is data zone, a tenant isolation label, or anything other than domain,
    sensitivity, or regulation (FR-003);
  - no eligible principal is named, or an eligible principal is not in the deployment account
    (FR-007);
  - the evaluation method is not one of the two defined in FR-011.

#### Access Behavior

- **FR-005**: An identity eligible under a mapping (FR-007) MUST be able to read the tenant data in
  the mapping's zones whose labels match:
  - the label values translated from the identity's session tag value, for the driven label; AND
  - the mapping's static values for every other dimension.

  The read MUST honor column-level label restrictions exactly as a static reader persona would. The
  roll-up and inheritance rules of `001` (tables at least as restrictive as their most restrictive
  column; unlabeled data inherits the tenant's most restrictive labels) MUST apply unchanged.
- **FR-006**: Attribute-derived access MUST fail closed:
  - an identity whose session lacks the mapped tag gets no access through that mapping;
  - a tag value absent from the value translation gets no access through that mapping;
  - tag value matching MUST be exact and case-sensitive; no wildcard or prefix matching.
- **FR-007**: Eligibility. Each mapping MUST name one or more eligible principals (for example,
  a federated analyst role in the deployment account). Only sessions of those principals can gain
  access through the mapping. A session of any other principal MUST gain nothing from carrying
  the mapped tag, under either evaluation method (FR-011). A mapping with no eligible principals
  MUST fail at plan time.
- **FR-008**: Attribute-derived access MUST be read-only (describe and select on data, and the
  metadata visibility needed to discover it). Writing, altering, label association, and grant
  delegation MUST NOT be obtainable through a mapping.
- **FR-009**: Tenant isolation MUST hold: a mapping MUST only ever grant access to data carrying
  the declaring tenant's isolation label. No mapping, translation, or tag value can reach another
  tenant's data, query results, or keys.
- **FR-010**: Access derived from a session tag MUST change when the tag changes. An identity whose
  attribute is removed or changed at the identity source MUST lose the old access no later than the
  end of its current session, with no platform apply required.
- **FR-011**: Each mapping MUST select one of two evaluation methods. Both methods MUST give the
  same visible access for the same session, labels, and data, and both MUST meet FR-005 to FR-010:
  - **Attribute-scoped identity** (the default): the platform creates one read-only access
    identity per translated label value of the mapping. That identity receives the normal
    label-expression grants for its value. Only an eligible principal (FR-007) whose session
    carries a tag value translating to that label value may assume it. New and relabeled tables
    are covered automatically, with no added compute.
  - **Native attribute grant**: the platform grants read access on the tenant's named resources
    whose labels match each translated value, conditioned on the session tag and limited to the
    eligible principals. Because these grants cannot use label expressions, the platform MUST
    re-derive them when tables in the mapping's zones are created, dropped, or relabeled
    (see Performance). It MUST also give the parent-database visibility that native attribute grants
    do not imply. This method lets an identity keep its own role, with no assumption step.

  Changing a mapping's method MUST be a configuration-only change that removes the old method's
  grants and identities in the same apply.

#### Trust of Session Tags

- **FR-012**: Only session tags asserted by a trusted identity source MUST drive access. For every
  access identity the platform creates or configures for attribute-based access, the platform MUST:
  - allow mapped tag keys to be set only by the trusted identity sources the tenant declares (for
    example, the organization's federation provider);
  - deny any principal setting, overriding, or passing through a mapped tag key on its own session,
    including through role chaining.
- **FR-013**: For identities the platform does not create (for example, existing federated roles
  listed in a mapping), the platform MUST document the controls that operators must have in place to
  prevent self-tagging, and the access-verification harness MUST report whether a self-set mapped tag
  grants access (FR-017).
- **FR-014**: The authorized session tag values account setting from `003` MUST remain declared and
  reviewable. It MUST change only if the chosen evaluation method (FR-011) requires it, and any
  change MUST be explicit in configuration with a documented reason.

#### Audit and Observability

- **FR-015**: Every data access obtained through a mapping MUST be attributable in the existing
  tamper-resistant audit trail to the session identity, including the session tag values that were
  in effect.
- **FR-016**: The platform MUST expose, per tenant, the effective attribute mappings as an output
  (mapping names, session tag keys, driven labels, translated values, zones, eligible
  principals, evaluation method, and any attribute-scoped access identities) so access reviews can be performed without reading the configuration source.

#### Verification

- **FR-017**: The access-verification harness from `002` MUST gain cases, run on every sandbox
  run, that prove:
  - a session carrying a mapped tag value reads exactly the matching tenant data and no other;
  - a changed tag value switches access to the new value's data and removes the old;
  - a missing or unmapped tag value grants nothing;
  - a session with a mapped tag cannot read another tenant's data;
  - columns above the mapping's sensitivity limit stay hidden;
  - a self-set or role-chained mapped tag does not grant access;
  - write, alter, label, and grant operations are denied through attribute-derived access;
  - a session of a principal not named in the mapping gains nothing from carrying the mapped tag.

  Every case MUST run for both evaluation methods, plus one case proving that both methods give
  the same visible tables and columns for the same session and labels.

#### Lifecycle

- **FR-018**: Adding, changing, or removing a mapping MUST be a configuration-only change to the
  tenant entry. Removing a mapping MUST remove every grant and access identity derived from it in
  the same apply, without affecting other mappings, static personas, or other tenants.
- **FR-019**: The top-level `enabled` flag and the tenant's removal MUST remove everything derived
  from its mappings.

### Non-Functional Requirements

#### Performance

- Attribute-derived access MUST add no more than 2 seconds to query planning or session start
  compared with a static reader persona on the same data.
- For mappings using the native attribute grant method (FR-011), a newly created, dropped, or
  relabeled table MUST become reachable, or unreachable, through the mapping within 5 minutes.

#### Availability

- Attribute-based access MUST have no availability dependency beyond the identity source, the
  permission service, and the query service the platform already depends on. An outage of any
  platform-added re-derivation component MUST fail closed: no new access is granted, and access
  removal for relabeled tables MUST complete when the component recovers.

#### Security

- Fail-closed evaluation on missing, unmapped, or malformed tag values (FR-006).
- Tag values MUST NOT be trusted from any source not declared by the tenant (FR-012).
- Read-only access only (FR-008); tenant isolation never derived from tags (FR-009).
- All new access identities and policies follow the module's secure-construction rules: no wildcard
  principals, confused-deputy conditions on service trust, least privilege.
- Mappings MUST NOT weaken the column roll-up, inheritance, or designated-key rules of `001` and
  `003`.

#### Scalability

- At least 20 mappings per tenant, 100 translated values per mapping, and 50 tenants with mappings
  per deployment, without exceeding plan/apply limits of the deployment pipeline.
- Platform-created resources per mapping MUST grow at most linearly with the number of translated
  label values, never with the number of identities.

## Service Level Objectives (SLOs) *(mandatory)*

- **Correctness**: 100% of harness ABAC cases (FR-017) pass on every sandbox run before merge; any
  failure blocks the release.
- **Revocation latency**: access removed at the identity source is gone no later than the
  identity's session expiry; session duration for attribute-based access identities is at most 1
  hour in Enhanced environments and at most 12 hours in Baseline environments.
- **Re-derivation latency** (native attribute grant method only): 99% of table create or
  relabel events reflected in attribute-derived access within 5 minutes, measured from the catalog
  change event to the grant change.
- **Audit completeness**: 100% of attribute-derived data reads appear in the audit trail with the
  session identity, measured by the harness comparing executed reads against audit records.

## Cost Constraints *(mandatory)*

### Budget

- Incremental monthly cost of this feature MUST be under USD 5 per deployment at the scalability
  limits above, excluding query and storage costs that the same reads would incur under static
  personas.
- Mappings, grants, and access identities themselves MUST incur no direct charge.

### Cost Optimization

- No always-on compute. The re-derivation component for the native attribute grant method
  (FR-011) MUST be event-driven and pay-per-use, MUST exist only when at least one mapping uses
  that method, with its logs created explicitly with environment-appropriate retention.
- The cost estimate output MUST include any component this feature adds.

## Compliance Requirements *(include if applicable)*

### Regulatory Frameworks

SOC 2 (CC6.1–CC6.3 logical access, provisioning, and removal), HIPAA (minimum necessary, access
control, audit controls), PCI DSS (requirement 7 need-to-know, requirement 10 logging), and GDPR
(access limited to purpose). These frameworks are already in scope for the platform; this feature
adds no new framework.

### Data Requirements

- Session tag values recorded in the audit trail may contain organizational attributes (department,
  domain). They MUST be retained and protected with the same retention and encryption as the
  existing audit trail, and MUST stay in the deployment region.
- A regulated tenant MUST NOT be able to grant access to regulated data through a mapping whose
  regulations are not a subset of the tenant's designated regulations (FR-004).

## Success Criteria *(mandatory)*

### Code Validation

- [ ] A tenant with no mappings produces a plan identical to the current release.
- [ ] Every invalid mapping case in FR-004 fails at plan time with a message that names the tenant,
      mapping, and offending value.
- [ ] All module validation gates (format, validate, lint, static security analysis, unit tests) pass
      through the `make` targets.
- [ ] A mapping is accepted identically through the platform's tenant list and a standalone tenant
      deployment.

### Security Validation

- [ ] No HIGH or CRITICAL static analysis findings without documented suppression.
- [ ] A self-set or role-chained mapped tag grants no access (harness case).
- [ ] A session with a mapped tag cannot read any other tenant's data (harness case).
- [ ] A session of a principal not named in a mapping gains no access from carrying its tag
      (harness case).
- [ ] Attribute-derived sessions are denied every write, alter, label, and grant operation (harness
      case).
- [ ] Columns above the mapping's sensitivity limit and columns under undesignated regulations are
      hidden from attribute-derived sessions (harness case).

### Performance Validation

- [ ] Query planning time for an attribute-derived session is within 2 seconds of a static persona
      reading the same table, measured in the sandbox.
- [ ] For a native-attribute-grant mapping: a newly created and labeled table is reachable through its mapping
      within 5 minutes, and a table relabeled out of scope is unreachable within 5 minutes.

### Operational Validation

- [ ] Changing a test identity's tag value at the identity source switches its access at the next
      session without a platform apply (harness case).
- [ ] Both evaluation methods give identical visible tables and columns for the same session and
      labels, and switching a mapping's method in one apply leaves no grants from the old method.
- [ ] With no native-attribute-grant mapping, no re-derivation component exists.
- [ ] The effective-mappings output lists every mapping with its eligible identities and translated
      values.
- [ ] Audit records for attribute-derived reads include the session identity and tag values.
- [ ] Removing a mapping in one apply leaves no derived grant or access identity behind.
- [ ] README documents mapping configuration, the trusted-tag-source prerequisites (FR-013), and
      the session-tag example for domain membership.

## Assumptions *(include if making assumptions)*

- Session tags are single-valued strings, as supplied by the cloud provider's federation and
  role-assumption mechanisms. Membership in several domains is expressed through the value
  translation (one tag value → several label values) or through several tag keys, not through
  delimiter parsing of one value.
- Identities obtain session tags from an existing federation provider (SAML or OIDC) or a trusted
  role assumption. Configuring the identity provider to emit tags is the operator's responsibility.
- Workforce identity center users and groups resolved through the identity store are not eligible:
  the permission service does not support attribute grants for them. Identities federated through
  role assumption are eligible.
- Mappings apply to principals in the deployment's own account. Approved consumer accounts from
  `003` continue to use their own grants.
- Static reader personas keep working and MAY coexist with mappings for the same tenant; an
  identity's effective access is the union of its persona and mapping access.
- Data zone and tenant isolation labels are assigned by platform administrators only and are never
  derived from session tags, consistent with `001`.

## Out of Scope *(include if explicitly excluding items)*

- Configuring the identity provider, its attribute-to-tag claims, or organization-wide guardrails
  that restrict who may set session tags (documented as prerequisites only).
- Attribute-derived write, label-steward, or administrative access.
- Attribute-derived row filters (row filters remain documented named-resource exceptions).
- Cross-account attribute-based access for approved consumer accounts.
- Mapping session tags to tenant-owned labels (only platform-level labels).

## Dependencies *(include if external dependencies exist)*

- `001-governed-lakehouse`: tenant model, platform labels, reader personas, roll-up rules.
- `002-lf-access-verification`: access-verification harness, extended by FR-017.
- `003-harden-catalog-settings`: declared account settings (authorized session tag values) and
  optional identity center integration.
- An identity provider or trusted role-assumption path that sets session tags, available in the
  sandbox account for verification.

## Notes

- The domain example: an identity provider asserts `Department=Finance` on sign-in. A tenant
  mapping translates `Department` values `Finance → finance` and `FinOps → finance, operations` into
  the platform domain label. Finance analysts then read the tenant's consumption-zone tables labeled
  `domain = finance` up to the mapping's sensitivity limit, with no per-domain role.
- Feasibility note for planning: the permission service's native attribute grants do not support
  label-expression grants, grantable permissions, or identity-store users, and do not imply describe
  access on parent databases. FR-011 offers both bridges, chosen per mapping.
