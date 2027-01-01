package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gruntwork-io/terratest/modules/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// actions returns every action a rendered policy document allows.
func actions(t *testing.T, plan *terraform.PlanStruct, output string) map[string]bool {
	t.Helper()
	return statementActions(t, plan, output, "Allow")
}

// statementActions returns every action in the rendered policy's statements with the given effect.
func statementActions(t *testing.T, plan *terraform.PlanStruct, output, effect string) map[string]bool {
	t.Helper()
	doc, ok := outputAfter(plan, output).(string)
	require.True(t, ok, "%s must be known at plan time", output)
	var policy struct {
		Statement []struct {
			Effect string      `json:"Effect"`
			Action interface{} `json:"Action"`
		} `json:"Statement"`
	}
	require.NoError(t, json.Unmarshal([]byte(doc), &policy))
	out := map[string]bool{}
	for _, s := range policy.Statement {
		if s.Effect != effect {
			continue
		}
		switch a := s.Action.(type) {
		case string:
			out[a] = true
		case []interface{}:
			for _, x := range a {
				out[x.(string)] = true
			}
		}
	}
	return out
}

// createActions maps each resource type in the complete example to the action that creates it.
var createActions = map[string]string{
	"aws_s3tables_table_bucket":                          "s3tables:CreateTableBucket",
	"aws_s3tables_table_bucket_policy":                   "s3tables:PutTableBucketPolicy",
	"aws_s3tables_namespace":                             "s3tables:CreateNamespace",
	"aws_lakeformation_lf_tag":                           "lakeformation:CreateLFTag",
	"aws_lakeformation_resource_lf_tags":                 "lakeformation:AddLFTagsToResource",
	"aws_lakeformation_resource_lf_tag":                  "lakeformation:AddLFTagsToResource",
	"aws_lakeformation_permissions":                      "lakeformation:GrantPermissions",
	"aws_lakeformation_data_cells_filter":                "lakeformation:CreateDataCellsFilter",
	"aws_lakeformation_resource":                         "lakeformation:RegisterResource",
	"aws_lakeformation_data_lake_settings":               "lakeformation:PutDataLakeSettings",
	"aws_athena_workgroup":                               "athena:CreateWorkGroup",
	"aws_s3_bucket":                                      "s3:CreateBucket",
	"aws_s3_bucket_policy":                               "s3:PutBucketPolicy",
	"aws_s3_bucket_public_access_block":                  "s3:PutBucketPublicAccessBlock",
	"aws_s3_bucket_ownership_controls":                   "s3:PutBucketOwnershipControls",
	"aws_s3_bucket_server_side_encryption_configuration": "s3:PutEncryptionConfiguration",
	"aws_s3_bucket_lifecycle_configuration":              "s3:PutLifecycleConfiguration",
	"aws_kms_key":                                        "kms:CreateKey",
	"aws_kms_alias":                                      "kms:CreateAlias",
	"aws_cloudwatch_metric_alarm":                        "cloudwatch:PutMetricAlarm",
	"aws_sns_topic":                                      "sns:CreateTopic",
	"aws_iam_role":                                       "iam:CreateRole",
	"aws_iam_role_policy":                                "iam:PutRolePolicy",
	"aws_glue_data_catalog_encryption_settings":          "glue:PutDataCatalogEncryptionSettings",
	"aws_glue_resource_policy":                           "glue:PutResourcePolicy",
	"terraform_data":                                     "",
	"time_sleep":                                         "",
	// Spec 004: the ABAC reconciler
	"aws_lambda_function":                     "lambda:CreateFunction",
	"aws_lambda_function_event_invoke_config": "lambda:PutFunctionEventInvokeConfig",
	"aws_lambda_permission":                   "lambda:AddPermission",
	"aws_lambda_invocation":                   "lambda:InvokeFunction",
	"aws_cloudwatch_event_rule":               "events:PutRule",
	"aws_cloudwatch_event_target":             "events:PutTargets",
	"aws_cloudwatch_log_group":                "logs:CreateLogGroup",
	"aws_sqs_queue":                           "sqs:CreateQueue",
	"aws_sqs_queue_policy":                    "sqs:SetQueueAttributes",
}

// abacIAMActions are the IAM actions the AbacRoles statement grants; with abac_enabled they are
// the only IAM actions a tenant pipeline gets besides iam:GetRole (spec 004 T038).
var abacIAMActions = map[string]bool{
	"iam:CreateRole": true, "iam:DeleteRole": true, "iam:GetRole": true, "iam:UpdateRole": true,
	"iam:UpdateAssumeRolePolicy": true, "iam:TagRole": true, "iam:UntagRole": true, "iam:PutRolePolicy": true,
	"iam:GetRolePolicy": true, "iam:DeleteRolePolicy": true, "iam:ListRolePolicies": true,
	"iam:ListAttachedRolePolicies": true, "iam:ListInstanceProfilesForRole": true,
	"iam:PutRolePermissionsBoundary": true, "iam:DeleteRolePermissionsBoundary": true, "iam:PassRole": true,
}

// policyStatements returns the rendered policy's statements.
func policyStatements(t *testing.T, plan *terraform.PlanStruct, output string) []map[string]interface{} {
	t.Helper()
	doc, ok := outputAfter(plan, output).(string)
	require.True(t, ok, "%s must be known at plan time", output)
	var policy struct {
		Statement []map[string]interface{} `json:"Statement"`
	}
	require.NoError(t, json.Unmarshal([]byte(doc), &policy))
	return policy.Statement
}

func TestDeployerPolicies(t *testing.T) {
	t.Parallel()

	withPricing := planExample(t, "deployer", map[string]interface{}{})
	noPricing := planExample(t, "deployer", map[string]interface{}{"cost_estimation_enabled": false})
	complete := planExample(t, "complete", completeVars(generateTestNamePrefix("dep")))

	platform := actions(t, withPricing, "platform_policy_json")
	tenant := actions(t, withPricing, "tenant_policy_json")

	for _, scope := range []map[string]bool{platform, tenant} {
		for a := range scope {
			assert.NotContains(t, a, "*", "wildcard action %s", a)
		}
		assert.True(t, scope["s3tables:PutTableBucketStorageClass"])
		assert.True(t, scope["s3tables:GetTableBucketStorageClass"])
		assert.True(t, scope["pricing:GetProducts"])
	}

	for _, a := range []string{"glue:CreateCatalog", "lakeformation:PutDataLakeSettings", "lakeformation:RegisterResource"} {
		assert.False(t, tenant[a], "tenant scope must not include %s", a)
	}
	// iam:GetRole is the one IAM action both scopes need: aws_iam_session_context calls it to
	// resolve the deploying role (plan.md, Complexity Tracking). Without abac_enabled a tenant
	// pipeline manages no IAM; with it, only the attribute and reconciler roles (spec 004).
	noABAC := planExample(t, "deployer", map[string]interface{}{"abac_enabled": false})
	for a := range actions(t, noABAC, "tenant_policy_json") {
		if strings.HasPrefix(a, "iam:") {
			assert.Equal(t, "iam:GetRole", a, "tenant scope without abac_enabled must not manage IAM")
		}
	}
	for a := range tenant {
		if strings.HasPrefix(a, "iam:") {
			assert.True(t, abacIAMActions[a], "tenant scope IAM action %s is not an AbacRoles action", a)
		}
	}
	for _, output := range []string{"platform_policy_json", "tenant_policy_json"} {
		abacSids := 0
		for _, st := range policyStatements(t, withPricing, output) {
			sid, _ := st["Sid"].(string)
			if !strings.HasPrefix(sid, "Abac") {
				continue
			}
			abacSids++
			resources := strs(st["Resource"])
			if r, ok := st["Resource"].(string); ok {
				resources = []string{r}
			}
			for _, r := range resources {
				if r == "*" {
					assert.Equal(t, "AbacDescribeLogGroups", sid, "%s: only the documented ABAC statement may use Resource *", output)
				} else {
					assert.Regexp(t, `(lakehouse/abac/|-abac-|abac-reconciler)`, r, "%s %s: scoped to ABAC names", output, sid)
				}
			}
			if sid == "AbacPassReconcilerRole" {
				ops, _ := st["Condition"].(map[string]interface{})
				eq, _ := ops["StringEquals"].(map[string]interface{})
				assert.Equal(t, "lambda.amazonaws.com", eq["iam:PassedToService"], output)
			}
		}
		assert.Equal(t, 7, abacSids, "%s: AbacRoles, AbacPassReconcilerRole, AbacReconcilerLambda, AbacEvents, AbacQueue, AbacLogs, AbacDescribeLogGroups", output)
		noABACStatements := policyStatements(t, noABAC, output)
		for _, st := range noABACStatements {
			sid, _ := st["Sid"].(string)
			assert.False(t, strings.HasPrefix(sid, "Abac"), "%s without abac_enabled has %s", output, sid)
		}
	}

	// The shared s3tablescatalog is created only when missing and never changed or deleted (FR-030)
	for _, a := range []string{"glue:DeleteCatalog", "glue:UpdateCatalog"} {
		assert.False(t, platform[a], "platform scope must not allow %s", a)
	}
	assert.True(t, statementActions(t, withPricing, "platform_policy_json", "Deny")["glue:DeleteCatalog"], "platform scope denies deleting s3tablescatalog")
	for _, a := range []string{"glue:CreateCatalog", "glue:GetCatalog", "glue:TagResource", "sts:GetCallerIdentity"} {
		assert.True(t, platform[a], "platform scope needs %s for the s3tablescatalog check-and-create", a)
	}

	for addr, rc := range managedChanges(complete) {
		action, known := createActions[rc.Type]
		if assert.True(t, known, "no create action mapped for %s (%s)", rc.Type, addr) && action != "" {
			assert.True(t, platform[action], "platform scope lacks %s for %s", action, rc.Type)
		}
	}

	assert.False(t, actions(t, noPricing, "platform_policy_json")["pricing:GetProducts"])
	assert.False(t, actions(t, noPricing, "tenant_policy_json")["pricing:GetProducts"])
}

// TestDeployerIdentityCenterPermissions checks FR-032: the Identity Center integration actions
// are granted to the platform deployer only when requested, never to a tenant pipeline.
func TestDeployerIdentityCenterPermissions(t *testing.T) {
	t.Parallel()
	icActions := []string{
		"lakeformation:CreateLakeFormationIdentityCenterConfiguration",
		"lakeformation:DeleteLakeFormationIdentityCenterConfiguration",
		"sso:CreateApplication",
		"sso:DeleteApplication",
		"sso:PutApplicationAuthenticationMethod",
	}

	off := planExample(t, "deployer", map[string]interface{}{})
	const instance = "arn:aws:sso:::instance/ssoins-7223dc852c4ffcf3"
	on := planExample(t, "deployer", map[string]interface{}{"identity_center_instance_arn": instance})
	for _, a := range icActions {
		assert.False(t, actions(t, off, "platform_policy_json")[a], "%s without identity_center_instance_arn", a)
		assert.True(t, actions(t, on, "platform_policy_json")[a], "platform scope needs %s", a)
		assert.False(t, actions(t, on, "tenant_policy_json")[a], "tenant scope must not include %s", a)
	}
	// Scoped to the instance, its applications in any owner account, and the Lake Formation provider
	policy, _ := outputAfter(on, "platform_policy_json").(string)
	assert.Contains(t, policy, `"`+instance+`"`)
	assert.Contains(t, policy, "arn:aws:sso::*:application/ssoins-7223dc852c4ffcf3/*")
	assert.Contains(t, policy, "arn:aws:sso::aws:applicationProvider/lakeformation")
	assert.NotContains(t, policy, "arn:aws:sso:::instance/*")

	// IAM counts managed policy size without whitespace
	for _, name := range []string{"basic", "lakehouse"} {
		policy, _ := after(managedChanges(on)["module.platform.aws_iam_policy."+name+"[0]"])["policy"].(string)
		require.NotEmpty(t, policy, name)
		assert.Less(t, len(strings.Join(strings.Fields(policy), "")), 6144, "%s policy exceeds the managed policy size quota", name)
	}
}
