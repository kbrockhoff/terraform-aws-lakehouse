# ABAC Eligible Check Submodule

Internal submodule. The tenant module calls it once per eligible **role** of its attribute mappings
(users are skipped). It holds one `check` block with a scoped `aws_iam_role` data source, because a
`check` block allows only one, and it creates no resources.

It warns, and never fails the plan, when:

- the role's mappings declare no `trusted_tag_sources`;
- the role's trust policy allows `sts:TagSession` to a principal outside those sources;
- a `native_grant` eligible role lacks the IAM tag `lakehouse:abac-eligible:<tenant> = true`.

A missing or unreadable role is also a warning (scoped data source). The fix in each case is the
tenant's `abac_trust_statements` and `abac_eligibility_tag` outputs.


<!-- BEGIN_TF_DOCS -->
## Requirements

| Name | Version |
| ---- | ------- |
| <a name="requirement_terraform"></a> [terraform](#requirement\_terraform) | >= 1.11 |
| <a name="requirement_aws"></a> [aws](#requirement\_aws) | >= 6.59.0 |

## Providers

No providers.

## Modules

No modules.

## Resources

No resources.

## Inputs

| Name | Description | Type | Default | Required |
| ---- | ----------- | ---- | ------- | :------: |
| <a name="input_mappings"></a> [mappings](#input\_mappings) | Mappings the role is eligible for. | `list(string)` | n/a | yes |
| <a name="input_role_arn"></a> [role\_arn](#input\_role\_arn) | ARN of the eligible role, for the warning messages. | `string` | n/a | yes |
| <a name="input_role_name"></a> [role\_name](#input\_role\_name) | Name of the eligible role (the last segment of its ARN). | `string` | n/a | yes |
| <a name="input_tenant"></a> [tenant](#input\_tenant) | Tenant name, for the warning messages. | `string` | n/a | yes |
| <a name="input_trusted_tag_sources"></a> [trusted\_tag\_sources](#input\_trusted\_tag\_sources) | Union of those mappings' trusted\_tag\_sources. | `list(string)` | n/a | yes |
| <a name="input_eligibility_tag"></a> [eligibility\_tag](#input\_eligibility\_tag) | The IAM tag a native\_grant eligible role must carry ({ key, value }), or null when none of its mappings is native\_grant. | `object({ key = string, value = string })` | `null` | no |

## Outputs

No outputs.
<!-- END_TF_DOCS -->