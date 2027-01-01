package test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gruntwork-io/terratest/modules/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type invalidCase struct {
	name  string
	vars  map[string]interface{}
	error string
}

func override(tenant string, attrs map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"tenant_overrides": map[string]interface{}{tenant: attrs}}
}

func reader(attrs map[string]interface{}) map[string]interface{} {
	r := map[string]interface{}{"principal_arn": "arn:aws:iam::123456789012:role/test-reader"}
	for k, v := range attrs {
		r[k] = v
	}
	return map[string]interface{}{"readers": map[string]interface{}{"test": r}}
}

func merged(maps ...map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestInvalidInputsFailPlan(t *testing.T) {
	t.Parallel()

	tooManyRegulations := make([]string, 21)
	for i := range tooManyRegulations {
		tooManyRegulations[i] = fmt.Sprintf("reg%d", i)
	}
	// 24-character prefix, so <prefix>-consumption-<32-char tenant> exceeds 63 characters
	longPrefix := "abcdefghijklmnopqrstuvwx"

	cases := []invalidCase{
		{"invalid tenant name", map[string]interface{}{"extra_tenants": map[string]interface{}{
			"Sales_1": map[string]interface{}{"owner": "x@example.com", "sensitivity": "internal"}}},
			"Tenant names must match"},
		{"tenant zone not a platform zone", override("finance", map[string]interface{}{"zones": []string{"gold"}}),
			"must be a platform zone"},
		{"writer zone outside tenant zones", override("sales", map[string]interface{}{"zones": []string{"raw"}}),
			"writer, reader, and metadata persona zones must be among the tenant's zones"},
		{"metadata writer zone outside tenant zones", override("finance", map[string]interface{}{
			"zones":            []string{"curated"},
			"metadata_writers": map[string]interface{}{"m": map[string]interface{}{"principal_arn": "arn:aws:iam::123456789012:role/m", "zones": []string{"raw"}}}}),
			"metadata persona zones must be among the tenant's zones"},
		{"metadata reader not an IAM ARN", override("finance", map[string]interface{}{
			"metadata_readers": map[string]interface{}{"m": map[string]interface{}{"principal_arn": "m"}}}),
			"must be an IAM role or user ARN"},
		{"empty principal ARN", override("sales", map[string]interface{}{"stewards": []string{""}}),
			"must be an IAM role or user ARN"},
		{"reader above tenant ceiling", override("finance", reader(map[string]interface{}{
			"sensitivity_values": []string{"restricted"}})),
			"at or below the tenant ceiling"},
		{"sensitivity not configured", override("finance", map[string]interface{}{"sensitivity": "secret"}),
			"sensitivity must be one of"},
		{"regulation not configured", override("finance", map[string]interface{}{"regulations": []string{"sox"}}),
			"regulations must be platform regulation values"},
		{"hipaa without designation", map[string]interface{}{"claims_compliance_frameworks": []string{}},
			"require the matching compliance_frameworks designation"},
		{"reader regulation not on tenant", override("finance", reader(map[string]interface{}{
			"sensitivity_values": []string{"public"}, "regulations": []string{"gdpr"}})),
			"reader regulations must be a subset"},
		{"domain not configured", override("finance", map[string]interface{}{"domain": "marketing"}),
			"domain and reader domains must be platform domain values"},
		{"too many regulation values", map[string]interface{}{"governance_config": map[string]interface{}{
			"regulation_values": tooManyRegulations}},
			"at most 20 entries"},
		{"row filter with undeclared reader", override("sales", map[string]interface{}{"row_filters": map[string]interface{}{
			"x": map[string]interface{}{"reader": "nobody", "zone": "curated", "table": "t", "row_filter_expression": "1 = 1"}}}),
			"row filter's reader must be a declared reader"},
		{"row-filtered reader is also a writer", override("sales", map[string]interface{}{"readers": map[string]interface{}{
			"gdpranalyst": map[string]interface{}{"principal_arn": "arn:aws:iam::123456789012:role/sales-ingest",
				"sensitivity_values": []string{"public"}}}}),
			"must not also be a writer or steward"},
		{"platform cutoff too small", map[string]interface{}{"query_config": map[string]interface{}{
			"bytes_scanned_cutoff_per_query": 1000}},
			"must be at least 10485760"},
		{"tenant cutoff too small", override("finance", map[string]interface{}{"bytes_scanned_cutoff_per_query": 1000}),
			"bytes_scanned_cutoff_per_query must be at least 10485760"},
		{"unknown compliance framework", map[string]interface{}{"claims_compliance_frameworks": []string{"HIPAA", "ISO27001"}},
			"compliance_frameworks may contain only"},
		{"integration disabled without role", map[string]interface{}{"catalog_integration_config": map[string]interface{}{
			"enabled": false, "data_access_role_arn": ""}},
			"valid IAM role ARN when enabled is false"},
		{"zone with underscore", map[string]interface{}{"zones_config": map[string]interface{}{"zones": []string{"raw", "raw_v2"}}},
			"no underscores"},
		{"dedicated bucket name too long", merged(map[string]interface{}{"name_prefix": longPrefix},
			map[string]interface{}{"extra_tenants": map[string]interface{}{
				"abcdefghijklmnopqrstuvwxyz012345": map[string]interface{}{
					"owner": "x@example.com", "sensitivity": "internal", "compliance_frameworks": []string{"SOC2"}}}}),
			"must be at most 63 characters"},
		{"dedicated bucket collides with shared bucket", map[string]interface{}{
			"zones_config": map[string]interface{}{"zones": []string{"raw", "raw-xy"}},
			"extra_tenants": map[string]interface{}{
				"xy": map[string]interface{}{"owner": "x@example.com", "sensitivity": "internal", "zones": []string{"raw"}, "dedicated_storage": true}}},
			"must not equal a shared zone bucket name"},
		{"non-dedicated tenant above shared classification", map[string]interface{}{"governance_config": map[string]interface{}{
			"domain_values":                 []string{"general", "sales", "finance", "health", "operations"},
			"shared_storage_classification": "internal"}},
			"ranks above the shared storage classification"},
		{"unsupported storage class", map[string]interface{}{"storage_config": map[string]interface{}{"table_storage_class": "GLACIER"}},
			"must be STANDARD or INTELLIGENT_TIERING"},
		{"invalid read-only admin ARN", map[string]interface{}{"governance_config": map[string]interface{}{
			"read_only_admin_principal_arns": []string{"not-an-arn"}}},
			"Every read_only_admin_principal_arns entry must be an IAM role or user ARN"},
		{"principal both admin and read-only admin", map[string]interface{}{
			"admin_principal_arns": []string{"arn:aws:iam::123456789012:role/lakehouse-admin"},
			"governance_config": map[string]interface{}{
				"read_only_admin_principal_arns": []string{"arn:aws:iam::123456789012:role/lakehouse-admin"}}},
			"cannot be both a data-lake admin and a read-only admin"},
		// Spec 003: account settings, studio support, and sharing inputs
		{"cross-account version below 4", map[string]interface{}{"account_settings_config": map[string]interface{}{
			"cross_account_version": 3}},
			"cross_account_version must be 4 or 5"},
		{"external filtering without allow list", map[string]interface{}{"account_settings_config": map[string]interface{}{
			"data_lake": map[string]interface{}{"allow_external_data_filtering": true}}},
			"requires a non-empty external_data_filtering_allow_list"},
		{"identity center enabled without instance", map[string]interface{}{"account_settings_config": map[string]interface{}{
			"identity_center": map[string]interface{}{"enabled": true}}},
			"must be an IAM Identity Center instance ARN"},
		{"identity center malformed instance", map[string]interface{}{"account_settings_config": map[string]interface{}{
			"identity_center": map[string]interface{}{"enabled": true, "instance_arn": "arn:aws:sso:::instance/*"}}},
			"must be an IAM Identity Center instance ARN"},
		{"identity center instance while disabled", map[string]interface{}{"account_settings_config": map[string]interface{}{
			"identity_center": map[string]interface{}{"enabled": false, "instance_arn": "arn:aws:sso:::instance/ssoins-0123456789abcdef"}}},
			"must be an IAM Identity Center instance ARN"},
		{"question mark in key administrator", map[string]interface{}{"encryption_config": map[string]interface{}{
			"create_kms_key": true, "kms_key_id": "", "kms_key_deletion_window_days": 30,
			"key_administrator_arns": []string{"arn:aws:iam::123456789012:role/key-admin?"}}},
			"Every key_administrator_arns entry must be an IAM role or user ARN without wildcards"},
		{"wildcard connection writer", map[string]interface{}{"account_settings_config": map[string]interface{}{
			"catalog_encryption": map[string]interface{}{"connection_writer_arns": []string{"arn:aws:iam::123456789012:role/*"}}}},
			"connection_writer_arns entries must be IAM role or user ARNs without wildcards"},
		{"invalid key access mode", map[string]interface{}{"account_settings_config": map[string]interface{}{
			"catalog_encryption": map[string]interface{}{"key_access_mode": "shared"}}},
			"must be service_role or per_caller"},
		{"studio enabled without principals", map[string]interface{}{"studio_config": map[string]interface{}{"enabled": true}},
			"requires at least one integration_principal_arns entry"},
		{"studio disabled with principals", map[string]interface{}{"studio_config": map[string]interface{}{
			"enabled": false, "integration_principal_arns": []string{"arn:aws:iam::123456789012:role/studio"}}},
			"must be empty when studio support is disabled"},
		{"wildcard direct-access exemption", map[string]interface{}{"governance_config": map[string]interface{}{
			"domain_values":                       []string{"general", "sales", "finance", "health", "operations"},
			"direct_access_exempt_principal_arns": []string{"arn:aws:iam::123456789012:role/*"}}},
			"IAM role or user ARNs, without wildcards"},
		{"consumer account not 12 digits", map[string]interface{}{"sharing_config": map[string]interface{}{
			"consumer_accounts": map[string]interface{}{"12345": map[string]interface{}{"purpose": "x"}}}},
			"must be 12-digit AWS account IDs"},
		{"share account not 12 digits", override("finance", map[string]interface{}{"shares": map[string]interface{}{
			"p": map[string]interface{}{"account_id": "partner", "sensitivity_values": []string{"public"}}}}),
			"every share account_id must be a 12-digit AWS account ID"},
	}

	for _, c := range cases {
		c := c
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()
			vars := completeVars(generateTestNamePrefix("val"))
			for k, v := range c.vars {
				vars[k] = v
			}
			_, err := terraform.InitAndPlanE(t, exampleOptions(t, "complete", vars))
			require.Error(t, err, "plan must fail")
			assert.Contains(t, spaces.ReplaceAllString(err.Error(), " "), c.error)
		})
	}
}

// TestRegulatedDataInBaselineWarns checks FR-030: a designated tenant in a Baseline environment
// plans, with a warning naming the tenant.
func TestRegulatedDataInBaselineWarns(t *testing.T) {
	t.Parallel()
	vars := completeVars(generateTestNamePrefix("reg"))
	vars["environment_type"] = "Development"
	out, err := terraform.InitAndPlanE(t, exampleOptions(t, "complete", vars))
	require.NoError(t, err)
	assert.Contains(t, out, "regulated_data_in_baseline")
	assert.Contains(t, spaces.ReplaceAllString(out, " "), "Tenant claims is designated")
}

// TestCatalogResourcePolicyRejectsAllow checks spec 003 FR-006: caller statements must be Deny.
// The policy JSON goes through a var file, because -var values cannot carry JSON strings.
func TestCatalogResourcePolicyRejectsAllow(t *testing.T) {
	t.Parallel()
	jsonVars := map[string]interface{}{"account_settings_config": map[string]interface{}{
		"catalog_resource_policy": map[string]interface{}{"enabled": true, "deny_policy_jsons": []string{
			`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"glue:*","Resource":"*"}]}`}}}}
	_, err := terraform.InitAndPlanE(t, exampleOptionsJSONVars(t, "complete", completeVars(generateTestNamePrefix("rpa")), jsonVars))
	require.Error(t, err)
	assert.Contains(t, spaces.ReplaceAllString(err.Error(), " "), "statements all have Effect = Deny")
}

// abacBase is a valid finance-tenant mapping; each case below breaks one rule.
func abacBase(attrs map[string]interface{}) map[string]interface{} {
	m := map[string]interface{}{
		"session_tag_key":     "Dept",
		"label":               "domain",
		"values":              map[string]interface{}{"Fin": []string{"finance"}},
		"eligible_principals": []string{"arn:aws:iam::ACCOUNT_ID:role/finance-analyst"},
		"sensitivity_values":  []string{"public"},
	}
	for k, v := range attrs {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	return m
}

type abacCase struct {
	name     string
	example  string
	jsonVars map[string]interface{}
	want     []string // every fragment must appear: tenant, rule message, mapping key, offending value
}

func financeMappings(mappings map[string]interface{}) map[string]interface{} {
	return override("finance", map[string]interface{}{"attribute_mappings": mappings})
}

// TestAbacInvalidMappingsFailPlan checks every attribute-mapping rule (spec 004 T014 rules 1-16,
// T066, T067): the plan fails, naming the tenant, the mapping, and the offending value.
func TestAbacInvalidMappingsFailPlan(t *testing.T) {
	t.Parallel()

	tooMany := map[string]interface{}{}
	for i := 0; i < 21; i++ {
		tooMany[fmt.Sprintf("m%02d", i)] = abacBase(map[string]interface{}{
			"eligible_principals": []string{fmt.Sprintf("arn:aws:iam::ACCOUNT_ID:role/finance-analyst-%02d", i)},
		})
	}

	cases := []abacCase{
		{"1 session tag key characters", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"session_tag_key": "Dept#"})}),
			[]string{"Tenant finance:", "session_tag_key and require_session_tags keys must be 1-128 tag-key characters", "m (", "Dept#"}},
		{"2 reserved session tag prefix", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"session_tag_key": "aws:Dept"})}),
			[]string{"Tenant finance:", "must not start with aws: or lakehouse:", "m (", "aws:Dept"}},
		{"3 undrivable label", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"label": "zone"})}),
			[]string{"Tenant finance:", "data zone and tenant labels can never be driven", "m (zone)"}},
		{"4 empty values", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"values": map[string]interface{}{"Fin": []string{}}})}),
			[]string{"Tenant finance:", "attribute mapping values must be non-empty", "Offending: m"}},
		{"5 value outside vocabulary", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"values": map[string]interface{}{"Fin": []string{"marketing"}}})}),
			[]string{"Tenant finance:", "translated label values must be platform values", "m (marketing)"}},
		{"6 sensitivity above ceiling", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"label": "sensitivity", "values": map[string]interface{}{"Top": []string{"restricted"}}, "sensitivity_values": nil})}),
			[]string{"Tenant finance:", "translated sensitivity values must be at or below the tenant ceiling (confidential)", "Offending: m"}},
		{"7 regulation not on tenant", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"label": "regulation", "values": map[string]interface{}{"Priv": []string{"gdpr"}}})}),
			[]string{"Tenant finance:", "translated and static regulations must be among the tenant's regulations", "m (gdpr)"}},
		{"8 missing sensitivity_values", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"sensitivity_values": nil})}),
			[]string{"Tenant finance:", "sensitivity_values is required unless label = sensitivity", "Offending: m"}},
		{"9 domain outside vocabulary", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"label": "sensitivity", "values": map[string]interface{}{"L1": []string{"public"}}, "sensitivity_values": nil, "domains": []string{"marketing"}})}),
			[]string{"Tenant finance:", "attribute mapping domains must be platform domain values", "Offending: m"}},
		{"10 zone outside tenant", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"zones": []string{"gold"}})}),
			[]string{"Tenant finance:", "attribute mapping zones must be among the tenant's zones", "Offending: m"}},
		{"11 wildcard eligible principal", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"eligible_principals": []string{"arn:aws:iam::ACCOUNT_ID:role/*"}})}),
			[]string{"Tenant finance:", "eligible_principals must be non-empty IAM role or user ARNs without wildcards", "Offending: m"}},
		{"12 unknown method", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{"method": "lambda"})}),
			[]string{"Tenant finance:", "method must be attribute_role or native_grant", "m (lambda)"}},
		{"13 ambiguous derivation", "complete", financeMappings(map[string]interface{}{
			"m":  abacBase(nil),
			"m2": abacBase(map[string]interface{}{"session_tag_key": "Team"}),
		}), []string{"Tenant finance:", "ambiguous derivation", "m", "m2"}},
		// The standalone fixture's account owns the sales row-filter reader's placeholder ARN
		{"14 row-filtered reader is eligible", "standalone-tenant", map[string]interface{}{"tenant_overrides": map[string]interface{}{
			"attribute_mappings": map[string]interface{}{"m": abacBase(map[string]interface{}{
				"eligible_principals": []string{"arn:aws:iam::123456789012:role/sales-gdpr-analyst"}})}}},
			[]string{"Tenant sales:", "row-filtered reader's principal is also an attribute mapping eligible principal", "arn:aws:iam::123456789012:role/sales-gdpr-analyst"}},
		{"15 trusted tag source not a provider or role", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"trusted_tag_sources": []string{"arn:aws:iam::123456789012:user/idp"}})}),
			[]string{"Tenant finance:", "trusted_tag_sources entries must be IAM SAML provider, OIDC provider, or role ARNs", "Offending: m"}},
		{"quoted row-filter attribute", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"row_filter": map[string]interface{}{"expression": "employee_id = '${context.iam.EmployeeId}'", "columns": map[string]interface{}{"employee_id": "string"}}})}),
			[]string{"Tenant finance:", "without quotes", "Offending: m"}},
		// PR #15 review: a principal eligible only for an unfiltered native mapping still satisfies
		// the filtered mapping's grants, because the eligibility tag is per tenant
		{"row filter with an unfiltered native mapping in the same zone", "complete", financeMappings(map[string]interface{}{
			"rows": abacBase(map[string]interface{}{
				"row_filter": map[string]interface{}{"expression": "employee_id = ${context.iam.EmployeeId}", "columns": map[string]interface{}{"employee_id": "string"}}}),
			"plain": abacBase(map[string]interface{}{"session_tag_key": "Team", "eligible_principals": []string{"arn:aws:iam::ACCOUNT_ID:role/finance-bi"}}),
		}), []string{"Tenant finance:", "native eligibility is tenant-wide", "Row-filtered mappings: rows"}},
		{"16 too many mappings", "complete", financeMappings(tooMany),
			[]string{"Tenant finance:", "at most 20 attribute mappings per tenant", "found 21 mappings"}},
		// T066, T067: generated input
		{"generated name also configured", "complete", override("sales", map[string]interface{}{
			"attribute_mappings": map[string]interface{}{"privacy_regulation": abacBase(map[string]interface{}{
				"eligible_principals": []string{"arn:aws:iam::ACCOUNT_ID:role/sales-privacy-analyst"}, "values": map[string]interface{}{"S": []string{"sales"}}})}}),
			[]string{"Tenant sales:", "mapping names are defined both in tenant.attribute_mappings and in abac_attribute_mappings", "privacy_regulation"}},
		{"generated entry for unknown tenant", "complete", map[string]interface{}{"extra_abac_attribute_mappings": map[string]interface{}{
			"marketing": map[string]interface{}{"m": abacBase(nil)}}},
			[]string{"abac_attribute_mappings", "marketing"}},
		{"generated entry for another tenant (standalone)", "standalone-tenant", map[string]interface{}{"extra_abac_attribute_mappings": map[string]interface{}{
			"finance": map[string]interface{}{"m": abacBase(nil)}}},
			[]string{"Tenant sales:", "abac_attribute_mappings may contain only this tenant's entry", "finance"}},
		{"required key equals session key", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"require_session_tags": map[string]interface{}{"Dept": []string{"x"}}})}),
			[]string{"Tenant finance:", "require_session_tags keys must differ from session_tag_key", "Offending: m"}},
		{"empty required values", "complete", financeMappings(map[string]interface{}{"m": abacBase(map[string]interface{}{
			"require_session_tags": map[string]interface{}{"Employment": []string{}}})}),
			[]string{"Tenant finance:", "list at least one non-empty value", "Offending: m"}},
	}

	for _, c := range cases {
		c := c
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()
			var vars map[string]interface{}
			if c.example == "complete" {
				vars = completeVars(generateTestNamePrefix("val"))
			} else {
				vars = standaloneVars()
			}
			_, err := terraform.InitAndPlanE(t, exampleOptionsJSONVars(t, c.example, vars, c.jsonVars))
			require.Error(t, err, "plan must fail")
			msg := spaces.ReplaceAllString(err.Error(), " ")
			for _, w := range c.want {
				assert.Contains(t, msg, w)
			}
		})
	}
}
