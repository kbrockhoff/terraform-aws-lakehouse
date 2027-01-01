package matrix

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"

	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/predicate"
	"go.yaml.in/yaml/v3"
)

// Mode selects how the matrix runs: full mode attempts every case against fixtures, probe mode
// observes an existing deployment without changing it (FR-002).
type Mode string

const (
	Full  Mode = "full"
	Probe Mode = "probe"
)

// Style is the grant style a case targets. Both expands into one case per style.
type Style string

const (
	Label Style = "label"
	Named Style = "named"
	Both  Style = "both"
)

// Phase orders cases: static cases run in parallel, scenario cases mutate and revert one at a
// time, and boundary cases attempt invalid grants (FR-021).
type Phase string

const (
	Static   Phase = "static"
	Scenario Phase = "scenario"
	Boundary Phase = "boundary"
)

// Expect is the expected outcome of a case.
type Expect string

const (
	Allowed  Expect = "allowed"
	Denied   Expect = "denied"
	Rejected Expect = "rejected"
	// Absent means the call succeeds but the resource or the listed columns are not returned
	Absent Expect = "absent"
	// Inspect compares the persona's effective permissions instead of attempting the operation
	// (probe mode, FR-029)
	Inspect Expect = "inspect"
	// Match runs a check op and passes when the live settings match expect_values (spec 003)
	Match Expect = "match"
)

// Op is an operation a persona attempts.
type Op string

const (
	ListCatalogs    Op = "list_catalogs"
	ListDatabases   Op = "list_databases"
	GetDatabase     Op = "get_database"
	ListTables      Op = "list_tables"
	GetTable        Op = "get_table"
	Select          Op = "select"
	SelectColumns   Op = "select_columns"
	Count           Op = "count"
	Insert          Op = "insert"
	Update          Op = "update"
	Delete          Op = "delete"
	CreateTable     Op = "create_table"
	AlterTable      Op = "alter_table"
	DropTable       Op = "drop_table"
	Grant           Op = "grant"
	Revoke          Op = "revoke"
	AddLFTags       Op = "add_lf_tags"
	CreateLFTag     Op = "create_lf_tag"
	CreateFilter    Op = "create_filter"
	ListPermissions Op = "list_permissions"
	GetSettings     Op = "get_settings"
	PutSettings     Op = "put_settings"
	StorageRead     Op = "storage_read"
	// StorageWrite writes an object to table storage with the persona's own credentials, bypassing
	// Lake Formation (spec 003 FR-015)
	StorageWrite Op = "storage_write"

	// Check ops read account-wide settings and compare them with expect_values (spec 003 FR-020)
	AccountSettings        Op = "account_settings"
	CatalogEncryption      Op = "catalog_encryption"
	CatalogResourcePolicy  Op = "catalog_resource_policy"
	S3TablesCatalog        Op = "s3tables_catalog"
	IdentityCenter         Op = "identity_center"
	NoIAMAllowedPrincipals Op = "no_iam_allowed_principals"

	// Rule-boundary operations (FR-021): each attempts a grant the permission service must reject
	GrantColumnsWithWrite Op = "grant_columns_with_write"
	GrantExcludePartition Op = "grant_exclude_partition"
	CreateFilterMapColumn Op = "create_filter_map_column"

	// ABAC operations (spec 004 FR-017), full mode and label style only. Sessions carry the case's
	// session_tags, set by the persona's tag source (via).
	//
	// AssumeAttributeRole attempts sts:AssumeRole from the case's session into assume.role (an
	// attribute role or a persona's role), setting assume.tags
	AssumeAttributeRole Op = "assume_attribute_role"
	// InvokeReconcilerWait creates a table labeled for the session, waits until it is readable,
	// relabels it away, and waits until it is not, each within within_seconds (NFR Performance)
	InvokeReconcilerWait Op = "invoke_reconciler_wait"
	// AuditLookup reads the resource, then requires CloudTrail records of the read and of the
	// session's tagged AssumeRole within within_seconds (SLO Audit completeness)
	AuditLookup Op = "audit_lookup"
	// AbacEquivalence compares the tables and columns the session sees with what compare.persona
	// sees through compare.attribute_roles, given the same tags (expect: match)
	AbacEquivalence Op = "abac_equivalence"
	// AbacLatency compares the query planning time of the session with compare.persona's on the
	// same table (expect: match, within compare.max_delta_ms)
	AbacLatency Op = "abac_latency"
)

// AbacOps need the fixture's ABAC identities and run in full mode, label style only.
var AbacOps = []Op{AssumeAttributeRole, InvokeReconcilerWait, AuditLookup, AbacEquivalence, AbacLatency}

// matchOps measure something and pass when nothing is out of line (expect: match).
var matchOps = []Op{InvokeReconcilerWait, AuditLookup, AbacEquivalence, AbacLatency}

var readOps = []Op{
	ListCatalogs, ListDatabases, GetDatabase, ListTables, GetTable, Select, SelectColumns, Count,
	ListPermissions, GetSettings,
}

// CheckOps compare live settings with expectations instead of testing a persona's access.
var CheckOps = []Op{AccountSettings, CatalogEncryption, CatalogResourcePolicy, S3TablesCatalog, IdentityCenter, NoIAMAllowedPrincipals}

var writeOps = []Op{
	Insert, Update, Delete, CreateTable, AlterTable, DropTable, Grant, Revoke, AddLFTags,
	CreateLFTag, CreateFilter, PutSettings, GrantColumnsWithWrite, GrantExcludePartition,
	CreateFilterMapColumn, StorageWrite, InvokeReconcilerWait,
}

// QueryOps run through the query engine and need a workgroup.
var QueryOps = []Op{Select, SelectColumns, Count, Insert, Update, Delete}

// IsWrite reports whether op changes the target. Probe mode never attempts these (FR-027).
func (o Op) IsWrite() bool { return slices.Contains(writeOps, o) }

func (o Op) known() bool {
	return slices.Contains(readOps, o) || slices.Contains(writeOps, o) || slices.Contains(CheckOps, o) || o == StorageRead ||
		slices.Contains(AbacOps, o)
}

// isMatch reports whether op is evaluated with expect: match.
func (o Op) isMatch() bool { return slices.Contains(CheckOps, o) || slices.Contains(matchOps, o) }

// IsAbac reports whether op is one of the spec 004 ABAC operations.
func (o Op) IsAbac() bool { return slices.Contains(AbacOps, o) }

// Setup is a mutation the runner applies before one scenario case.
type Setup string

const (
	// RelabelColumnRestricted labels orders.amount restricted (FR-017)
	RelabelColumnRestricted Setup = "relabel_column_restricted"
	// RelabelTableRestricted labels the customers table restricted (FR-023)
	RelabelTableRestricted Setup = "relabel_table_restricted"
	// LateTable creates late_table after the grants exist (FR-013)
	LateTable Setup = "late_table"
	// AllRowsFilter grants reader_rows an all-rows filter on orders (FR-018)
	AllRowsFilter Setup = "all_rows_filter"
	// RevokeShare revokes the cross-account share's table grant and restores it (spec 003 FR-025)
	RevokeShare Setup = "revoke_share"
)

// Setups lists the known setup mutations.
var Setups = []Setup{RelabelColumnRestricted, RelabelTableRestricted, LateTable, AllRowsFilter, RevokeShare}

// Consumer is the only fixture capability a persona can require.
const Consumer = "consumer"

// Defaults are run-wide settings; zero values in the file take these defaults.
type Defaults struct {
	SettleSeconds int `yaml:"settle_seconds"`
	// ScenarioSettleSeconds is the wait after each scenario mutation before a negative check
	ScenarioSettleSeconds int   `yaml:"scenario_settle_seconds"`
	PositiveRetrySeconds  int   `yaml:"positive_retry_seconds"`
	QueryRowLimit         int   `yaml:"query_row_limit"`
	ScanCapBytes          int64 `yaml:"scan_cap_bytes"`
}

// Resource names what a case acts on. Full mode uses symbolic names that the fixture manifest
// resolves: Tenant (alpha, beta, gamma) maps to the label namespace <tenant>/<zone> and the
// named namespace n_<tenant>. Probe mode names catalogs, databases, and workgroups directly.
type Resource struct {
	Tenant  string   `yaml:"tenant,omitempty"`
	Zone    string   `yaml:"zone,omitempty"`
	Table   string   `yaml:"table,omitempty"`
	Columns []string `yaml:"columns,omitempty"`

	CatalogID string `yaml:"catalog_id,omitempty"`
	Database  string `yaml:"database,omitempty"`
	Workgroup string `yaml:"workgroup,omitempty"`
	// Via, in full mode, runs a label-style query through another style's workgroups. "named"
	// uses the named baseline's workgroups, which every persona reaches, so IAM does not refuse
	// the query before Lake Formation is consulted (plan.md D22).
	Via Style `yaml:"via,omitempty"`
	// Grantee is the persona key that grant and revoke cases target
	Grantee string `yaml:"grantee,omitempty"`
}

// Rows is the expected query result size and, in full mode only, the expected key values.
type Rows struct {
	Count     *int     `yaml:"count,omitempty"`
	KeyColumn string   `yaml:"key_column,omitempty"`
	Keys      []string `yaml:"keys,omitempty"`
}

// DeniedBy is the service expected to make a denial.
type DeniedBy string

// LakeFormation requires the denial to come from Lake Formation, not an IAM policy.
const LakeFormation DeniedBy = "lake_formation"

// Case is one operation a persona attempts, with its expected outcome.
type Case struct {
	ID       string   `yaml:"id"`
	Style    Style    `yaml:"style"`
	Phase    Phase    `yaml:"phase"`
	Op       Op       `yaml:"op"`
	Resource Resource `yaml:"resource"`
	Expect   Expect   `yaml:"expect"`

	ExpectColumns     []string `yaml:"expect_columns,omitempty"`
	AbsentColumns     []string `yaml:"absent_columns,omitempty"`
	ExpectPermissions []string `yaml:"expect_permissions,omitempty"`
	// ExpectValues are the settings a check op compares (expect: match). In full mode a value of
	// "manifest" takes the fixture's expected value instead.
	ExpectValues map[string]string    `yaml:"expect_values,omitempty"`
	ExpectRows   *Rows                `yaml:"expect_rows,omitempty"`
	RowPredicate *predicate.Predicate `yaml:"row_predicate,omitempty"`
	MaxRows      *int                 `yaml:"max_rows,omitempty"`

	// Setup names a mutation the runner applies before the case and reverts after it (full
	// mode, phase scenario only)
	Setup Setup `yaml:"setup,omitempty"`

	// DeniedBy names the service a denial must come from. lake_formation fails a denial that IAM
	// made before Lake Formation was consulted.
	DeniedBy DeniedBy `yaml:"denied_by,omitempty"`

	// SessionTags are the session tags the persona's tag source (persona via) sets when it assumes
	// the persona's role; a different set is a different session (spec 004)
	SessionTags map[string]string `yaml:"session_tags,omitempty"`
	// AttributeRole, "<mapping>/<label value>", chains the tagged session into that attribute role
	// and runs the operation as it
	AttributeRole string `yaml:"attribute_role,omitempty"`
	// Assume is what assume_attribute_role attempts
	Assume *Assume `yaml:"assume,omitempty"`
	// Compare is the other side of abac_equivalence and abac_latency
	Compare *Compare `yaml:"compare,omitempty"`
	// Relabel names the domain values invoke_reconciler_wait labels its table with: From must
	// reach the session, To must not
	Relabel *Relabel `yaml:"relabel,omitempty"`
	// WithinSeconds bounds how long the case waits for its expected outcome: the positive retry
	// window, or the SLO of invoke_reconciler_wait and audit_lookup
	WithinSeconds int `yaml:"within_seconds,omitempty"`

	// Rule cites the documented permission rule the expectation encodes
	Rule string `yaml:"rule,omitempty"`
	Note string `yaml:"note,omitempty"`
}

// Assume is a role assumption attempt: Role is an attribute role ("<mapping>/<label value>") or a
// persona key, and Tags are the session tags the attempt sets.
type Assume struct {
	Role string            `yaml:"role"`
	Tags map[string]string `yaml:"tags,omitempty"`
}

// Compare names the identity an ABAC comparison measures against: a persona key, with the
// attribute roles it chains into (abac_equivalence) or the largest allowed difference
// (abac_latency).
type Compare struct {
	Persona        string   `yaml:"persona"`
	AttributeRoles []string `yaml:"attribute_roles,omitempty"`
	MaxDeltaMillis int      `yaml:"max_delta_ms,omitempty"`
}

// Relabel is the domain change of a re-derivation case.
type Relabel struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// Persona is one identity under test.
type Persona struct {
	Key string `yaml:"key"`
	// Via is the persona key of a tag source: the runner assumes it, and it assumes this persona
	// with each case's session_tags, as a federation provider would (spec 004, full mode)
	Via string `yaml:"via,omitempty"`
	// Requires names a fixture capability the persona needs. "consumer" personas run only when
	// the fixture has a consumer account (spec 003); otherwise they are skipped.
	Requires string `yaml:"requires,omitempty"`
	// RoleARN is required in probe mode; full mode resolves it from the manifest
	RoleARN string `yaml:"role_arn,omitempty"`
	Cases   []Case `yaml:"cases"`
}

// Matrix is the declared expectation set (FR-026).
type Matrix struct {
	Mode     Mode      `yaml:"mode"`
	Defaults Defaults  `yaml:"defaults"`
	Personas []Persona `yaml:"personas"`
}

// Load reads, defaults, and validates a matrix file. Unknown fields are errors, so a typo never
// silently drops an expectation.
func Load(path string) (*Matrix, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- reads a file the operator names on the command line
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse decodes and validates matrix YAML.
func Parse(b []byte) (*Matrix, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var m Matrix
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("decode matrix: %w", err)
	}
	m.applyDefaults()
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *Matrix) applyDefaults() {
	d := &m.Defaults
	if d.SettleSeconds == 0 {
		d.SettleSeconds = 120
	}
	if d.ScenarioSettleSeconds == 0 {
		d.ScenarioSettleSeconds = 30
	}
	if d.PositiveRetrySeconds == 0 {
		d.PositiveRetrySeconds = 120
	}
	if d.QueryRowLimit == 0 {
		d.QueryRowLimit = 10
	}
	if d.ScanCapBytes == 0 {
		d.ScanCapBytes = 1 << 30
	}
	for i := range m.Personas {
		for j := range m.Personas[i].Cases {
			c := &m.Personas[i].Cases[j]
			if c.Style == "" {
				c.Style = Both
			}
			if c.Phase == "" {
				c.Phase = Static
			}
			if m.Mode == Full && c.Resource.Tenant != "" && c.Resource.Zone == "" {
				c.Resource.Zone = "curated"
			}
		}
	}
}

// keyPattern limits persona keys to characters that are safe in STS session names, file names,
// and the detect overlay command
var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Validate checks every rule that keeps a matrix meaningful and, in probe mode, harmless.
func (m *Matrix) Validate() error {
	var errs []error
	if m.Mode != Full && m.Mode != Probe {
		errs = append(errs, fmt.Errorf("mode must be full or probe, got %q", m.Mode))
	}
	if len(m.Personas) == 0 {
		errs = append(errs, errors.New("matrix has no personas"))
	}
	ids := map[string]bool{}
	keys := map[string]bool{}
	for _, p := range m.Personas {
		if p.Key == "" {
			errs = append(errs, errors.New("persona with empty key"))
		} else if !keyPattern.MatchString(p.Key) {
			errs = append(errs, fmt.Errorf("persona key %q must match %s", p.Key, keyPattern))
		}
		if keys[p.Key] {
			errs = append(errs, fmt.Errorf("duplicate persona %q", p.Key))
		}
		keys[p.Key] = true
		if m.Mode == Probe && p.RoleARN == "" {
			errs = append(errs, fmt.Errorf("persona %s: role_arn is required in probe mode", p.Key))
		}
		if m.Mode == Full && p.RoleARN != "" {
			errs = append(errs, fmt.Errorf("persona %s: role_arn comes from the manifest in full mode", p.Key))
		}
		if p.Requires != "" && (p.Requires != Consumer || m.Mode != Full) {
			errs = append(errs, fmt.Errorf("persona %s: requires must be %q, in full mode", p.Key, Consumer))
		}
		if p.Via != "" && (m.Mode != Full || !keyPattern.MatchString(p.Via) || p.Via == p.Key) {
			errs = append(errs, fmt.Errorf("persona %s: via must name another persona key, in full mode", p.Key))
		}
		for _, c := range p.Cases {
			if ids[c.ID] {
				errs = append(errs, fmt.Errorf("duplicate case id %q", c.ID))
			}
			ids[c.ID] = true
			for _, err := range m.validateCase(p, c) {
				errs = append(errs, fmt.Errorf("persona %s case %s: %w", p.Key, c.ID, err))
			}
		}
	}
	return errors.Join(errs...)
}

func (m *Matrix) validateCase(p Persona, c Case) []error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if c.ID == "" {
		add("empty id")
	}
	if !c.Op.known() {
		add("unknown op %q", c.Op)
	}
	if !slices.Contains([]Style{Label, Named, Both}, c.Style) {
		add("unknown style %q", c.Style)
	}
	if !slices.Contains([]Phase{Static, Scenario, Boundary}, c.Phase) {
		add("unknown phase %q", c.Phase)
	}
	if !slices.Contains([]Expect{Allowed, Denied, Rejected, Absent, Inspect, Match}, c.Expect) {
		add("unknown expect %q", c.Expect)
	}
	if c.Op.isMatch() != (c.Expect == Match) {
		add("expect match is for check ops (%v) and %v, and check ops need expect: match", CheckOps, matchOps)
	}
	errs = append(errs, m.validateAbac(p, c)...)
	if len(c.ExpectValues) > 0 && c.Expect != Match {
		add("expect_values needs expect: match")
	}
	if slices.Contains(CheckOps, c.Op) && m.Mode == Full && c.Style != Label {
		add("check ops read account-wide settings once; use style: label")
	}
	if c.Expect == Absent && len(c.AbsentColumns) == 0 && !slices.Contains([]Op{ListCatalogs, ListDatabases, ListTables}, c.Op) {
		add("expect absent needs absent_columns, or a list op")
	}
	if c.Setup != "" {
		if !slices.Contains(Setups, c.Setup) {
			add("unknown setup %q", c.Setup)
		}
		if c.Phase != Scenario {
			add("a setup case needs phase: scenario")
		}
	}
	if c.DeniedBy != "" {
		if c.DeniedBy != LakeFormation {
			add("unknown denied_by %q", c.DeniedBy)
		}
		if c.Expect != Denied {
			add("denied_by needs expect: denied")
		}
		if c.Op == StorageRead || c.Op == StorageWrite {
			add("denied_by does not apply to %s, which bypasses Lake Formation", c.Op)
		}
	}
	if c.RowPredicate != nil {
		if err := c.RowPredicate.Validate(); err != nil {
			add("row_predicate: %w", err)
		}
	}
	switch m.Mode {
	case Probe:
		if c.Op.IsWrite() && c.Expect != Inspect {
			add("probe mode never attempts %s; use expect: inspect (FR-027, FR-029)", c.Op)
		}
		if c.Phase != Static {
			add("probe mode runs static cases only")
		}
		if c.ExpectRows != nil && len(c.ExpectRows.Keys) > 0 {
			add("probe mode cannot declare row key values (FR-030)")
		}
		if c.Expect == Inspect && len(c.ExpectPermissions) == 0 {
			add("expect inspect needs expect_permissions")
		}
		if c.Op != GetSettings && c.Op != ListCatalogs && c.Op != AccountSettings && c.Op != CatalogEncryption && c.Op != CatalogResourcePolicy && c.Op != S3TablesCatalog && c.Op != IdentityCenter && (c.Resource.CatalogID == "" || c.Resource.Database == "") {
			add("probe resources need catalog_id and database")
		}
		if slices.Contains(QueryOps, c.Op) && c.Expect != Inspect && c.Resource.Workgroup == "" {
			add("probe query cases need a workgroup")
		}
	case Full:
		if c.Expect == Inspect {
			add("expect inspect is for probe mode; full mode attempts the operation")
		}
		if c.Resource.CatalogID != "" || c.Resource.Database != "" || c.Resource.Workgroup != "" {
			add("full mode resources use symbolic tenant names, not catalog_id, database, or workgroup")
		}
		if c.Resource.Tenant == Consumer && c.Style != Label {
			add("tenant consumer is the consumer's resource link; use style: label")
		}
		if c.Style == Named && c.Resource.Zone != "" && c.Resource.Zone != "curated" {
			add("the named baseline mirrors curated namespaces only")
		}
		if c.Resource.Via != "" && (c.Resource.Via != Named || c.Style != Label || !slices.Contains(QueryOps, c.Op)) {
			add("via: named applies only to label-style query cases")
		}
	}
	if m.Mode == Probe && c.Resource.Via != "" {
		add("via is for full mode; probe cases name their workgroup")
	}
	return errs
}

// attributeRolePattern is "<mapping>/<label value>"
var attributeRolePattern = regexp.MustCompile(`^[A-Za-z0-9_+=,.@-]{1,64}/[a-z0-9_-]+$`)

// validateAbac checks the spec 004 fields: they need full mode, label style, and for session tags a
// tag source.
func (m *Matrix) validateAbac(p Persona, c Case) []error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	abac := slices.Contains(AbacOps, c.Op) || len(c.SessionTags) > 0 || c.AttributeRole != "" || p.Via != ""
	if !abac {
		if c.Assume != nil || c.Compare != nil || c.Relabel != nil {
			add("assume and compare belong to ABAC ops (%v)", AbacOps)
		}
		if c.WithinSeconds < 0 || c.WithinSeconds > 900 {
			add("within_seconds must be 0 to 900")
		}
		return errs
	}
	if m.Mode != Full || c.Style != Label {
		add("ABAC cases run in full mode with style: label")
	}
	if len(c.SessionTags) > 0 && p.Via == "" {
		add("session_tags need a persona with via (the tag source)")
	}
	if c.AttributeRole != "" && !attributeRolePattern.MatchString(c.AttributeRole) {
		add("attribute_role must be <mapping>/<label value>, got %q", c.AttributeRole)
	}
	if c.WithinSeconds < 0 || c.WithinSeconds > 900 {
		add("within_seconds must be 0 to 900")
	}
	if (c.Assume != nil) != (c.Op == AssumeAttributeRole) {
		add("assume is required by, and only for, %s", AssumeAttributeRole)
	}
	if c.Assume != nil && c.Assume.Role == "" {
		add("assume.role is required")
	}
	if (c.Relabel != nil) != (c.Op == InvokeReconcilerWait) {
		add("relabel is required by, and only for, %s", InvokeReconcilerWait)
	}
	if (c.Compare != nil) != (c.Op == AbacEquivalence || c.Op == AbacLatency) {
		add("compare is required by, and only for, %s and %s", AbacEquivalence, AbacLatency)
	}
	switch c.Op {
	case AssumeAttributeRole:
		if c.Expect != Allowed && c.Expect != Denied {
			add("%s expects allowed or denied", c.Op)
		}
	case InvokeReconcilerWait:
		if c.Phase != Scenario || c.Resource.Table == "" || c.Relabel == nil || c.Relabel.From == "" || c.Relabel.To == "" || c.Relabel.From == c.Relabel.To {
			add("%s runs in phase scenario on a named table, with relabel from and to (different domains)", c.Op)
		}
	case AuditLookup:
		if c.Resource.Table == "" {
			add("%s needs a named table to read", c.Op)
		}
	case AbacEquivalence:
		if c.Compare != nil && (c.Compare.Persona == "" || len(c.Compare.AttributeRoles) == 0) {
			add("%s needs compare.persona and compare.attribute_roles", c.Op)
		}
	case AbacLatency:
		if c.Compare != nil && (c.Compare.Persona == "" || c.Compare.MaxDeltaMillis <= 0 || c.Resource.Table == "") {
			add("%s needs compare.persona, compare.max_delta_ms, and a named table", c.Op)
		}
	}
	if c.Compare != nil {
		for _, r := range c.Compare.AttributeRoles {
			if !attributeRolePattern.MatchString(r) {
				add("compare.attribute_roles entries must be <mapping>/<label value>, got %q", r)
			}
		}
	}
	return errs
}

// Instance is one case bound to one style. Cases with style both expand into two instances.
type Instance struct {
	ID      string
	Persona Persona
	Case    Case
	Style   Style
}

// Expand returns every case instance, label before named, in file order.
func (m *Matrix) Expand() []Instance {
	var out []Instance
	for _, p := range m.Personas {
		for _, c := range p.Cases {
			styles := []Style{c.Style}
			if c.Style == Both {
				styles = []Style{Label, Named}
			}
			if m.Mode == Probe {
				styles = []Style{c.Style}
			}
			for _, s := range styles {
				id := c.ID
				if c.Style == Both && m.Mode == Full {
					id = c.ID + "/" + string(s)
				}
				out = append(out, Instance{ID: id, Persona: p, Case: c, Style: s})
			}
		}
	}
	return out
}

// WithoutUnmet returns the matrix without personas whose required capability the fixture lacks,
// and the keys it dropped. have reports whether a capability is available.
func (m *Matrix) WithoutUnmet(have func(string) bool) (*Matrix, []string) {
	out := *m
	out.Personas = nil
	var dropped []string
	for _, p := range m.Personas {
		if p.Requires != "" && !have(p.Requires) {
			dropped = append(dropped, p.Key)
			continue
		}
		out.Personas = append(out.Personas, p)
	}
	return &out, dropped
}
