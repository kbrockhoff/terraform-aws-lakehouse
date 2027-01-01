package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cttypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/lakeformation"
	lftypes "github.com/aws/aws-sdk-go-v2/service/lakeformation/types"

	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/classify"
	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/identity"
	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/manifest"
	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/matrix"
	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/ops"
)

// CloudTrailAPI is the CloudTrail subset the audit_lookup op needs.
type CloudTrailAPI interface {
	LookupEvents(ctx context.Context, in *cloudtrail.LookupEventsInput, optFns ...func(*cloudtrail.Options)) (*cloudtrail.LookupEventsOutput, error)
}

// SLO defaults for the ABAC ops (spec 004 NFR Performance, SLO Audit completeness)
const (
	rederiveWithin = 5 * time.Minute
	rederivePoll   = 15 * time.Second
	auditWithin    = 15 * time.Minute
	auditPoll      = 30 * time.Second
	latencySamples = 3
)

// sleepFn waits between polls; tests replace it.
var sleepFn = sleep

// caseSession returns the clients and config a case runs as. A persona with a tag source (via)
// is assumed from it with the case's session tags, and attribute_role chains on from there; any
// other persona is its plain role session (spec 004 T050).
func (r *Runner) caseSession(ctx context.Context, inst matrix.Instance, roleARN string) (*ops.Clients, aws.Config, error) {
	cfg, key, err := r.taggedSession(ctx, inst.Persona, roleARN, inst.Case.SessionTags, inst.ID)
	if err != nil {
		return nil, aws.Config{}, err
	}
	if ar := inst.Case.AttributeRole; ar != "" {
		arn, err := r.Manifest.RoleARN(ar)
		if err != nil {
			return nil, aws.Config{}, err
		}
		key += "#" + ar
		if cfg, err = r.Assumer.ChainToAttributeRole(ctx, key, cfg, arn, inst.Persona.Key); err != nil {
			return nil, aws.Config{}, fmt.Errorf("chain to attribute role %s: %w", ar, err)
		}
	}
	return r.clientsFor(key, cfg), cfg, nil
}

// taggedSession assumes the persona from its tag source with tags. Each case gets its own session
// (scope is the case instance ID), so a case about "the next session" never reuses an earlier
// one (FR-010).
func (r *Runner) taggedSession(ctx context.Context, p matrix.Persona, roleARN string, tags map[string]string, scope string) (aws.Config, string, error) {
	if p.Via == "" {
		cfg, err := r.Assumer.Config(ctx, p.Key, roleARN)
		return cfg, p.Key, err
	}
	viaARN, err := r.Manifest.RoleARN(p.Via)
	if err != nil {
		return aws.Config{}, "", fmt.Errorf("tag source: %w", err)
	}
	via, err := r.Assumer.Config(ctx, p.Via, viaARN)
	if err != nil {
		return aws.Config{}, "", err
	}
	key := p.Key + "#" + identity.TagsKey(tags) + "#" + scope
	cfg, err := r.Assumer.AssumeWithTags(ctx, key, via, roleARN, p.Key, tags)
	if err != nil {
		return aws.Config{}, "", fmt.Errorf("tag source %s assuming %s with %s: %w", p.Via, p.Key, identity.TagsKey(tags), err)
	}
	return cfg, key, nil
}

func (r *Runner) clientsFor(key string, cfg aws.Config) *ops.Clients {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.clients == nil {
		r.clients = map[string]*ops.Clients{}
	}
	// Clients share the assumer's refreshing credentials cache, so building them once is enough
	if c, ok := r.clients[key]; ok {
		return c
	}
	c := ops.NewClients(cfg)
	r.clients[key] = c
	return c
}

func (r *Runner) persona(key string) (matrix.Persona, bool) {
	for _, p := range r.Matrix.Personas {
		if p.Key == key {
			return p, true
		}
	}
	return matrix.Persona{}, false
}

// dispatchAbac runs the spec 004 operations.
func (r *Runner) dispatchAbac(ctx context.Context, pc *ops.Clients, cfg aws.Config, inst matrix.Instance, t manifest.Target) ops.Result {
	c := inst.Case
	switch c.Op {
	case matrix.AssumeAttributeRole:
		return r.assumeAttempt(ctx, cfg, inst)
	case matrix.InvokeReconcilerWait:
		return r.rederive(ctx, pc, t, c)
	case matrix.AuditLookup:
		return r.auditLookup(ctx, pc, cfg, t, c)
	case matrix.AbacEquivalence:
		return r.equivalence(ctx, pc, t, c)
	case matrix.AbacLatency:
		return r.planningLatency(ctx, pc, t, c)
	}
	return errorResult(fmt.Errorf("op %s is not an ABAC op", c.Op))
}

func errorResult(err error) ops.Result {
	return ops.Result{Outcome: classify.Error, Evidence: classify.Evidence{Message: err.Error()}}
}

// assumeAttempt tries assume.role from the case's session with assume.tags, once. The guidance
// (abac_trust_statements) and the attribute-role trust must refuse what the case expects denied.
func (r *Runner) assumeAttempt(ctx context.Context, cfg aws.Config, inst matrix.Instance) ops.Result {
	arn, err := r.Manifest.RoleARN(inst.Case.Assume.Role)
	if err != nil {
		return errorResult(err)
	}
	err = r.Assumer.SelfTag(ctx, cfg, arn, inst.Persona.Key, inst.Case.Assume.Tags)
	if err == nil {
		return ops.Result{Outcome: classify.Allowed}
	}
	o, ev := classify.Classify(err, classify.Exists{Resource: true})
	return ops.Result{Outcome: o, Evidence: ev}
}

// rederive creates a table labeled relabel.from, waits until the session can read it, relabels it
// relabel.to, and waits until it cannot, each within within_seconds (default 5 minutes). The
// native_grant reconciler must re-derive both changes without a platform apply (NFR Performance,
// SLO Re-derivation). The table is dropped afterwards.
func (r *Runner) rederive(ctx context.Context, pc *ops.Clients, t manifest.Target, c matrix.Case) ops.Result {
	if r.Manifest.Abac == nil || r.Manifest.Styles.Label.TagKeys == nil {
		return errorResult(errors.New("the manifest has no ABAC fixture"))
	}
	within := rederiveWithin
	if c.WithinSeconds > 0 {
		within = time.Duration(c.WithinSeconds) * time.Second
	}
	nt := t
	nt.Table = strings.ToLower(t.Table + "_" + r.RunID)
	nt.Exists = true
	res := ops.Result{Outcome: classify.Allowed, Latency: map[string]float64{}}
	if out := r.Runner.DDL(ctx, nt, ops.CreateTableSQL(nt.Database, nt.Table, []ops.Col{{Name: "id", Type: "bigint"}}, "")); out.Outcome != classify.Allowed {
		return errorResult(fmt.Errorf("create %s as the runner: %s %s", nt.Table, out.Evidence.Code, out.Evidence.Message))
	}
	res.Cleanup = func(ctx context.Context) error { return r.deleteTable(ctx, nt, nt.Table) }

	// Internal, so only the domain decides; without it the table inherits the tenant ceiling
	if err := r.labelTable(ctx, nt, map[string]string{
		r.Manifest.Styles.Label.TagKeys.Sensitivity: "internal",
		r.Manifest.Abac.TagKeys.Domain:              c.Relabel.From,
	}); err != nil {
		res.Outcome, res.Evidence = classify.Error, classify.Evidence{Message: err.Error()}
		return res
	}
	reachable, ok := r.pollUntil(ctx, pc, nt, classify.Allowed, within)
	res.Latency["reachable_seconds"] = reachable.Seconds()
	if !ok {
		res.Mismatches = append(res.Mismatches, fmt.Sprintf("%s labeled %s was not readable within %s", nt.Table, c.Relabel.From, within))
		return res
	}
	if err := r.labelTable(ctx, nt, map[string]string{r.Manifest.Abac.TagKeys.Domain: c.Relabel.To}); err != nil {
		res.Outcome, res.Evidence = classify.Error, classify.Evidence{Message: err.Error()}
		return res
	}
	unreachable, ok := r.pollUntil(ctx, pc, nt, classify.Denied, within)
	res.Latency["unreachable_seconds"] = unreachable.Seconds()
	if !ok {
		res.Mismatches = append(res.Mismatches, fmt.Sprintf("%s relabeled %s was still readable after %s", nt.Table, c.Relabel.To, within))
	}
	return res
}

// labelTable sets LF-tags on a table as the runner; a tag already on the table takes the new value.
func (r *Runner) labelTable(ctx context.Context, t manifest.Target, tags map[string]string) error {
	pairs := make([]lftypes.LFTagPair, 0, len(tags))
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		pairs = append(pairs, lftypes.LFTagPair{TagKey: aws.String(k), TagValues: []string{tags[k]}})
	}
	out, err := r.Runner.LF.AddLFTagsToResource(ctx, &lakeformation.AddLFTagsToResourceInput{
		Resource: &lftypes.Resource{Table: &lftypes.TableResource{
			CatalogId: aws.String(t.CatalogID), DatabaseName: aws.String(t.Database), Name: aws.String(t.Table),
		}},
		LFTags: pairs,
	})
	if err != nil {
		return fmt.Errorf("label %s: %w", t.Table, err)
	}
	if len(out.Failures) > 0 && out.Failures[0].Error != nil {
		return fmt.Errorf("label %s: %s", t.Table, aws.ToString(out.Failures[0].Error.ErrorMessage))
	}
	return nil
}

// pollUntil counts the table's rows as the session until the outcome is want, and returns how
// long that took.
func (r *Runner) pollUntil(ctx context.Context, pc *ops.Clients, t manifest.Target, want classify.Outcome, within time.Duration) (time.Duration, bool) {
	start := time.Now()
	for {
		if res := pc.CountRows(ctx, t, classify.Exists{Resource: true}); res.Outcome == want {
			return time.Since(start), true
		}
		if time.Since(start)+rederivePoll > within || ctx.Err() != nil {
			return time.Since(start), false
		}
		sleepFn(ctx, rederivePoll)
	}
}

// auditLookup reads the table as the session, then requires, within within_seconds (default 15
// minutes, CloudTrail's delivery bound), the read's StartQueryExecution or GetDataAccess record
// under the session's access key, and the AssumeRole record that issued the key with the case's
// session tags (SLO Audit completeness).
func (r *Runner) auditLookup(ctx context.Context, pc *ops.Clients, cfg aws.Config, t manifest.Target, c matrix.Case) ops.Result {
	if r.CloudTrail == nil {
		return errorResult(errors.New("no CloudTrail client"))
	}
	creds, err := cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return errorResult(err)
	}
	// CloudTrail lookups start a minute early to absorb clock skew; latency and the deadline are
	// measured from the real start
	start := time.Now()
	lookupFrom := start.Add(-time.Minute)
	read := pc.CountRows(ctx, t, classify.Exists{Resource: t.Exists})
	if read.Outcome != classify.Allowed {
		return read
	}
	within := auditWithin
	if c.WithinSeconds > 0 {
		within = time.Duration(c.WithinSeconds) * time.Second
	}
	// An attribute-role session is chained from the tagged eligible session and carries no tags of
	// its own; its record names the role, whose name is the label value
	tags := c.SessionTags
	if c.AttributeRole != "" {
		tags = nil
	}
	res := ops.Result{Outcome: classify.Allowed, Latency: map[string]float64{}}
	var gotRead, gotAssume bool
	var tagErr string
	for {
		if !gotRead {
			gotRead, err = r.readRecorded(ctx, creds.AccessKeyID, lookupFrom)
			if err != nil {
				return errorResult(err)
			}
		}
		if !gotAssume {
			gotAssume, tagErr, err = r.assumeRecorded(ctx, creds.AccessKeyID, tags, lookupFrom)
			if err != nil {
				return errorResult(err)
			}
		}
		if gotRead && gotAssume {
			res.Latency["delivery_seconds"] = time.Since(start).Seconds()
			return res
		}
		if time.Since(start)+auditPoll > within || ctx.Err() != nil {
			break
		}
		sleepFn(ctx, auditPoll)
	}
	if !gotRead {
		res.Mismatches = append(res.Mismatches, fmt.Sprintf("no StartQueryExecution or GetDataAccess record for the session's key within %s", within))
	}
	if !gotAssume {
		res.Mismatches = append(res.Mismatches, "no AssumeRole record with the session tags for the session's key"+tagErr)
	}
	return res
}

func (r *Runner) readRecorded(ctx context.Context, accessKey string, since time.Time) (bool, error) {
	found := false
	err := r.lookup(ctx, &cloudtrail.LookupEventsInput{
		LookupAttributes: []cttypes.LookupAttribute{{AttributeKey: cttypes.LookupAttributeKeyAccessKeyId, AttributeValue: aws.String(accessKey)}},
		StartTime:        aws.Time(since),
	}, func(e cttypes.Event) bool {
		if n := aws.ToString(e.EventName); n == "StartQueryExecution" || n == "GetDataAccess" {
			found = true
		}
		return found
	})
	return found, err
}

// assumeRecorded finds the AssumeRole event that issued accessKey and checks its session tags.
func (r *Runner) assumeRecorded(ctx context.Context, accessKey string, tags map[string]string, since time.Time) (bool, string, error) {
	found, detail := false, ""
	err := r.lookup(ctx, &cloudtrail.LookupEventsInput{
		LookupAttributes: []cttypes.LookupAttribute{{AttributeKey: cttypes.LookupAttributeKeyEventName, AttributeValue: aws.String("AssumeRole")}},
		StartTime:        aws.Time(since.Add(-time.Hour)),
	}, func(e cttypes.Event) bool {
		var ev struct {
			RequestParameters struct {
				Tags []struct{ Key, Value string } `json:"tags"`
			} `json:"requestParameters"`
			ResponseElements struct {
				Credentials struct {
					AccessKeyID string `json:"accessKeyId"`
				} `json:"credentials"`
			} `json:"responseElements"`
		}
		if json.Unmarshal([]byte(aws.ToString(e.CloudTrailEvent)), &ev) != nil || ev.ResponseElements.Credentials.AccessKeyID != accessKey {
			return false
		}
		got := map[string]string{}
		for _, tg := range ev.RequestParameters.Tags {
			got[tg.Key] = tg.Value
		}
		var missing []string
		for k, v := range tags {
			if got[k] != v {
				missing = append(missing, k+"="+v)
			}
		}
		sort.Strings(missing)
		if len(missing) > 0 {
			detail = "; the record lacks " + strings.Join(missing, ", ")
		} else {
			found = true
		}
		return true
	})
	return found, detail, err
}

// lookup pages through LookupEvents until visit returns true. CloudTrail allows two lookups a
// second per account, and pages are capped so a busy account cannot stall a run.
func (r *Runner) lookup(ctx context.Context, in *cloudtrail.LookupEventsInput, visit func(cttypes.Event) bool) error {
	for page := 0; page < 20; page++ {
		out, err := r.CloudTrail.LookupEvents(ctx, in)
		if err != nil {
			return fmt.Errorf("CloudTrail lookup: %w", err)
		}
		for _, e := range out.Events {
			if visit(e) {
				return nil
			}
		}
		if out.NextToken == nil {
			return nil
		}
		in.NextToken = out.NextToken
		sleepFn(ctx, 500*time.Millisecond)
	}
	return nil
}

// equivalence compares what the session sees in the target namespace (native_grant) with the
// union of what compare.persona sees through compare.attribute_roles, given the same session tags
// (attribute_role). Attribute roles the tags do not translate to refuse the chain and add nothing.
func (r *Runner) equivalence(ctx context.Context, pc *ops.Clients, t manifest.Target, c matrix.Case) ops.Result {
	native, out := pc.Visible(ctx, t)
	if out.Outcome != classify.Allowed {
		return out
	}
	cp, ok := r.persona(c.Compare.Persona)
	if !ok {
		return errorResult(fmt.Errorf("compare persona %s is not in the matrix", c.Compare.Persona))
	}
	roleARN, err := r.Manifest.RoleARN(cp.Key)
	if err != nil {
		return errorResult(err)
	}
	base, key, err := r.taggedSession(ctx, cp, roleARN, c.SessionTags, c.ID+"/compare")
	if err != nil {
		return errorResult(err)
	}
	var viaRoles []string
	chained := 0
	for _, ar := range c.Compare.AttributeRoles {
		arn, err := r.Manifest.RoleARN(ar)
		if err != nil {
			return errorResult(err)
		}
		cfg, err := r.Assumer.ChainToAttributeRole(ctx, key+"#"+ar, base, arn, cp.Key)
		if err != nil {
			if o, _ := classify.Classify(err, classify.Exists{Resource: true}); o == classify.Denied {
				continue
			}
			return errorResult(err)
		}
		chained++
		vis, out := r.clientsFor(key+"#"+ar, cfg).Visible(ctx, t)
		if out.Outcome == classify.Denied {
			continue
		}
		if out.Outcome != classify.Allowed {
			return out
		}
		viaRoles = append(viaRoles, vis...)
	}
	res := ops.Result{Outcome: classify.Allowed, Names: sorted(native)}
	if len(native) == 0 {
		res.Mismatches = append(res.Mismatches, "the native_grant session sees nothing, so equivalence proves nothing")
	}
	if chained == 0 {
		res.Mismatches = append(res.Mismatches, "no attribute role accepted the tags")
	}
	onlyNative, onlyRoles := difference(native, viaRoles), difference(viaRoles, native)
	if len(onlyNative) > 0 {
		res.Mismatches = append(res.Mismatches, "only native_grant sees "+strings.Join(onlyNative, ", "))
	}
	if len(onlyRoles) > 0 {
		res.Mismatches = append(res.Mismatches, "only attribute roles see "+strings.Join(onlyRoles, ", "))
	}
	return res
}

func difference(a, b []string) []string {
	var out []string
	for _, x := range sorted(a) {
		if !slices.Contains(b, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// planningLatency compares the median planning time of counting the table as the session with
// compare.persona's (the static reader on the same table); the difference must stay within
// compare.max_delta_ms (NFR Performance).
func (r *Runner) planningLatency(ctx context.Context, pc *ops.Clients, t manifest.Target, c matrix.Case) ops.Result {
	cp, ok := r.persona(c.Compare.Persona)
	if !ok {
		cp = matrix.Persona{Key: c.Compare.Persona}
	}
	roleARN, err := r.Manifest.RoleARN(cp.Key)
	if err != nil {
		return errorResult(err)
	}
	cfg, key, err := r.taggedSession(ctx, cp, roleARN, nil, c.ID+"/compare")
	if err != nil {
		return errorResult(err)
	}
	abac, out := medianPlanning(ctx, pc, t)
	if out.Outcome != classify.Allowed {
		return out
	}
	static, out := medianPlanning(ctx, r.clientsFor(key, cfg), t)
	if out.Outcome != classify.Allowed {
		// The static reader must read the table, or the comparison has no baseline
		out.Outcome, out.Evidence.Message = classify.Error, "static reader "+cp.Key+": "+string(out.Outcome)+" "+out.Evidence.Message
		return out
	}
	res := ops.Result{Outcome: classify.Allowed, Latency: map[string]float64{
		"planning_ms_abac": float64(abac), "planning_ms_static": float64(static),
	}}
	if d := abac - static; d > int64(c.Compare.MaxDeltaMillis) {
		res.Mismatches = append(res.Mismatches, fmt.Sprintf("planning took %d ms against %d ms for %s, %d ms more than the %d ms allowed",
			abac, static, cp.Key, d, c.Compare.MaxDeltaMillis))
	}
	return res
}

func medianPlanning(ctx context.Context, pc *ops.Clients, t manifest.Target) (int64, ops.Result) {
	var ms []int64
	for range latencySamples {
		res := pc.CountRows(ctx, t, classify.Exists{Resource: true})
		if res.Outcome != classify.Allowed {
			return 0, res
		}
		ms = append(ms, res.PlanningMillis)
	}
	slices.Sort(ms)
	return ms[len(ms)/2], ops.Result{Outcome: classify.Allowed}
}
