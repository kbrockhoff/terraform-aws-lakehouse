package matrix

import (
	"strings"
	"testing"
)

func TestLoadFullDefaultsAndExpand(t *testing.T) {
	m, err := Load("testdata/full_valid.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if m.Defaults.SettleSeconds != 120 || m.Defaults.QueryRowLimit != 10 || m.Defaults.ScanCapBytes != 1<<30 {
		t.Errorf("defaults not applied: %+v", m.Defaults)
	}
	c := m.Personas[0].Cases[0]
	if c.Style != Both || c.Phase != Static || c.Resource.Zone != "curated" {
		t.Errorf("case defaults not applied: %+v", c)
	}
	inst := m.Expand()
	var ids []string
	for _, i := range inst {
		ids = append(ids, i.ID)
	}
	want := "rs-select-orders/label,rs-select-orders/named,rs-select-gamma/label,rs-select-gamma/named,rs-relabel,abac-ar-finance,abac-ar-self-tag"
	if got := strings.Join(ids, ","); got != want {
		t.Errorf("expand: got %s, want %s", got, want)
	}
	ar := m.Personas[len(m.Personas)-1]
	if ar.Via != "abac_idp" || ar.Cases[0].SessionTags["Department"] != "Finance" || ar.Cases[0].AttributeRole != "dept_ar/finance" ||
		ar.Cases[1].Assume == nil || ar.Cases[1].Assume.Tags["Department"] != "Finance" {
		t.Errorf("ABAC fields not decoded: %+v", ar)
	}
}

func TestLoadProbe(t *testing.T) {
	m, err := Load("testdata/probe_valid.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if m.Defaults.ScanCapBytes != 1048576 {
		t.Errorf("explicit default overridden: %d", m.Defaults.ScanCapBytes)
	}
	if n := len(m.Expand()); n != 2 {
		t.Errorf("probe cases do not expand by style: got %d", n)
	}
}

func TestInvalid(t *testing.T) {
	cases := []struct {
		name, yaml, want string
	}{
		{"unknown field", "mode: full\npersonas:\n  - key: a\n    cases:\n      - id: x\n        op: select\n        expct: allowed\n", "field expct not found"},
		{"unknown op", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: truncate, resource: {tenant: alpha}, expect: denied}\n", `unknown op "truncate"`},
		{"duplicate id", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: alpha, table: t}, expect: denied}\n      - {id: x, op: count, resource: {tenant: alpha, table: t}, expect: denied}\n", `duplicate case id "x"`},
		{"probe write", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, op: insert, resource: {catalog_id: c, database: d, table: t, workgroup: w}, expect: denied}\n", "probe mode never attempts insert"},
		{"probe row values", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, op: select, resource: {catalog_id: c, database: d, table: t, workgroup: w}, expect: allowed, expect_rows: {keys: [\"1\"]}}\n", "cannot declare row key values"},
		{"probe without role", "mode: probe\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: get_table, resource: {catalog_id: c, database: d, table: t}, expect: allowed}\n", "role_arn is required"},
		{"probe scenario", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, phase: scenario, op: get_table, resource: {catalog_id: c, database: d, table: t}, expect: allowed}\n", "static cases only"},
		{"full inspect", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: insert, resource: {tenant: alpha, table: t}, expect: inspect, expect_permissions: [INSERT]}\n", "expect inspect is for probe mode"},
		{"full with role", "mode: full\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, op: get_table, resource: {tenant: alpha, table: t}, expect: allowed}\n", "comes from the manifest"},
		{"bad predicate", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: alpha, table: t}, expect: allowed, row_predicate: {column: r, op: like, values: [a]}}\n", "unknown predicate op"},
		{"absent without columns", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: alpha, table: t}, expect: absent}\n", "needs absent_columns"},
		{"bad mode", "mode: chaos\npersonas:\n  - key: a\n    cases: []\n", "mode must be full or probe"},
		{"unsafe persona key", "mode: full\npersonas:\n  - key: \"a; rm -rf x\"\n    cases: []\n", "must match"},
		{"path in persona key", "mode: full\npersonas:\n  - key: ../a\n    cases: []\n", "must match"},
		{"denied_by without denial", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: alpha, table: t}, expect: allowed, denied_by: lake_formation}\n", "denied_by needs expect: denied"},
		{"denied_by on storage_read", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: storage_read, resource: {tenant: alpha, table: t}, expect: denied, denied_by: lake_formation}\n", "does not apply to storage_read"},
		{"unknown denied_by", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: alpha, table: t}, expect: denied, denied_by: iam}\n", `unknown denied_by "iam"`},
		{"via on both styles", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: gamma, table: t, via: named}, expect: denied}\n", "applies only to label-style query cases"},
		{"via on a catalog op", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: get_table, resource: {tenant: gamma, table: t, via: named}, expect: denied}\n", "applies only to label-style query cases"},
		{"via in probe mode", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, op: select, resource: {catalog_id: c, database: d, table: t, workgroup: w, via: named}, expect: denied}\n", "via is for full mode"},
		// Spec 003 check ops and direct storage writes
		{"check op without match", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: account_settings, expect: allowed}\n", "check ops need expect: match"},
		{"match on an access op", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: alpha, table: t}, expect: match}\n", "expect match is for check ops"},
		{"expect_values without match", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: select, resource: {tenant: alpha, table: t}, expect: denied, expect_values: {mode: SSE-KMS}}\n", "expect_values needs expect: match"},
		{"check op on both styles", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: catalog_encryption, expect: match}\n", "use style: label"},
		{"denied_by on storage_write", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: storage_write, resource: {tenant: alpha, table: t}, expect: denied, denied_by: lake_formation}\n", "does not apply to storage_write"},
		{"probe IAM_ALLOWED_PRINCIPALS check without a database", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, op: no_iam_allowed_principals, expect: match}\n", "probe resources need catalog_id and database"},
		{"unknown requirement", "mode: full\npersonas:\n  - key: a\n    requires: partner\n    cases: []\n", "requires must be \"consumer\""},
		{"requires in probe mode", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    requires: consumer\n    cases: []\n", "requires must be \"consumer\""},
		// Spec 004 ABAC cases (T053)
		{"session tags without a tag source", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, session_tags: {Department: Finance}, op: count, resource: {tenant: alpha, table: t}, expect: denied}\n", "session_tags need a persona with via"},
		{"ABAC case on both styles", "mode: full\npersonas:\n  - key: a\n    via: idp\n    cases:\n      - {id: x, session_tags: {Department: Finance}, op: count, resource: {tenant: alpha, table: t}, expect: denied}\n", "style: label"},
		{"persona via in probe mode", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    via: idp\n    cases: []\n", "via must name another persona key"},
		{"via naming itself", "mode: full\npersonas:\n  - key: a\n    via: a\n    cases: []\n", "via must name another persona key"},
		{"bad attribute role", "mode: full\npersonas:\n  - key: a\n    via: idp\n    cases:\n      - {id: x, style: label, attribute_role: finance, op: count, resource: {tenant: alpha, table: t}, expect: denied}\n", "attribute_role must be <mapping>/<label value>"},
		{"assume without role", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: assume_attribute_role, assume: {tags: {A: b}}, expect: denied}\n", "assume.role is required"},
		{"assume missing", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: assume_attribute_role, expect: denied}\n", "assume is required by"},
		{"assume expects absent", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: assume_attribute_role, assume: {role: r}, expect: absent}\n", "expects allowed or denied"},
		{"assume on another op", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: count, resource: {tenant: alpha, table: t}, assume: {role: r}, expect: denied}\n", "assume and compare belong to ABAC ops"},
		{"rederive without relabel", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, phase: scenario, op: invoke_reconciler_wait, resource: {tenant: alpha, table: t}, expect: match}\n", "relabel from and to"},
		{"rederive in the static phase", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: invoke_reconciler_wait, resource: {tenant: alpha, table: t}, relabel: {from: a, to: b}, expect: match}\n", "runs in phase scenario"},
		{"rederive expecting allowed", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, phase: scenario, op: invoke_reconciler_wait, resource: {tenant: alpha, table: t}, relabel: {from: a, to: b}, expect: allowed}\n", "expect match is for check ops"},
		{"equivalence without roles", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: abac_equivalence, resource: {tenant: alpha}, compare: {persona: b}, expect: match}\n", "needs compare.persona and compare.attribute_roles"},
		{"latency without a bound", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, style: label, op: abac_latency, resource: {tenant: alpha, table: t}, compare: {persona: b}, expect: match}\n", "compare.max_delta_ms"},
		{"within_seconds too long", "mode: full\npersonas:\n  - key: a\n    cases:\n      - {id: x, op: count, resource: {tenant: alpha, table: t}, expect: allowed, within_seconds: 3600}\n", "within_seconds must be 0 to 900"},
		{"ABAC op in probe mode", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, style: label, op: audit_lookup, resource: {catalog_id: c, database: d, table: t}, expect: match}\n", "ABAC cases run in full mode"},
		{"probe storage_write", "mode: probe\npersonas:\n  - key: a\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: x, op: storage_write, resource: {catalog_id: c, database: d, table: t}, expect: denied}\n", "probe mode never attempts storage_write"},
	}
	for _, c := range cases {
		_, err := Parse([]byte(c.yaml))
		if err == nil {
			t.Errorf("%s: want error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not contain %q", c.name, err, c.want)
		}
	}
}

func TestIsWrite(t *testing.T) {
	for _, o := range []Op{Insert, Grant, PutSettings, DropTable, StorageWrite} {
		if !o.IsWrite() {
			t.Errorf("%s must be a write", o)
		}
	}
	for _, o := range []Op{Select, GetSettings, ListPermissions, StorageRead, AccountSettings, CatalogEncryption, CatalogResourcePolicy, NoIAMAllowedPrincipals} {
		if o.IsWrite() {
			t.Errorf("%s must not be a write", o)
		}
	}
}

// TestCheckOpsValid checks that check ops parse in both modes; probe check cases need no
// catalog or database.
func TestCheckOpsValid(t *testing.T) {
	for _, y := range []string{
		"mode: full\npersonas:\n  - key: admin\n    cases:\n      - {id: s, style: label, op: account_settings, expect: match, expect_values: {cross_account_version: manifest}}\n      - {id: r, style: label, op: catalog_resource_policy, expect: match}\n",
		"mode: probe\npersonas:\n  - key: admin\n    role_arn: arn:aws:iam::1:role/a\n    cases:\n      - {id: e, op: catalog_encryption, expect: match, expect_values: {mode: SSE-KMS-WITH-SERVICE-ROLE}}\n      - {id: i, op: no_iam_allowed_principals, resource: {catalog_id: c, database: d}, expect: match}\n",
	} {
		if _, err := Parse([]byte(y)); err != nil {
			t.Errorf("valid check ops rejected: %v", err)
		}
	}
}

// TestWithoutUnmet checks that consumer personas drop out when the fixture has no consumer.
func TestWithoutUnmet(t *testing.T) {
	m, err := Parse([]byte("mode: full\npersonas:\n  - key: admin\n    cases: []\n  - key: consumer\n    requires: consumer\n    cases: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	kept, dropped := m.WithoutUnmet(func(string) bool { return false })
	if len(kept.Personas) != 1 || kept.Personas[0].Key != "admin" || len(dropped) != 1 || dropped[0] != "consumer" {
		t.Errorf("without consumer: kept %v, dropped %v", kept.Personas, dropped)
	}
	if kept, dropped := m.WithoutUnmet(func(c string) bool { return c == Consumer }); len(kept.Personas) != 2 || len(dropped) != 0 {
		t.Errorf("with consumer: kept %d, dropped %v", len(kept.Personas), dropped)
	}
	if len(m.Personas) != 2 {
		t.Error("the original matrix must not change")
	}
}
