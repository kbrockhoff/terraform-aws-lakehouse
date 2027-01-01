# ABAC Trust Policy Submodule

Internal submodule. Renders the trust policy of an attribute role (spec 004, `attribute_role` method) and creates
no resources:

- **AllowEligibleWithMappedTag**: `sts:AssumeRole` and `sts:SetSourceIdentity` for the eligible principals when the
  session's mapped tag is one of the values that translate to this role's label value, and every required tag
  matches. `sts:SetSourceIdentity` lets a source identity set at federation survive role chaining (FR-015).
- **DenyMappedSessionTags**: no eligible session may set, override, or pass through (transitive tags) any mapped,
  required, or row-filter key of the tenant.
- **DenyWithoutMappedTag** and one **DenyWithoutRequiredTag** per required key: `sts:AssumeRole` is denied when the
  key is absent, as defense in depth.

It is a separate module so that `modules/tenant` and the verification fixture (`verify/fixture`) render the trust
from one definition: the harness tests the shipped document, not a copy (FR-017). The `length` output feeds the
tenant's trust-size precondition (`abac_config.trust_policy_max_chars`).

<!-- BEGIN_TF_DOCS -->
## Requirements

| Name | Version |
| ---- | ------- |
| <a name="requirement_terraform"></a> [terraform](#requirement\_terraform) | >= 1.11 |
| <a name="requirement_aws"></a> [aws](#requirement\_aws) | >= 6.59.0 |

## Providers

| Name | Version |
| ---- | ------- |
| <a name="provider_aws"></a> [aws](#provider\_aws) | >= 6.59.0 |

## Modules

No modules.

## Resources

| Name | Type |
| ---- | ---- |

## Inputs

| Name | Description | Type | Default | Required |
| ---- | ----------- | ---- | ------- | :------: |
| <a name="input_eligible_principals"></a> [eligible\_principals](#input\_eligible\_principals) | IAM role or user ARNs allowed to assume the attribute role. | `list(string)` | n/a | yes |
| <a name="input_mapped_tag_keys"></a> [mapped\_tag\_keys](#input\_mapped\_tag\_keys) | Every session tag key the tenant's mappings read (mapped, required, and row-filter keys). No eligible session may set or pass them through to this role. | `list(string)` | n/a | yes |
| <a name="input_tag_key"></a> [tag\_key](#input\_tag\_key) | The mapped session tag key whose value selects this attribute role. | `string` | n/a | yes |
| <a name="input_tag_values"></a> [tag\_values](#input\_tag\_values) | The session tag values whose translation includes this role's label value. | `list(string)` | n/a | yes |
| <a name="input_federated_providers"></a> [federated\_providers](#input\_federated\_providers) | IAM SAML or OIDC provider ARNs the eligible session must come from (aws:FederatedProvider, plan D1). Empty disables the condition; the sandbox could not confirm the key, so the tenant module passes []. | `list(string)` | `[]` | no |
| <a name="input_required_tags"></a> [required\_tags](#input\_required\_tags) | Further session tag keys and their allowed values, all required (ANDed) on the assuming session (spec 004 D4). | `map(list(string))` | `{}` | no |

## Outputs

| Name | Description |
| ---- | ----------- |
| <a name="output_json"></a> [json](#output\_json) | The rendered trust policy document. |
| <a name="output_length"></a> [length](#output\_length) | Length of the rendered trust policy in characters, compared with the IAM trust policy quota. |
<!-- END_TF_DOCS -->
