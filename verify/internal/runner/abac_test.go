package runner

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cttypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"

	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/identity"
	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/manifest"
	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/matrix"
)

type fakeTrail struct {
	pages [][]cttypes.Event
	calls []*cloudtrail.LookupEventsInput
}

func (f *fakeTrail) LookupEvents(_ context.Context, in *cloudtrail.LookupEventsInput, _ ...func(*cloudtrail.Options)) (*cloudtrail.LookupEventsOutput, error) {
	cp := *in
	f.calls = append(f.calls, &cp)
	i := len(f.calls) - 1
	if i >= len(f.pages) {
		return &cloudtrail.LookupEventsOutput{}, nil
	}
	out := &cloudtrail.LookupEventsOutput{Events: f.pages[i]}
	if i+1 < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func assumeEvent(t *testing.T, key string, tags map[string]string) cttypes.Event {
	t.Helper()
	var ts []map[string]string
	for k, v := range tags {
		ts = append(ts, map[string]string{"key": k, "value": v})
	}
	b, err := json.Marshal(map[string]any{
		"requestParameters": map[string]any{"tags": ts},
		"responseElements":  map[string]any{"credentials": map[string]string{"accessKeyId": key}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return cttypes.Event{EventName: aws.String("AssumeRole"), CloudTrailEvent: aws.String(string(b))}
}

func noSleep(t *testing.T) {
	old := sleepFn
	sleepFn = func(context.Context, time.Duration) {}
	t.Cleanup(func() { sleepFn = old })
}

// TestAssumeRecorded: the AssumeRole record that issued the session's key must carry the case's
// session tags, found across pages (SLO Audit completeness)
func TestAssumeRecorded(t *testing.T) {
	noSleep(t)
	tags := map[string]string{"Department": "Finance", "Employment": "Employee"}
	trail := &fakeTrail{pages: [][]cttypes.Event{
		{assumeEvent(t, "ASIAOTHER", tags)},
		{assumeEvent(t, "ASIAKEY", tags)},
	}}
	r := &Runner{CloudTrail: trail}
	ok, detail, err := r.assumeRecorded(context.Background(), "ASIAKEY", tags, time.Now())
	if err != nil || !ok || detail != "" {
		t.Fatalf("found %v, detail %q, err %v", ok, detail, err)
	}
	if aws.ToString(trail.calls[1].NextToken) != "next" || trail.calls[0].LookupAttributes[0].AttributeKey != cttypes.LookupAttributeKeyEventName {
		t.Errorf("lookups: %+v", trail.calls)
	}

	// The record exists but lacks a tag: not found, and the detail names the missing tag
	trail = &fakeTrail{pages: [][]cttypes.Event{{assumeEvent(t, "ASIAKEY", map[string]string{"Department": "Finance"})}}}
	r.CloudTrail = trail
	ok, detail, err = r.assumeRecorded(context.Background(), "ASIAKEY", tags, time.Now())
	if err != nil || ok || !strings.Contains(detail, "Employment=Employee") {
		t.Errorf("found %v, detail %q, err %v", ok, detail, err)
	}
}

func TestReadRecorded(t *testing.T) {
	noSleep(t)
	trail := &fakeTrail{pages: [][]cttypes.Event{{{EventName: aws.String("GetQueryExecution")}, {EventName: aws.String("StartQueryExecution")}}}}
	r := &Runner{CloudTrail: trail}
	ok, err := r.readRecorded(context.Background(), "ASIAKEY", time.Now())
	if err != nil || !ok {
		t.Fatalf("found %v, err %v", ok, err)
	}
	if aws.ToString(trail.calls[0].LookupAttributes[0].AttributeValue) != "ASIAKEY" {
		t.Errorf("lookup by access key: %+v", trail.calls[0])
	}
}

func TestDifference(t *testing.T) {
	got := difference([]string{"t.b", "t.a", "t.a"}, []string{"t.b"})
	if !slices.Equal(got, []string{"t.a"}) {
		t.Errorf("difference: %v", got)
	}
}

type recordingSTS struct{ calls []*sts.AssumeRoleInput }

func (s *recordingSTS) AssumeRole(_ context.Context, in *sts.AssumeRoleInput, _ ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	s.calls = append(s.calls, in)
	return &sts.AssumeRoleOutput{Credentials: &ststypes.Credentials{
		AccessKeyId: aws.String("ASIA"), SecretAccessKey: aws.String("s"), SessionToken: aws.String("t"), Expiration: aws.Time(time.Now().Add(time.Hour)),
	}}, nil
}

// TestCaseSessionChains: a tagged persona is assumed from its tag source with the case's tags,
// chained to the case's attribute role, and every case gets its own session (FR-010)
func TestCaseSessionChains(t *testing.T) {
	base, chained := &recordingSTS{}, &recordingSTS{}
	r := &Runner{
		Assumer: &identity.Assumer{STS: base, RunID: "abc123", NewSTS: func(aws.Config) identity.STSAPI { return chained }},
		Manifest: &manifest.Manifest{
			Personas: map[string]string{"abac_idp": "arn:aws:iam::1:role/idp", "abac_ar": "arn:aws:iam::1:role/ar"},
			Abac:     &manifest.Abac{AttributeRoles: map[string]string{"dept_ar/finance": "arn:aws:iam::1:role/lakehouse/abac/fin"}},
		},
	}
	p := matrix.Persona{Key: "abac_ar", Via: "abac_idp"}
	inst := func(id string) matrix.Instance {
		return matrix.Instance{ID: id, Persona: p, Style: matrix.Label, Case: matrix.Case{
			ID: id, SessionTags: map[string]string{"Department": "Finance"}, AttributeRole: "dept_ar/finance",
		}}
	}
	ctx := context.Background()
	for _, id := range []string{"a", "a", "b"} {
		if _, _, err := r.caseSession(ctx, inst(id), "arn:aws:iam::1:role/ar"); err != nil {
			t.Fatal(err)
		}
	}
	if len(base.calls) != 1 || aws.ToString(base.calls[0].RoleArn) != "arn:aws:iam::1:role/idp" {
		t.Errorf("the tag source is assumed once: %+v", base.calls)
	}
	// Cases a and b: the tagged session and the attribute role each, a reused on its second call
	if len(chained.calls) != 4 {
		t.Fatalf("chained assumes: %d, want 4", len(chained.calls))
	}
	if got := chained.calls[0]; aws.ToString(got.RoleArn) != "arn:aws:iam::1:role/ar" || len(got.Tags) != 1 || aws.ToString(got.Tags[0].Value) != "Finance" {
		t.Errorf("tagged assume: %+v", got)
	}
	if got := chained.calls[1]; aws.ToString(got.RoleArn) != "arn:aws:iam::1:role/lakehouse/abac/fin" || len(got.Tags) != 0 {
		t.Errorf("attribute-role chain: %+v", got)
	}
}
