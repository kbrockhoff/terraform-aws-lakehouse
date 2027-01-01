package test

// Plan-only contract tests for attribute-based access from identity session tags (spec 004).
// The complete and standalone examples define, on the sales tenant:
//   - department_domain (attribute_role): Department Finance -> [finance], FinOps -> [finance, operations];
//   - clearance_sensitivity (native_grant): Clearance L1..L3 -> sensitivity;
//   - privacy_regulation (native_grant, generated in tenants/sales.abac.auto.tfvars.json).

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/gruntwork-io/terratest/modules/terraform"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const salesPrefix = `module.main.module.tenant["sales"].`

var accountID = regexp.MustCompile(`[0-9]{12}`)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

func deptDomainMapping() map[string]interface{} {
	return map[string]interface{}{
		"session_tag_key":     "Department",
		"label":               "domain",
		"values":              map[string]interface{}{"Finance": []string{"finance"}, "FinOps": []string{"finance", "operations"}},
		"zones":               []string{"consumption"},
		"method":              "attribute_role",
		"eligible_principals": []string{"arn:aws:iam::ACCOUNT_ID:role/sales-analyst"},
		"sensitivity_values":  []string{"public", "internal"},
		"trusted_tag_sources": []string{"arn:aws:iam::ACCOUNT_ID:saml-provider/corporate-idp"},
	}
}

func clearanceMapping(zones ...string) map[string]interface{} {
	m := map[string]interface{}{
		"session_tag_key":     "Clearance",
		"label":               "sensitivity",
		"values":              map[string]interface{}{"L1": []string{"public"}, "L2": []string{"public", "internal"}, "L3": []string{"public", "internal", "confidential"}},
		"eligible_principals": []string{"arn:aws:iam::ACCOUNT_ID:role/sales-bi"},
		"trusted_tag_sources": []string{"arn:aws:iam::ACCOUNT_ID:saml-provider/corporate-idp"},
	}
	if len(zones) > 0 {
		m["zones"] = zones
	}
	return m
}

func privacyMapping() map[string]interface{} {
	return map[string]interface{}{
		"session_tag_key":      "PrivacyTraining",
		"label":                "regulation",
		"values":               map[string]interface{}{"GDPR": []string{"gdpr"}},
		"zones":                []string{"curated"},
		"method":               "native_grant",
		"eligible_principals":  []string{"arn:aws:iam::ACCOUNT_ID:role/sales-privacy-analyst"},
		"sensitivity_values":   []string{"public", "internal", "confidential"},
		"trusted_tag_sources":  []string{"arn:aws:iam::ACCOUNT_ID:saml-provider/corporate-idp"},
		"require_session_tags": map[string]interface{}{"Employment": []string{"Employee"}},
	}
}

// planCompleteWith plans the complete example with the sales tenant's attribute_mappings replaced
// (nil keeps the example's), generated files on or off, and extra JSON variables.
func planCompleteWith(t *testing.T, mappings map[string]interface{}, generated bool, extra map[string]interface{}) *terraform.PlanStruct {
	t.Helper()
	return planCompleteNamed(t, generateTestNamePrefix("attr"), mappings, generated, extra)
}

// planCompleteNamed is planCompleteWith with a fixed name prefix, for plans compared with each
// other: LF-tag keys, and so addresses and the reconciler package, contain the prefix.
func planCompleteNamed(t *testing.T, name string, mappings map[string]interface{}, generated bool, extra map[string]interface{}) *terraform.PlanStruct {
	t.Helper()
	vars := completeVars(name)
	vars["abac_generated_enabled"] = generated
	jsonVars := map[string]interface{}{}
	if mappings != nil {
		jsonVars["tenant_overrides"] = map[string]interface{}{"sales": map[string]interface{}{"attribute_mappings": mappings}}
	}
	for k, v := range extra {
		jsonVars[k] = v
	}
	return terraform.InitAndPlanAndShowWithStruct(t, exampleOptionsJSONVars(t, "complete", vars, jsonVars))
}

// abacAddresses returns tenant-owned ABAC addresses. The platform key policy's reconciler
// statements exist whatever the tenants configure (spec 004 T039), so they are not counted.
func abacAddresses(plan *terraform.PlanStruct) []string {
	var out []string
	for _, addr := range append(sortedKeys(plan.ResourceChangesMap), planDataSources(plan)...) {
		if strings.Contains(addr, "abac") && !strings.Contains(addr, "key_policy_statements") {
			out = append(out, addr)
		}
	}
	sort.Strings(out)
	return out
}

func readerAddresses(plan *terraform.PlanStruct, skipABAC bool) []string {
	var out []string
	for addr := range managedChanges(plan) {
		if strings.Contains(addr, ".reader_") && !(skipABAC && strings.Contains(addr, `"abac/`)) {
			out = append(out, addr)
		}
	}
	sort.Strings(out)
	return out
}

func withSubstring(m map[string]*tfjson.ResourceChange, sub string) map[string]*tfjson.ResourceChange {
	out := map[string]*tfjson.ResourceChange{}
	for addr, rc := range m {
		if strings.Contains(addr, sub) {
			out[addr] = rc
		}
	}
	return out
}

// trustStatements parses an IAM role's planned trust policy.
func trustStatements(t *testing.T, rc *tfjson.ResourceChange) []map[string]interface{} {
	t.Helper()
	raw, ok := after(rc)["assume_role_policy"].(string)
	require.True(t, ok, "%s: trust policy is known at plan", rc.Address)
	var doc struct {
		Statement []map[string]interface{}
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &doc))
	return doc.Statement
}

// trustConditionValues returns a condition's values; IAM renders a single value as a string.
func trustConditionValues(s map[string]interface{}, op, key string) []string {
	ops, _ := s["Condition"].(map[string]interface{})
	keys, _ := ops[op].(map[string]interface{})
	if v, ok := keys[key].(string); ok {
		return []string{v}
	}
	return strs(keys[key])
}

// TestAbacAttributeRoleResources checks the attribute_role method end to end in the plan.
func TestAbacAttributeRoleResources(t *testing.T) {
	t.Parallel()
	plan := planCompleteWith(t, nil, true, nil)
	changes := managedChanges(plan)

	roles := withPrefix(changes, salesPrefix+"aws_iam_role.abac[")
	require.ElementsMatch(t, []string{
		salesPrefix + `aws_iam_role.abac["department_domain/finance"]`,
		salesPrefix + `aws_iam_role.abac["department_domain/operations"]`,
	}, sortedKeys(roles), "one role per translated label value; native mappings get none")

	want := map[string][]string{"finance": {"FinOps", "Finance"}, "operations": {"FinOps"}}
	for lv, values := range want {
		rc := roles[salesPrefix+fmt.Sprintf(`aws_iam_role.abac["department_domain/%s"]`, lv)]
		a := after(rc)
		assert.Equal(t, "/lakehouse/abac/", a["path"], lv)
		assert.Equal(t, float64(3600), number(a["max_session_duration"]), "%s: Production uses the Enhanced session length", lv)
		var allow, tagDeny bool
		for _, s := range trustStatements(t, rc) {
			if p, ok := s["Principal"].(string); ok && s["Effect"] == "Allow" {
				assert.NotEqual(t, "*", p, "%s: no wildcard principal", lv)
			}
			if s["Sid"] == "AllowEligibleWithMappedTag" {
				got := trustConditionValues(s, "StringEquals", "aws:PrincipalTag/Department")
				sort.Strings(got)
				assert.Equal(t, values, got, lv)
				allow = true
			}
			if s["Sid"] == "DenyMappedSessionTags" && s["Effect"] == "Deny" {
				tagDeny = true
			}
		}
		assert.True(t, allow && tagDeny, "%s: allow on the mapped tag and the sts:TagSession deny", lv)
	}

	grant := changes[salesPrefix+`aws_lakeformation_permissions.reader_table["abac/department_domain/finance"]`]
	require.NotNil(t, grant)
	expr := lfExpression(grant)
	assert.Equal(t, []string{"finance"}, expr[domainKey(expr)], "the driven label is pinned")
	assert.Equal(t, []string{"member"}, expr[tenantKey(expr)], "the tenant term")
	assert.ElementsMatch(t, []string{"SELECT", "DESCRIBE"}, strs(after(grant)["permissions"]))
}

func domainKey(expr map[string][]string) string {
	for k := range expr {
		if strings.HasSuffix(k, "-domain") {
			return k
		}
	}
	return ""
}

func tenantKey(expr map[string][]string) string {
	for k := range expr {
		if strings.Contains(k, "-tenant-") {
			return k
		}
	}
	return ""
}

// TestAbacDescribeOnlyRole (T077): an attribute_role mapping with access = describe gets table
// DESCRIBE only, and the same database grant.
func TestAbacDescribeOnlyRole(t *testing.T) {
	t.Parallel()
	m := deptDomainMapping()
	m["access"] = "describe"
	plan := planCompleteWith(t, map[string]interface{}{"department_domain": m}, false, nil)
	changes := managedChanges(plan)
	for _, lv := range []string{"finance", "operations"} {
		table := changes[salesPrefix+fmt.Sprintf(`aws_lakeformation_permissions.reader_table["abac/department_domain/%s"]`, lv)]
		db := changes[salesPrefix+fmt.Sprintf(`aws_lakeformation_permissions.reader_database["abac/department_domain/%s"]`, lv)]
		require.NotNil(t, table, lv)
		require.NotNil(t, db, lv)
		assert.Equal(t, []string{"DESCRIBE"}, strs(after(table)["permissions"]), lv)
		assert.Equal(t, []string{"DESCRIBE"}, strs(after(db)["permissions"]), lv)
	}
}

// TestAbacNoMappingsUnchanged checks Success Criteria 1: without mappings nothing ABAC is planned,
// and the static reader grants are the same with or without mappings.
func TestAbacNoMappingsUnchanged(t *testing.T) {
	t.Parallel()
	defaults := planExample(t, "defaults", map[string]interface{}{"name_prefix": generateTestNamePrefix("attrd")})
	assert.Empty(t, abacAddresses(defaults), "defaults example")

	none := planCompleteWith(t, map[string]interface{}{}, false, nil)
	assert.Empty(t, abacAddresses(none), "complete example without mappings")

	mapped := planCompleteWith(t, nil, true, nil)
	assert.Equal(t, readerAddresses(none, false), readerAddresses(mapped, true), "static reader grants are unchanged by mappings")
	rootRole := regexp.MustCompile(`\.(aws_iam_role\.abac_reconciler|time_sleep\.abac_reconciler_role|data\.aws_iam_policy_document\.abac_reconciler_trust)\["([a-z0-9_-]+)"\]$`)
	for _, addr := range abacAddresses(mapped) {
		// The root creates each native tenant's reconciler role, keyed by tenant
		if m := rootRole.FindStringSubmatch(addr); m != nil {
			assert.Equal(t, "sales", m[2], "%s: only the tenant with mappings gets a reconciler role", addr)
			continue
		}
		assert.Equal(t, "sales", tenantOf(addr), "%s: only the tenant with mappings gets ABAC resources", addr)
	}
}

// TestAbacNativeCreatesReconciler checks the reconciler and its bounded grantable scope.
func TestAbacNativeCreatesReconciler(t *testing.T) {
	t.Parallel()
	plan := planCompleteWith(t, nil, true, nil)
	changes := managedChanges(plan)
	rec := withPrefix(changes, salesPrefix+"module.abac_reconciler[0].")
	require.NotEmpty(t, rec)
	assert.Empty(t, withPrefix(changes, salesPrefix+"module.abac_reconciler[1]."), "one reconciler per tenant")

	fn := rec[salesPrefix+"module.abac_reconciler[0].aws_lambda_function.this"]
	require.NotNil(t, fn)
	assert.Equal(t, float64(1), number(after(fn)["reserved_concurrent_executions"]))

	rule := rec[salesPrefix+"module.abac_reconciler[0].aws_cloudwatch_event_rule.catalog_changes"]
	require.NotNil(t, rule)
	var pattern struct {
		Detail struct {
			Or []map[string]interface{} `json:"$or"`
		} `json:"detail"`
	}
	require.NoError(t, json.Unmarshal([]byte(after(rule)["event_pattern"].(string)), &pattern))
	require.NotEmpty(t, pattern.Detail.Or)
	for _, alt := range pattern.Detail.Or {
		b, _ := json.Marshal(alt)
		assert.Contains(t, string(b), `["sales"]`, "every alternative is limited to the tenant namespace")
		assert.NotContains(t, string(b), "finance")
	}

	scope := withSubstring(changes, salesPrefix+"aws_lakeformation_permissions.abac_reconciler_")
	require.NotEmpty(t, scope)
	for addr, rc := range scope {
		for _, p := range strs(after(rc)["permissions_with_grant_option"]) {
			assert.Contains(t, []string{"SELECT", "DESCRIBE"}, p, addr)
		}
		if strings.Contains(addr, "_database") || strings.Contains(addr, "_table") {
			expr := lfExpression(rc)
			assert.Equal(t, []string{"member"}, expr[tenantKey(expr)], "%s carries the tenant term", addr)
		}
	}
}

// TestAbacOnlyAttributeRoleNoReconciler checks Success Criteria Operational 3.
func TestAbacOnlyAttributeRoleNoReconciler(t *testing.T) {
	t.Parallel()
	plan := planCompleteWith(t, map[string]interface{}{"department_domain": deptDomainMapping()}, false, nil)
	for _, addr := range abacAddresses(plan) {
		assert.NotContains(t, addr, "abac_reconciler", "attribute_role only")
	}
	assert.NotEmpty(t, withPrefix(managedChanges(plan), salesPrefix+"aws_iam_role.abac["))
}

// TestAbacMethodSwitch checks FR-011 on the plans of each method: switching a mapping from
// attribute_role to native_grant replaces its attribute roles with the reconciler. A plan-only run
// has no prior state, so it compares the two plans' resources rather than one plan's destroys.
func TestAbacMethodSwitch(t *testing.T) {
	t.Parallel()
	role := planCompleteWith(t, map[string]interface{}{"department_domain": deptDomainMapping()}, false, nil)
	m := deptDomainMapping()
	m["method"] = "native_grant"
	native := planCompleteWith(t, map[string]interface{}{"department_domain": m}, false, nil)

	assert.Len(t, withPrefix(managedChanges(role), salesPrefix+"aws_iam_role.abac["), 2)
	assert.Empty(t, withPrefix(managedChanges(role), salesPrefix+"module.abac_reconciler"))
	assert.Empty(t, withPrefix(managedChanges(native), salesPrefix+"aws_iam_role.abac["))
	assert.Empty(t, withSubstring(managedChanges(native), `reader_table["abac/`))
	assert.NotEmpty(t, withPrefix(managedChanges(native), salesPrefix+"module.abac_reconciler[0]."))
}

// reconcilerHash returns the planned package hash of the sales reconciler, or "".
func reconcilerHash(plan *terraform.PlanStruct) string {
	if rc := managedChanges(plan)[salesPrefix+"module.abac_reconciler[0].aws_lambda_function.this"]; rc != nil {
		return fmt.Sprint(after(rc)["source_code_hash"])
	}
	return ""
}

// normalizeAccount replaces account IDs, so documents from the two examples compare.
func normalizeAccount(s string) string {
	return accountID.ReplaceAllString(s, "ACCOUNT")
}

// TestAbacStandaloneParity checks FR-001: the standalone tenant plans the same attribute roles and
// trust documents as the platform-applied tenant.
func TestAbacStandaloneParity(t *testing.T) {
	t.Parallel()
	standalone := planExample(t, "standalone-tenant", standaloneVars())
	platform := planCompleteNamed(t, "complete-ex", nil, true, nil)

	collect := func(changes map[string]*tfjson.ResourceChange, prefix string) map[string]string {
		out := map[string]string{}
		for addr, rc := range withPrefix(changes, prefix+"aws_iam_role.abac[") {
			out[strings.TrimPrefix(addr, prefix)] = normalizeAccount(after(rc)["assume_role_policy"].(string))
		}
		return out
	}
	s := collect(managedChanges(standalone), "module.tenant.")
	p := collect(managedChanges(platform), salesPrefix)
	require.NotEmpty(t, s)
	assert.Equal(t, p, s)
	// The platform root creates the reconciler role so the settings can list it first; a standalone
	// tenant creates its own
	assert.Equal(t, len(withPrefix(managedChanges(platform), salesPrefix+"module.abac_reconciler[0].")),
		len(withPrefix(managedChanges(standalone), "module.tenant.module.abac_reconciler[0]."))-1, "same reconciler resources but the role")
	assert.Contains(t, managedChanges(platform), `module.main.aws_iam_role.abac_reconciler["sales"]`)
	assert.Contains(t, managedChanges(standalone), "module.tenant.module.abac_reconciler[0].aws_iam_role.this[0]")
}

// TestAbacGeneratedMatchesConfigured checks T071: a mapping from tenants/sales.abac.auto.tfvars.json
// plans like the same mapping written in attribute_mappings, in both entry points.
func TestAbacGeneratedMatchesConfigured(t *testing.T) {
	t.Parallel()
	configured := map[string]interface{}{
		"department_domain":     deptDomainMapping(),
		"clearance_sensitivity": clearanceMapping(),
		"privacy_regulation":    privacyMapping(),
	}
	name := generateTestNamePrefix("attrg")
	viaFile := planCompleteNamed(t, name, nil, true, nil)
	inline := planCompleteNamed(t, name, configured, false, nil)
	assert.Equal(t, abacAddresses(inline), abacAddresses(viaFile))
	// The reconciler package holds desired.json, which has no notion of where a mapping came from
	assert.Equal(t, reconcilerHash(inline), reconcilerHash(viaFile))
	assert.NotEmpty(t, reconcilerHash(inline))

	saVars := standaloneVars()
	saVars["abac_generated_enabled"] = false
	saInline := terraform.InitAndPlanAndShowWithStruct(t, exampleOptionsJSONVars(t, "standalone-tenant", saVars,
		map[string]interface{}{"tenant_overrides": map[string]interface{}{"attribute_mappings": configured}}))
	saFile := planExample(t, "standalone-tenant", standaloneVars())
	strip := func(addrs []string) []string {
		var out []string
		for _, a := range addrs {
			out = append(out, strings.TrimPrefix(a, "module.tenant."))
		}
		return out
	}
	assert.Equal(t, strip(abacAddresses(saInline)), strip(abacAddresses(saFile)))
}

// TestAbacOutput checks that the attribute_mappings output has every FR-016 field.
func TestAbacOutput(t *testing.T) {
	t.Parallel()
	plan := planExample(t, "standalone-tenant", standaloneVars())
	oc := plan.RawPlan.OutputChanges["attribute_mappings"]
	require.NotNil(t, oc)
	known, _ := oc.After.(map[string]interface{})
	unknown, _ := oc.AfterUnknown.(map[string]interface{})
	if unknown == nil {
		unknown = map[string]interface{}{}
	}
	fields := []string{"source", "session_tag_key", "label", "values", "zones", "eligible_principals", "method", "access",
		"require_session_tags", "static", "access_roles", "reconciler_function_arn"}
	for _, name := range []string{"department_domain", "clearance_sensitivity", "privacy_regulation"} {
		k, _ := known[name].(map[string]interface{})
		u, _ := unknown[name].(map[string]interface{})
		for _, f := range fields {
			_, inKnown := k[f]
			_, inUnknown := u[f]
			assert.True(t, inKnown || inUnknown || unknown[name] == true, "%s.%s", name, f)
		}
		if k != nil {
			assert.Contains(t, []interface{}{"configured", "generated"}, k["source"], name)
		}
	}
	if m, ok := known["privacy_regulation"].(map[string]interface{}); ok {
		assert.Equal(t, "generated", m["source"])
		assert.Equal(t, map[string]interface{}{"Employment": []interface{}{"Employee"}}, m["require_session_tags"])
	}
	if m, ok := known["department_domain"].(map[string]interface{}); ok {
		assert.Equal(t, "configured", m["source"])
	}
}

// scaleMappings builds n mappings of v tag values each. Every third mapping is attribute_role on
// the domain label, so the attribute-role count stays small (distinct label values).
func scaleMappings(n, v int, prefixLen int) map[string]interface{} {
	out := map[string]interface{}{}
	domains := []string{"general", "sales", "finance", "health", "operations"}
	for i := 0; i < n; i++ {
		values := map[string]interface{}{}
		for j := 0; j < v; j++ {
			key := fmt.Sprintf("%s%03d", strings.Repeat("v", prefixLen), j)
			values[key] = []string{domains[j%len(domains)]}
		}
		m := map[string]interface{}{
			"session_tag_key":     fmt.Sprintf("Key%02d", i),
			"label":               "domain",
			"values":              values,
			"eligible_principals": []string{fmt.Sprintf("arn:aws:iam::ACCOUNT_ID:role/scale-%02d", i)},
			"sensitivity_values":  []string{"public"},
		}
		if i%3 == 0 {
			m["method"] = "attribute_role"
		}
		out[fmt.Sprintf("m%02d", i)] = m
	}
	return out
}

func scaleTenant(mappings map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"scale": map[string]interface{}{
		"owner":              "scale@example.com",
		"sensitivity":        "internal",
		"domain":             "general",
		"attribute_mappings": mappings,
	}}
}

// TestAbacScaleLimits checks the NFR Scalability ceiling (analysis F1) and the role budget.
func TestAbacScaleLimits(t *testing.T) {
	t.Parallel()
	mappings := scaleMappings(20, 100, 1)
	plan := planCompleteWith(t, nil, false, map[string]interface{}{"extra_tenants": scaleTenant(mappings)})
	roles := withPrefix(managedChanges(plan), `module.main.module.tenant["scale"].aws_iam_role.abac[`)
	assert.Len(t, roles, 7*5, "7 attribute_role mappings x 5 distinct domain values")

	vars := completeVars(generateTestNamePrefix("attrb"))
	vars["abac_generated_enabled"] = false
	_, err := terraform.InitAndPlanE(t, exampleOptionsJSONVars(t, "complete", vars, map[string]interface{}{
		"extra_tenants": scaleTenant(mappings),
		"abac_config":   map[string]interface{}{"role_budget": 30},
	}))
	require.Error(t, err)
	msg := spaces.ReplaceAllString(err.Error(), " ")
	// The scale tenant's 35 plus the sales tenant's 2 department_domain roles
	assert.Contains(t, msg, "Attribute roles across all tenants (37) exceed abac_config.role_budget (30)")
	assert.Contains(t, msg, "scale (35)")

	contract := standaloneContract(t)
	contract["effective"].(map[string]interface{})["abac_role_budget"] = 1
	saVars := standaloneVars()
	saVars["platform_contract"] = contract
	_, err = terraform.InitAndPlanE(t, exampleOptions(t, "standalone-tenant", saVars))
	require.Error(t, err)
	assert.Contains(t, spaces.ReplaceAllString(err.Error(), " "), "exceed abac_config.role_budget (1)")
}

// TestAbacTrustSizeLimit checks the trust-size precondition (analysis F2).
func TestAbacTrustSizeLimit(t *testing.T) {
	t.Parallel()
	big := scaleMappings(1, 55, 20) // about 2,700 to 3,600 characters of trust
	m := big["m00"].(map[string]interface{})
	values := map[string]interface{}{}
	for k := range m["values"].(map[string]interface{}) {
		values[k] = []string{"finance"}
	}
	m["values"] = values
	m["method"] = "attribute_role"
	extra := map[string]interface{}{"extra_tenants": scaleTenant(big)}

	vars := completeVars(generateTestNamePrefix("attrt"))
	vars["abac_generated_enabled"] = false
	_, err := terraform.InitAndPlanE(t, exampleOptionsJSONVars(t, "complete", vars, extra))
	require.Error(t, err)
	assert.Contains(t, spaces.ReplaceAllString(err.Error(), " "), "above abac_config.trust_policy_max_chars (2048)")

	extra["abac_config"] = map[string]interface{}{"trust_policy_max_chars": 4096}
	plan := planCompleteWith(t, nil, false, extra)
	assert.Len(t, withPrefix(managedChanges(plan), `module.main.module.tenant["scale"].aws_iam_role.abac[`), 1)
}

// TestAbacZoneNarrowing checks analysis G3: narrowing a native mapping's zones leaves the
// reconciler's grantable scope unchanged and changes only its package and invocation.
func TestAbacZoneNarrowing(t *testing.T) {
	t.Parallel()
	name := generateTestNamePrefix("attrz")
	wide := planCompleteNamed(t, name, map[string]interface{}{"clearance_sensitivity": clearanceMapping("curated", "consumption")}, false, nil)
	narrow := planCompleteNamed(t, name, map[string]interface{}{"clearance_sensitivity": clearanceMapping("consumption")}, false, nil)

	scope := func(plan *terraform.PlanStruct) map[string]string {
		out := map[string]string{}
		for addr, rc := range withSubstring(managedChanges(plan), "aws_lakeformation_permissions.abac_reconciler_") {
			b, _ := json.Marshal(map[string]interface{}{
				"expr": lfExpression(rc), "perms": strs(after(rc)["permissions"]), "grant": strs(after(rc)["permissions_with_grant_option"]),
			})
			out[addr[strings.Index(addr, "aws_lakeformation_permissions"):]] = normalizeAccount(string(b))
		}
		return out
	}
	require.NotEmpty(t, scope(wide))
	assert.Equal(t, scope(wide), scope(narrow), "scope covers all tenant zones")

	assert.NotEqual(t, reconcilerHash(wide), reconcilerHash(narrow), "the desired state changes")
}

// TestAbacEnabledFalse checks FR-019: nothing ABAC is planned and the outputs are empty.
func TestAbacEnabledFalse(t *testing.T) {
	t.Parallel()
	vars := completeVars(generateTestNamePrefix("attrf"))
	vars["enabled"] = false
	plan := planExample(t, "complete", vars)
	assert.Empty(t, abacAddresses(plan))
	for _, name := range []string{"attribute_mappings", "abac_trust_statements"} {
		assert.Equal(t, map[string]interface{}{}, outputAfter(plan, name), name)
	}
}

// standaloneContract returns a copy of the standalone example's platform contract.
func standaloneContract(t *testing.T) map[string]interface{} {
	t.Helper()
	raw := readFile(t, "../examples/standalone-tenant/platform_contract.auto.tfvars.json")
	var tfvars map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &tfvars))
	return tfvars["platform_contract"].(map[string]interface{})
}

// TestAbacRoleNamesUniqueAfterNormalization: label values that normalize to the same name part
// (a_b and a-b) still get distinct attribute role names, through the entry-key hash.
func TestAbacRoleNamesUniqueAfterNormalization(t *testing.T) {
	t.Parallel()
	m := deptDomainMapping()
	m["values"] = map[string]interface{}{"Underscore": []string{"fin_ops"}, "Hyphen": []string{"fin-ops"}}
	plan := planCompleteWith(t, map[string]interface{}{"department_domain": m}, false, map[string]interface{}{
		"governance_config": map[string]interface{}{
			"sensitivity_values":             []string{"public", "internal", "confidential", "restricted"},
			"regulation_values":              []string{"gdpr", "hipaa", "pci_dss"},
			"domain_values":                  []string{"general", "sales", "finance", "health", "operations", "fin_ops", "fin-ops"},
			"read_only_admin_principal_arns": []string{"arn:aws:iam::123456789012:role/lakehouse-auditor"},
		},
	})
	roles := withPrefix(managedChanges(plan), salesPrefix+"aws_iam_role.abac[")
	require.Len(t, roles, 2)
	names := map[string]bool{}
	for _, rc := range roles {
		names[fmt.Sprint(after(rc)["name"])] = true
	}
	assert.Len(t, names, 2, "role names must differ: %v", names)
}

// TestAbacTrustGuidanceTenantWideAndPerKeySources checks the PR #15 review fixes to the trust
// guidance: a native-eligible principal protects every native mapping's keys (eligibility is per
// tenant), and each key keeps its own trusted sources.
func TestAbacTrustGuidanceTenantWideAndPerKeySources(t *testing.T) {
	t.Parallel()
	dept := deptDomainMapping()
	dept["method"] = "native_grant"
	team := deptDomainMapping()
	team["method"] = "native_grant"
	team["session_tag_key"] = "Team"
	team["eligible_principals"] = []string{"arn:aws:iam::ACCOUNT_ID:role/sales-bi"}
	team["trusted_tag_sources"] = []string{"arn:aws:iam::ACCOUNT_ID:saml-provider/other-idp"}
	plan := planCompleteWith(t, map[string]interface{}{"department_domain": dept, "team_domain": team}, false, nil)

	byTenant, _ := outputAfter(plan, "abac_trust_statements").(map[string]interface{})
	sales, _ := byTenant["sales"].(map[string]interface{})
	var doc string
	for arn, v := range sales {
		if strings.HasSuffix(arn, ":role/sales-analyst") {
			doc, _ = v.(string)
		}
	}
	require.NotEmpty(t, doc, "guidance for sales-analyst: %v", sales)
	var stmts []map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(doc), &stmts))

	keysBySid := map[string]string{}
	for _, s := range stmts {
		keysBySid[fmt.Sprint(s["Sid"])] = fmt.Sprint(s["Condition"]) + " " + fmt.Sprint(s["Principal"])
	}
	// Two source sets, so two allow and two deny statements, each naming only its own keys and source
	require.Contains(t, keysBySid, "AllowTagSessionFromTrustedSources1")
	require.Contains(t, keysBySid, "AllowTagSessionFromTrustedSources2")
	require.Contains(t, keysBySid, "DenyMappedTagsFromOthers2")
	for sid, body := range keysBySid {
		if !strings.HasPrefix(sid, "Allow") {
			continue
		}
		switch {
		case strings.Contains(body, "Team"):
			assert.Contains(t, body, "other-idp", sid)
			assert.NotContains(t, body, "corporate-idp", sid)
			assert.NotContains(t, body, "Department", sid)
		case strings.Contains(body, "Department"):
			assert.Contains(t, body, "corporate-idp", sid)
			assert.NotContains(t, body, "other-idp", sid)
		default:
			t.Errorf("%s names neither key: %s", sid, body)
		}
	}
}
