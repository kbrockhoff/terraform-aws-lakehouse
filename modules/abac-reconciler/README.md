# ABAC Reconciler Submodule

Internal submodule. One per tenant that has a `native_grant` attribute mapping (spec 004). A Python
3.13 Lambda function keeps Lake Formation grants that carry an ABAC condition in step with the
tenant's mappings and the LF-tags on its tables and columns.

Each run:

1. Reads `desired.json`, rendered from the tenant's mappings into the package. A malformed file fails
   closed: no grant or revoke call is made.
2. Lists the tables in every tenant zone and reads their effective LF-tags (database, then table,
   then column).
3. Computes one `SELECT` grant per table and visible column set to `<account>:IAMPrincipals`, and a
   conditioned database `DESCRIBE` in each mapping zone. Each condition starts with the tenant's
   eligibility tag `lakehouse:abac-eligible:<tenant>`, requires the mapped tag values and every
   `require_session_tags` key, and ends with the ownership marker
   `"lakehouse-abac:<tenant>" == "lakehouse-abac:<tenant>"`. No table `DESCRIBE` is granted
   (sandbox S3).
4. Lists the marked grants on the tenant's databases and tables, revokes the ones no longer
   wanted, then grants the missing ones. Grants without the marker are never touched. No grant is
   grantable.
5. Ensures one RLS policy per mapping with a `row_filter`, attached through an LF-tag expression to
   each eligible principal and never as a default policy.

Triggers: an apply that changes the package or the scope grants (`aws_lambda_invocation`), the
tenant's catalog and LF-tag changes through CloudTrail (`aws.glue`, `aws.lakeformation`,
`aws.s3tables`), and a safety-net schedule. On destroy, the invocation runs once more with
`tf.action = "delete"` and revokes every marked grant and RLS policy of the tenant.

The tenant module gives the role a bounded grantable scope: read access with grant option to the
tenant's resources only. The root adds the role to Lake Formation read-only admins, because a
non-admin grantor sees no table grants in `ListPermissions` (sandbox S6). Where this deployment does
not own the account settings, the settings owner must add the role ARN (`role_arn` output) to
`read_only_admin_principal_arns`.

Every run is idempotent: it recomputes the wanted grants from the catalog and compares them with the
marked grants that exist, so a repeated or overlapping trigger changes nothing. Reserved concurrency
of 1 keeps two runs from racing; asynchronous events retry twice, then go to the dead-letter queue.

## Fail-closed behavior

- A missing or malformed `desired.json` stops the run before any Lake Formation call and emits
  `ReconcileErrors`.
- An error during a run emits `ReconcileErrors` and raises. Grants already revoked stay revoked;
  grants not yet made are not made. The next trigger, at latest the schedule, finishes the work.
- While the function is down, no new access is granted. Tables relabeled during the outage keep
  their old grants until the function recovers and the next run revokes them; the staleness alarm
  reports an outage longer than 30 minutes.

## Destroy-time revoke

Destroying the tenant, or removing its last `native_grant` mapping, runs the function with
`tf.action = "delete"`, which revokes every grant and RLS policy carrying the tenant's marker before
Terraform removes the function and its grantable scope. If that invocation fails, the destroy stops
with the function still in place. To recover:

1. Read the error in `/aws/lambda/<name>` (`<name>` is `<prefix>-<tenant>-abac-reconciler`).
2. Fix the cause, usually a missing Lake Formation permission or read-only-admin entry for the role.
3. Revoke by hand, then rerun the destroy:

   ```bash
   aws lambda invoke --function-name <name> --cli-binary-format raw-in-base64-out \
     --payload '{"action":"revoke_all"}' /dev/stdout
   ```

4. If the function is already gone, list the leftover grants to `<account>:IAMPrincipals` on the
   tenant's databases and tables whose condition ends with
   `"lakehouse-abac:<tenant>" == "lakehouse-abac:<tenant>"`, and revoke them with
   `aws lakeformation revoke-permissions`, passing the same condition. Delete the tenant's RLS
   policies (`<prefix>-<tenant>-abac-<mapping>`) after detaching them.

## Alarms and dead-letter runbook

| Alarm | Meaning | Action |
|---|---|---|
| `<name>-errors` | The function raised | Read the log group; fix the cause; the schedule retries |
| `<name>-dlq` | An event failed three times | Read the log for the failed event's request ID, fix the cause, run one reconcile (below), then purge the queue: every run recomputes the whole tenant, so replaying individual events is unnecessary |
| `<name>-stale` | No successful run in 30 minutes | Check the schedule rule `<name>-schedule` is enabled and the function is not throttled; run one reconcile |

Run one reconcile by hand:

```bash
aws lambda invoke --function-name <name> --cli-binary-format raw-in-base64-out \
  --payload '{}' /dev/stdout
```

Alarms: function errors, messages in the dead-letter queue, and no `ReconcileSuccess` metric in
30 minutes.

Tests: `make test-abac-reconciler` (offline, standard library only) and `make lint-reconciler`
(bandit).

<!-- BEGIN_TF_DOCS -->
## Requirements

| Name | Version |
| ---- | ------- |
| <a name="requirement_terraform"></a> [terraform](#requirement\_terraform) | >= 1.11 |
| <a name="requirement_archive"></a> [archive](#requirement\_archive) | >= 2.7 |
| <a name="requirement_aws"></a> [aws](#requirement\_aws) | >= 6.59.0 |

## Providers

| Name | Version |
| ---- | ------- |
| <a name="provider_archive"></a> [archive](#provider\_archive) | >= 2.7 |
| <a name="provider_aws"></a> [aws](#provider\_aws) | >= 6.59.0 |

## Modules

No modules.

## Resources

| Name | Type |
| ---- | ---- |
| [aws_cloudwatch_event_rule.catalog_changes](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_event_rule) | resource |
| [aws_cloudwatch_event_rule.schedule](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_event_rule) | resource |
| [aws_cloudwatch_event_target.catalog_changes](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_event_target) | resource |
| [aws_cloudwatch_event_target.schedule](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_event_target) | resource |
| [aws_cloudwatch_log_group.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_log_group) | resource |
| [aws_cloudwatch_metric_alarm.dlq](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_metric_alarm) | resource |
| [aws_cloudwatch_metric_alarm.errors](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_metric_alarm) | resource |
| [aws_cloudwatch_metric_alarm.stale](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/cloudwatch_metric_alarm) | resource |
| [aws_iam_role.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/iam_role) | resource |
| [aws_iam_role_policy.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/iam_role_policy) | resource |
| [aws_lambda_function.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lambda_function) | resource |
| [aws_lambda_function_event_invoke_config.this](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lambda_function_event_invoke_config) | resource |
| [aws_lambda_invocation.reconcile](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lambda_invocation) | resource |
| [aws_lambda_permission.catalog_changes](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lambda_permission) | resource |
| [aws_lambda_permission.schedule](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/lambda_permission) | resource |
| [aws_sqs_queue.dlq](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/sqs_queue) | resource |
| [aws_sqs_queue_policy.dlq](https://registry.terraform.io/providers/hashicorp/aws/latest/docs/resources/sqs_queue_policy) | resource |

## Inputs

| Name | Description | Type | Default | Required |
| ---- | ----------- | ---- | ------- | :------: |
| <a name="input_account_id"></a> [account\_id](#input\_account\_id) | Deployment account ID. | `string` | n/a | yes |
| <a name="input_alarms_enabled"></a> [alarms\_enabled](#input\_alarms\_enabled) | Create the error, dead-letter, and staleness alarms. | `bool` | n/a | yes |
| <a name="input_database_name"></a> [database\_name](#input\_database\_name) | The tenant's database (namespace) name in each zone catalog. | `string` | n/a | yes |
| <a name="input_desired_state"></a> [desired\_state](#input\_desired\_state) | The tenant's desired state, rendered to desired.json in the function package (spec 004 T024). | `any` | n/a | yes |
| <a name="input_kms_key_arn"></a> [kms\_key\_arn](#input\_kms\_key\_arn) | Platform KMS key for the log group and the dead-letter queue. | `string` | n/a | yes |
| <a name="input_log_retention_days"></a> [log\_retention\_days](#input\_log\_retention\_days) | Reconciler log retention in days. | `number` | n/a | yes |
| <a name="input_name"></a> [name](#input\_name) | Function, role, and log group name: <prefix>-<tenant>-abac-reconciler. | `string` | n/a | yes |
| <a name="input_partition"></a> [partition](#input\_partition) | AWS partition. | `string` | n/a | yes |
| <a name="input_region"></a> [region](#input\_region) | AWS Region. | `string` | n/a | yes |
| <a name="input_schedule_expression"></a> [schedule\_expression](#input\_schedule\_expression) | Safety-net reconcile schedule (EventBridge rate or cron expression). | `string` | n/a | yes |
| <a name="input_tenant"></a> [tenant](#input\_tenant) | Tenant name. | `string` | n/a | yes |
| <a name="input_zone_catalog_ids"></a> [zone\_catalog\_ids](#input\_zone\_catalog\_ids) | Bucket catalog ID per tenant zone (<account>:s3tablescatalog/<bucket>). | `map(string)` | n/a | yes |
| <a name="input_alarm_sns_topic_arn"></a> [alarm\_sns\_topic\_arn](#input\_alarm\_sns\_topic\_arn) | SNS topic for alarm actions. | `string` | `""` | no |
| <a name="input_grants_ready"></a> [grants\_ready](#input\_grants\_ready) | IDs of the reconciler's Lake Formation scope grants. Included in the invocation input, so the reconcile runs after them and the destroy-time revoke\_all runs before they are removed. | `list(string)` | `[]` | no |
| <a name="input_permissions_boundary_arn"></a> [permissions\_boundary\_arn](#input\_permissions\_boundary\_arn) | Permissions boundary for the execution role; empty for none. | `string` | `""` | no |
| <a name="input_role_name"></a> [role\_name](#input\_role\_name) | Existing execution role to use, created by the caller with this module's trust (role\_trust\_json output pattern); empty creates the role here. The platform root creates it, because it must be a read-only admin before the tenant applies (sandbox run 6cc59a). | `string` | `""` | no |
| <a name="input_tags"></a> [tags](#input\_tags) | Tags for every resource. | `map(string)` | `{}` | no |

## Outputs

| Name | Description |
| ---- | ----------- |
| <a name="output_dlq_arn"></a> [dlq\_arn](#output\_dlq\_arn) | Reconciler dead-letter queue ARN. |
| <a name="output_function_arn"></a> [function\_arn](#output\_function\_arn) | Reconciler function ARN. |
| <a name="output_log_group_name"></a> [log\_group\_name](#output\_log\_group\_name) | Reconciler log group. |
| <a name="output_role_arn"></a> [role\_arn](#output\_role\_arn) | Reconciler execution role ARN. Add it to governance\_config.read\_only\_admin\_principal\_arns so the reconciler can list its own grants (sandbox S6). |
| <a name="output_trust_policy_json"></a> [trust\_policy\_json](#output\_trust\_policy\_json) | Trust policy of the execution role, for a caller that creates the role itself (role\_name). |
<!-- END_TF_DOCS -->