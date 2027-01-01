package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/matrix"
)

const sample = `{
  "run_id": "abc123", "account_id": "111122223333", "region": "us-east-1", "prefix": "lfv-abc123", "stage": 2,
  "inject": "", "runner": "arn:aws:iam::111122223333:role/runner",
  "personas": {"reader_single": "arn:aws:iam::111122223333:role/lfv-abc123-reader-single"},
  "styles": {
    "label": {"namespaces": {"alpha/curated": {"catalog_id": "111122223333:s3tablescatalog/lfv-abc123-curated", "database": "alpha",
      "table_bucket_arn": "arn:aws:s3tables:us-east-1:111122223333:bucket/lfv-abc123-curated", "workgroup": "lfv-abc123-alpha",
      "dml_workgroup": "lfv-abc123-alpha-dml", "results_location": "s3://r/alpha/"}}, "tag_keys": {"zone": "lfv-abc123-zone", "mw": "lfv-abc123-mw"}, "filters": {"rows_eu": "alpha-rows_eu"}},
    "named": {"namespaces": {"n_alpha": {"catalog_id": "111122223333:s3tablescatalog/lfv-abc123-named", "database": "n_alpha",
      "table_bucket_arn": "arn:aws:s3tables:us-east-1:111122223333:bucket/lfv-abc123-named", "workgroup": "lfv-abc123-named",
      "results_location": "s3://n/"}}, "filters": {}}
  },
  "tables": {"orders": {"columns": [{"name": "order_id", "type": "bigint"}, {"name": "ssn", "type": "string"}],
    "partition_column": null, "restricted_column": "ssn", "map_column": null, "rows": 200}},
  "kms_key_arn": "arn:aws:kms:us-east-1:111122223333:key/k"
}`

func load(t *testing.T) *Manifest {
	t.Helper()
	p := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(p, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestResolve(t *testing.T) {
	m := load(t)
	l, err := m.Resolve(matrix.Label, matrix.Resource{Tenant: "alpha", Table: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	if l.Database != "alpha" || l.Workgroup != "lfv-abc123-alpha" || !l.Exists || l.AthenaCatalog() != "s3tablescatalog/lfv-abc123-curated" {
		t.Errorf("label target: %+v", l)
	}
	n, err := m.Resolve(matrix.Named, matrix.Resource{Tenant: "alpha", Table: "late_table"})
	if err != nil {
		t.Fatal(err)
	}
	if n.Database != "n_alpha" || n.Exists {
		t.Errorf("named target: %+v", n)
	}
	if d := l.ForDML(); d.Workgroup != "lfv-abc123-alpha-dml" || l.Workgroup != "lfv-abc123-alpha" {
		t.Errorf("label DML workgroup: %s (read %s)", d.Workgroup, l.Workgroup)
	}
	if d := n.ForDML(); d.Workgroup != "lfv-abc123-named" {
		t.Errorf("without a DML workgroup the read workgroup is kept: %s", d.Workgroup)
	}
	// via named keeps the label namespace but queries through the named baseline's workgroup
	v, err := m.Resolve(matrix.Label, matrix.Resource{Tenant: "alpha", Table: "orders", Via: matrix.Named})
	if err != nil {
		t.Fatal(err)
	}
	if v.Database != "alpha" || v.Workgroup != "lfv-abc123-named" || v.ForDML().Workgroup != "lfv-abc123-named" || v.ResultsLocation != "s3://n/" {
		t.Errorf("via named target: %+v", v)
	}
	if _, err := m.Resolve(matrix.Label, matrix.Resource{Tenant: "zeta"}); err == nil {
		t.Error("unknown tenant must fail")
	}
	if got := (Target{Key: "n_alpha", Table: "orders", Columns: []string{"a", "b"}}).Label(); got != "n_alpha.orders(a,b)" {
		t.Errorf("label: %s", got)
	}
	if cols := m.Tables["orders"].ColumnNames(); len(cols) != 2 || cols[1] != "ssn" {
		t.Errorf("columns: %v", cols)
	}
}

func TestProbeFromFull(t *testing.T) {
	m := load(t)
	m.Personas["writer_multi"] = "arn:aws:iam::111122223333:role/lfv-abc123-writer-multi"
	m.Tables["customers"] = Table{Columns: []Column{{Name: "customer_id", Type: "bigint"}}, Rows: 50}
	m.Styles.Named.Namespaces["n_alpha"] = m.Styles.Named.Namespaces["n_alpha"]
	full, err := matrix.Parse([]byte(`mode: full
personas:
  - key: reader_single
    cases:
      - {id: c, op: count, resource: {tenant: alpha, table: orders}, expect: allowed, expect_rows: {count: 200}}
      - {id: s, op: select, resource: {tenant: alpha, table: orders}, expect: allowed, expect_rows: {count: 200, key_column: order_id, keys: ["1"]}}
      - {id: w, phase: scenario, op: insert, resource: {tenant: alpha, table: orders}, expect: denied}
      - {id: b, op: storage_read, resource: {tenant: alpha, table: orders}, expect: denied}
`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ProbeFromFull(full, m)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]matrix.Case{}
	for _, per := range p.Personas {
		for _, c := range per.Cases {
			ids[c.ID] = c
		}
	}
	if _, ok := ids["w/label"]; ok {
		t.Error("writes must not be probed")
	}
	if _, ok := ids["b/label"]; ok {
		t.Error("storage reads must not be probed")
	}
	c := ids["c/label"]
	if c.Resource.Database != "alpha" || c.Resource.Workgroup != "lfv-abc123-alpha" || c.ExpectRows == nil || *c.ExpectRows.Count != 200 {
		t.Errorf("count case: %+v", c)
	}
	if s := ids["s/named"]; s.ExpectRows != nil {
		t.Errorf("select counts and keys must be dropped: %+v", s.ExpectRows)
	}
	if ids["writer_multi-inspect-customers/label"].Expect != matrix.Inspect {
		t.Error("inspection cases are added")
	}
}

func TestAthenaCatalog(t *testing.T) {
	if got := (Target{Namespace: Namespace{CatalogID: "1:s3tablescatalog/b"}}).AthenaCatalog(); got != "s3tablescatalog/b" {
		t.Errorf("federated: %s", got)
	}
	if got := (Target{Namespace: Namespace{CatalogID: "123456789012"}}).AthenaCatalog(); got != "AwsDataCatalog" {
		t.Errorf("default catalog: %s", got)
	}
}

// TestProbeFromFullResolvesManifestValues checks that generated probe cases carry concrete
// expectations: probe runs have no manifest to resolve "manifest" from.
func TestProbeFromFullResolvesManifestValues(t *testing.T) {
	m := load(t)
	m.Personas["writer_multi"] = "arn:aws:iam::111122223333:role/lfv-abc123-writer-multi"
	m.Tables["customers"] = Table{Columns: []Column{{Name: "customer_id", Type: "bigint"}}, Rows: 50}
	m.AccountSettings = map[string]string{"cross_account_version": "4", "catalog_encryption_mode": "SSE-KMS-WITH-SERVICE-ROLE", "catalog_kms_key_arn": "arn:aws:kms:us-east-1:111122223333:key/c"}
	full, err := matrix.Parse([]byte(`mode: full
personas:
  - key: reader_single
    cases:
      - {id: a, style: label, op: account_settings, expect: match, expect_values: {cross_account_version: manifest, set_context: "TRUE"}}
      - {id: e, style: label, op: catalog_encryption, expect: match, expect_values: {mode: manifest, kms_key_arn: manifest}}
`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ProbeFromFull(full, m)
	if err != nil {
		t.Fatal(err)
	}
	for _, per := range p.Personas {
		for _, c := range per.Cases {
			for k, v := range c.ExpectValues {
				if v == FromManifest {
					t.Errorf("%s: expect_values %s is still %q", c.ID, k, v)
				}
			}
			switch c.ID {
			case "a/label":
				if c.ExpectValues["cross_account_version"] != "4" || c.ExpectValues["set_context"] != "TRUE" {
					t.Errorf("account settings case: %v", c.ExpectValues)
				}
			case "e/label":
				if c.ExpectValues["mode"] != "SSE-KMS-WITH-SERVICE-ROLE" {
					t.Errorf("encryption case: %v", c.ExpectValues)
				}
			}
		}
	}
}

// TestAbacManifest: the spec 004 block decodes, places tables, and resolves role references
func TestAbacManifest(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/manifest.json"
	body := `{"run_id":"abc123","personas":{"abac_ar":"arn:aws:iam::1:role/ar"},
	  "tables":{"fin_orders":{"columns":[{"name":"order_id","type":"bigint"}],"rows":20,"regulated_column":"gdpr_note","domain":"finance"}},
	  "abac":{"tenant":"alpha","tables":{"alpha/curated":["fin_orders"]},
	    "attribute_roles":{"dept_ar/finance":"arn:aws:iam::1:role/lakehouse/abac/fin"},
	    "reconciler_function_arn":"arn:aws:lambda:us-east-1:1:function:r",
	    "mappings":{"dept_ng":{"method":"native_grant","session_tag_key":"Department","values":{"Finance":["finance"]},"zones":["curated"],"access":"read","require_session_tags":{"Employment":["Employee"]}}},
	    "tag_keys":{"domain":"lfv-domain","regulation":"lfv-reg-gdpr"}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.Tables["fin_orders"].Domain != "finance" || *m.Tables["fin_orders"].RegulatedColumn != "gdpr_note" {
		t.Errorf("table: %+v", m.Tables["fin_orders"])
	}
	if got := m.AbacNamespaceTables(); len(got["label:alpha/curated"]) != 1 {
		t.Errorf("placements: %v", got)
	}
	if m.Abac.Mappings["dept_ng"].RequireSessionTags["Employment"][0] != "Employee" || m.Abac.TagKeys.Domain != "lfv-domain" {
		t.Errorf("mappings: %+v", m.Abac)
	}
	for ref, want := range map[string]string{"dept_ar/finance": "arn:aws:iam::1:role/lakehouse/abac/fin", "abac_ar": "arn:aws:iam::1:role/ar"} {
		if got, err := m.RoleARN(ref); err != nil || got != want {
			t.Errorf("%s: %s %v", ref, got, err)
		}
	}
	if _, err := m.RoleARN("dept_ar/marketing"); err == nil || !strings.Contains(err.Error(), "stage 2") {
		t.Errorf("an unknown attribute role must say stage 2 creates them: %v", err)
	}
}
