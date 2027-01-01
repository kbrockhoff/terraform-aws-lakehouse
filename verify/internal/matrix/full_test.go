package matrix

import (
	"slices"
	"testing"
)

// TestFullMatrixCoverage guards the checked-in full-mode matrix: every persona in FR-009 to
// FR-020 has a positive and a negative case in each grant style, every FR-021 rule boundary is
// attempted, and every persona tries the storage bypass (FR-022).
func TestFullMatrixCoverage(t *testing.T) {
	m, err := Load("../../matrix/full.yaml")
	if err != nil {
		t.Fatal(err)
	}
	personas := []string{
		"admin", "roadmin", "meta_reader", "meta_writer", "reader_multi", "reader_single",
		"writer_multi", "writer_single", "reader_cols", "reader_rows", "reader_cells", "control",
	}
	type key struct {
		persona string
		style   Style
	}
	positive, negative := map[key]bool{}, map[key]bool{}
	storage := map[string]bool{}
	ops := map[Op]bool{}
	for _, inst := range m.Expand() {
		k := key{inst.Persona.Key, inst.Style}
		switch inst.Case.Expect {
		case Allowed:
			positive[k] = true
		case Denied, Absent, Rejected:
			negative[k] = true
		}
		if inst.Case.Op == StorageRead && inst.Case.Expect == Denied {
			storage[inst.Persona.Key] = true
		}
		ops[inst.Case.Op] = true
	}
	for _, p := range personas {
		for _, s := range []Style{Label, Named} {
			if p != "control" && !positive[key{p, s}] {
				t.Errorf("%s has no positive %s case", p, s)
			}
			if !negative[key{p, s}] {
				t.Errorf("%s has no negative %s case", p, s)
			}
		}
		if !storage[p] {
			t.Errorf("%s has no storage bypass case", p)
		}
	}
	for _, op := range []Op{GrantColumnsWithWrite, GrantExcludePartition, CreateFilterMapColumn} {
		if !ops[op] {
			t.Errorf("rule boundary %s is not attempted", op)
		}
	}
	// Spec 003: the direct-storage deny and the account settings checks (FR-020 cases 1 to 5)
	for _, op := range append([]Op{StorageWrite}, CheckOps...) {
		if !ops[op] {
			t.Errorf("spec 003 op %s is not attempted", op)
		}
	}
	// bypass holds direct storage permissions and no grant; it has only label-style denials
	if !negative[key{"bypass", Label}] || !storage["bypass"] {
		t.Error("bypass needs a label-style storage denial")
	}
	// consumer runs in the consumer account through a resource link (spec 003 FR-020 cases 6-10)
	consumer := slices.IndexFunc(m.Personas, func(p Persona) bool { return p.Key == "consumer" })
	if consumer < 0 || m.Personas[consumer].Requires != Consumer || !positive[key{"consumer", Label}] || !negative[key{"consumer", Label}] {
		t.Error("consumer needs requires: consumer and label-style positive and negative cases")
	}
	abac := []string{"abac_idp", "abac_ar", "abac_ng", "abac_other"}
	for _, p := range m.Personas {
		if !slices.Contains(personas, p.Key) && !slices.Contains(abac, p.Key) && p.Key != "bypass" && p.Key != "consumer" {
			t.Errorf("unexpected persona %s; personas must exist in the fixture manifest", p.Key)
		}
	}
}

// TestFullMatrixAbacCoverage guards spec 004 FR-017: each of the nine cases runs for both methods,
// with the equivalence, re-derivation, audit, latency, required-tag, row-filter, and
// describe-only cases (T052, T072, T079).
func TestFullMatrixAbacCoverage(t *testing.T) {
	m, err := Load("../../matrix/full.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]Case{}
	ops := map[Op]bool{}
	for _, p := range m.Personas {
		for _, c := range p.Cases {
			ids[c.ID] = c
			ops[c.Op] = true
		}
	}
	for _, method := range []string{"ar", "ng"} {
		for _, suffix := range []string{
			"finance-reads", "finance-no-operations", "finance-no-marketing", "finance-lists-no-operations", // 1
			"finops-finance", "finops-no-marketing", // 2
			"tag-unmapped-before", "tag-unmapped-after", "tag-switch-finance", "tag-switch-finops", "tag-switch-back", // 3
			"missing-tag", "tag-case", // 4
			"other-tenant",                                         // 5
			"restricted-column", "regulated-column", "select-star", // 6
			"self-tag",                                // 7
			"insert", "alter", "add-lf-tags", "grant", // 8
			"audit", "latency",
		} {
			id := "abac-" + method + "-" + suffix
			c, ok := ids[id]
			if !ok {
				t.Errorf("missing %s", id)
				continue
			}
			if c.Rule == "" {
				t.Errorf("%s has no rule", id)
			}
		}
	}
	for _, id := range []string{
		"abac-other-native", "abac-other-attribute-role", "abac-other-chained-tag", // 9
		"abac-equivalence-finance", "abac-equivalence-finops", "abac-ng-rederive",
		"abac-ng-no-employment", "abac-ng-contractor", "abac-ng-self-tag-employee-id", "abac-ng-self-tag-employment", // T072
		"abac-idp-eligibility-session-tag", "abac-ng-rows-e1", "abac-ng-rows-no-employee-id", "abac-ng-rows-no-column", // T079
		"abac-ar-describe-lists", "abac-ar-describe-no-select",
	} {
		if _, ok := ids[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
	for _, op := range AbacOps {
		if !ops[op] {
			t.Errorf("ABAC op %s is not attempted", op)
		}
	}
	// Scenario order is file order: each tag-switch session follows the one before it
	order := []string{"abac-ng-tag-switch-finance", "abac-ng-tag-switch-finops", "abac-ng-tag-switch-back"}
	var seen []string
	for _, inst := range m.Expand() {
		if slices.Contains(order, inst.ID) {
			if inst.Case.Phase != Scenario {
				t.Errorf("%s must run in the scenario phase", inst.ID)
			}
			seen = append(seen, inst.ID)
		}
	}
	if !slices.Equal(seen, order) {
		t.Errorf("tag switch order %v, want %v", seen, order)
	}
}

func TestProbeExampleIsValid(t *testing.T) {
	m, err := Load("../../matrix/probe.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if m.Mode != Probe {
		t.Errorf("mode %s", m.Mode)
	}
}
