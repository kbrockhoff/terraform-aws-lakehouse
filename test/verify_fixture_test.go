package test

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gruntwork-io/terratest/modules/terraform"
	test_structure "github.com/gruntwork-io/terratest/modules/test-structure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixtureOptions copies the repository to a temp folder and returns options for the access
// verification fixture. Every call gets a fresh run_id, so parallel plans never share names.
func fixtureOptions(t *testing.T, vars map[string]interface{}) *terraform.Options {
	t.Helper()
	dir := test_structure.CopyTerraformFolderToTemp(t, "..", filepath.Join("verify", "fixture"))
	opts := getBaseTerraformOptions(dir)
	b := make([]byte, 3)
	_, err := rand.Read(b)
	require.NoError(t, err)
	// The fixture supplies the long-lived catalog key instead of creating one (spec 003 FR-013)
	opts.Vars = map[string]interface{}{"run_id": hex.EncodeToString(b), "catalog_kms_key_arn": existingCatalogKey(t)}
	for k, v := range vars {
		opts.Vars[k] = v
	}
	opts.PlanFilePath = filepath.Join(dir, "plan.tfplan")
	return opts
}

func countWithPrefix(changes map[string]bool, prefix string) int {
	n := 0
	for addr := range changes {
		if strings.HasPrefix(addr, prefix) {
			n++
		}
	}
	return n
}

// TestVerifyFixture plans the access verification fixture (spec 002) at both stages and with
// overlays: stage 1 has no table-level grants, stage 2 adds them, and overlays change exactly
// the grants they target.
func TestVerifyFixture(t *testing.T) {
	t.Parallel()

	addresses := func(t *testing.T, vars map[string]interface{}) map[string]bool {
		plan := terraform.InitAndPlanAndShowWithStruct(t, fixtureOptions(t, vars))
		out := map[string]bool{}
		for addr := range managedChanges(plan) {
			out[addr] = true
		}
		return out
	}

	t.Run("stage1", func(t *testing.T) {
		t.Parallel()
		a := addresses(t, map[string]interface{}{"stage": 1})
		assert.Equal(t, 14, countWithPrefix(a, "aws_iam_role.persona["), "one role per persona")
		assert.Contains(t, a, "aws_iam_role_policy.bypass", "the bypass persona holds direct storage permissions")
		assert.Contains(t, a, "module.lakehouse.module.account_settings[0].aws_lakeformation_data_lake_settings.this")
		assert.Zero(t, countWithPrefix(a, "aws_lakeformation_data_cells_filter."), "named filters need tables")
		assert.Zero(t, countWithPrefix(a, "aws_lakeformation_permissions.named_table["))
		assert.Zero(t, countWithPrefix(a, "aws_lakeformation_permissions.named_columns["))
		assert.Zero(t, countWithPrefix(a, "aws_lakeformation_resource_lf_tags."))
		for addr := range a {
			assert.NotContains(t, addr, "aws_lakeformation_data_cells_filter.this", "module row filters need tables")
		}
		// Metadata personas are module personas (awslkhs-lfj): DATABASE and TABLE in alpha and beta
		for _, tn := range []string{"alpha", "beta"} {
			assert.Equal(t, 2, countWithPrefix(a, `module.lakehouse.module.tenant["`+tn+`"].aws_lakeformation_permissions.metadata_reader[`), tn)
		}
		assert.Contains(t, a, `module.lakehouse.module.tenant["alpha"].aws_lakeformation_permissions.metadata_writer_table["meta_writer"]`)
		assert.Contains(t, a, `module.lakehouse.module.tenant["alpha"].aws_lakeformation_lf_tag.metadata_writer[0]`)
		assert.NotContains(t, a, `module.lakehouse.module.tenant["beta"].aws_lakeformation_lf_tag.metadata_writer[0]`, "only tenants with metadata writers get the key")
		assert.Zero(t, countWithPrefix(a, "aws_lakeformation_permissions.meta_"), "no fixture-owned metadata grants")

		// Spec 004: the ABAC identities exist from stage 1, so the mappings at stage 2 can name them
		assert.Equal(t, 4, countWithPrefix(a, "aws_iam_role.abac_persona["))
		assert.Zero(t, countWithPrefix(a, `module.lakehouse.module.tenant["alpha"].aws_iam_role.abac[`), "mappings are stage 2 only")
		assert.Zero(t, countWithPrefix(a, `module.lakehouse.module.tenant["alpha"].module.abac_reconciler[`))
	})

	t.Run("stage2", func(t *testing.T) {
		t.Parallel()
		a := addresses(t, map[string]interface{}{"stage": 2})
		assert.Equal(t, 3, countWithPrefix(a, "aws_lakeformation_data_cells_filter.named["))
		assert.Contains(t, a, `aws_lakeformation_permissions.named_columns["reader_cols/columns/n_alpha/orders"]`)
		assert.Contains(t, a, `aws_lakeformation_permissions.named_table["meta_writer/table/n_alpha/scratch"]`)
		assert.Equal(t, 3, countWithPrefix(a, `module.lakehouse.module.tenant["alpha"].aws_lakeformation_data_cells_filter.this[`))
		// alpha raw, alpha curated, beta curated, gamma curated
		assert.Equal(t, 4, countWithPrefix(a, "aws_lakeformation_resource_lf_tag.orders_restricted_columns["))
		assert.Contains(t, a, "aws_lakeformation_resource_lf_tag.scratch_mw[0]")
		assert.NotContains(t, a, "aws_lakeformation_permissions.inject_open_default[0]")
	})

	// Spec 004 FR-017: alpha's mappings run through the module, and the eligible roles take the
	// module's trust guidance as an operator would
	t.Run("stage2_abac", func(t *testing.T) {
		t.Parallel()
		plan := terraform.InitAndPlanAndShowWithStruct(t, fixtureOptions(t, map[string]interface{}{"stage": 2}))
		changes := managedChanges(plan)
		a := map[string]bool{}
		for addr := range changes {
			a[addr] = true
		}
		alpha := `module.lakehouse.module.tenant["alpha"].`
		// dept_ar finance and operations, dept_describe finance
		assert.Equal(t, 3, countWithPrefix(a, alpha+"aws_iam_role.abac["))
		assert.Contains(t, a, alpha+"module.abac_reconciler[0].aws_lambda_function.this")
		assert.Zero(t, countWithPrefix(a, alpha+"module.abac_eligible_check["), "the fixture turns the check off (depends_on cycle)")
		// emp_rows is a native row filter on raw: the CLI step grants the RLS rights (T055), and the
		// reconciler holds no LF-tag grants, which a read-only admin cannot have revoked
		assert.Zero(t, countWithPrefix(a, alpha+"aws_lakeformation_permissions.abac_reconciler_tag["))
		rls := after(changes[alpha+"terraform_data.abac_reconciler_rls[0]"])["triggers_replace"].(map[string]interface{})
		grants := strings.Split(rls["grants"].(string), "\n")
		require.Len(t, grants, 3)
		assert.Equal(t, "CREATE_RLS_POLICY\t{\"Catalog\":{}}", grants[0])
		assert.Contains(t, grants[1], "MANAGE_TAG_POLICY\t")
		assert.Contains(t, grants[2], `"TagValues":["raw"]`)
		// fin_orders in alpha and beta carries the restricted and regulated columns
		assert.Equal(t, 2, countWithPrefix(a, "aws_lakeformation_resource_lf_tag.abac_regulated_columns["))
		assert.Equal(t, 6, countWithPrefix(a, "aws_lakeformation_resource_lf_tag.abac_table_domain["))

		sids := func(role string) []string {
			rc := changes[`aws_iam_role.abac_persona["`+role+`"]`]
			require.NotNil(t, rc, role)
			doc, ok := after(rc)["assume_role_policy"].(string)
			require.True(t, ok, "%s trust is known at plan", role)
			var p struct{ Statement []struct{ Sid string } }
			require.NoError(t, json.Unmarshal([]byte(doc), &p))
			var out []string
			for _, st := range p.Statement {
				out = append(out, st.Sid)
			}
			return out
		}
		for _, role := range []string{"abac_ar", "abac_ng"} {
			assert.Subset(t, sids(role), []string{"TagSourcesAndAttackers", "AllowTagSessionFromTrustedSources",
				"DenyMappedTagsFromOthers", "NonTransitiveMappedTags", "DenyEligibilitySessionTag"}, role)
		}
		assert.ElementsMatch(t, []string{"TagSession", "TagSource"}, sids("abac_other"), "abac_other is not eligible and gets no guidance")
		ng := after(changes[`aws_iam_role.abac_persona["abac_ng"]`])["tags"].(map[string]interface{})
		assert.Equal(t, "true", ng["lakehouse:abac-eligible:alpha"])
	})

	t.Run("inject_open_default", func(t *testing.T) {
		t.Parallel()
		plan := terraform.InitAndPlanAndShowWithStruct(t, fixtureOptions(t, map[string]interface{}{
			"stage": 2, "inject": "open_default",
		}))
		rc := managedChanges(plan)["aws_lakeformation_permissions.inject_open_default[0]"]
		require.NotNil(t, rc)
		assert.Equal(t, "IAM_ALLOWED_PRINCIPALS", after(rc)["principal"])
	})

	t.Run("inject_missing_grant", func(t *testing.T) {
		t.Parallel()
		a := addresses(t, map[string]interface{}{"stage": 2, "inject": "missing_grant", "inject_persona": "reader_rows"})
		assert.NotContains(t, a, `aws_lakeformation_permissions.named_filter["n_rows_eu"]`)
		assert.NotContains(t, a, `aws_lakeformation_permissions.named_database["reader_rows/database/n_alpha"]`)
		assert.Contains(t, a, `aws_lakeformation_permissions.named_filter["n_cells_eu"]`, "other personas keep their grants")

		// The label style drops the persona from the module tenant, keeping its identity policy
		alpha := `module.lakehouse.module.tenant["alpha"].`
		assert.NotContains(t, a, alpha+`aws_lakeformation_permissions.reader_table["reader_rows"]`)
		assert.Contains(t, a, alpha+`aws_lakeformation_permissions.reader_table["reader_cells"]`)
		assert.Equal(t, 1, countWithPrefix(a, alpha+"aws_lakeformation_data_cells_filter.this["), "only the cells filter remains")
		assert.Contains(t, a, `aws_iam_role_policy.module_doc["reader_rows/alpha"]`)
	})

	// beta has one reader and one writer, so a dropped writer falls back to the reader's document
	t.Run("inject_missing_grant_label_fallback", func(t *testing.T) {
		t.Parallel()
		a := addresses(t, map[string]interface{}{"stage": 2, "inject": "missing_grant", "inject_persona": "writer_multi"})
		for _, tn := range []string{"alpha", "beta"} {
			assert.NotContains(t, a, `module.lakehouse.module.tenant["`+tn+`"].aws_lakeformation_permissions.writer_table["writer_multi"]`)
			assert.Contains(t, a, `aws_iam_role_policy.module_doc["writer_multi/`+tn+`"]`)
		}
	})

	t.Run("inject_requires_persona", func(t *testing.T) {
		t.Parallel()
		_, err := terraform.InitAndPlanE(t, fixtureOptions(t, map[string]interface{}{"stage": 2, "inject": "extra_grant"}))
		require.Error(t, err)
		assert.Contains(t, spaces.ReplaceAllString(err.Error(), " "), "inject_persona must be a persona key")
	})
}
