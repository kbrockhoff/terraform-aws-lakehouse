package identity

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/sts/types"
)

type fakeSTS struct {
	calls []*sts.AssumeRoleInput
	exp   time.Time
}

func (f *fakeSTS) AssumeRole(_ context.Context, in *sts.AssumeRoleInput, _ ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	f.calls = append(f.calls, in)
	return &sts.AssumeRoleOutput{Credentials: &types.Credentials{
		AccessKeyId: aws.String("AKIA"), SecretAccessKey: aws.String("s"), SessionToken: aws.String("t"), Expiration: aws.Time(f.exp),
	}}, nil
}

func TestSessionName(t *testing.T) {
	if got := SessionName("abc123", "reader_multi"); got != "lfverify-abc123-reader_multi" {
		t.Errorf("got %s", got)
	}
	if got := SessionName("abc123", strings.Repeat("x", 80)); len(got) != 64 {
		t.Errorf("session names are capped at 64 characters, got %d", len(got))
	}
}

func TestConfigCachesAndRefreshes(t *testing.T) {
	f := &fakeSTS{exp: time.Now().Add(time.Hour)}
	a := &Assumer{STS: f, RunID: "abc123", Policy: `{"x":1}`}
	ctx := context.Background()
	cfg, err := a.Config(ctx, "admin", "arn:aws:iam::1:role/a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Config(ctx, "admin", "arn:aws:iam::1:role/a"); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("valid credentials must be reused, got %d AssumeRole calls", len(f.calls))
	}
	in := f.calls[0]
	if aws.ToString(in.RoleSessionName) != "lfverify-abc123-admin" || aws.ToString(in.Policy) != `{"x":1}` || aws.ToInt32(in.DurationSeconds) != 3600 {
		t.Errorf("assume input: %+v", in)
	}
}

// TestConfigReassumesNearExpiry: the persona's config, built once, must keep working past the
// first session's expiry (PR #3 review, awslkhs-l135)
func TestConfigReassumesNearExpiry(t *testing.T) {
	f := &fakeSTS{exp: time.Now().Add(2 * time.Minute)} // inside the refresh window
	a := &Assumer{STS: f, RunID: "abc123"}
	ctx := context.Background()
	cfg, err := a.Config(ctx, "admin", "arn:aws:iam::1:role/a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Errorf("credentials near expiry must re-assume the role, got %d AssumeRole calls", len(f.calls))
	}
}

// TestProbeSessionPolicyIsReadOnly guards FR-027: the only write action a probe session holds
// is s3:PutObject on query results prefixes.
func TestProbeSessionPolicyIsReadOnly(t *testing.T) {
	doc, err := ProbeSessionPolicy(
		[]string{"arn:aws:s3:::results/sales/*"},
		[]string{"arn:aws:s3:::results"},
		[]string{"arn:aws:kms:us-east-1:1:key/k"},
	)
	if err != nil {
		t.Fatal(err)
	}
	var p Policy
	if err := json.Unmarshal([]byte(doc), &p); err != nil {
		t.Fatal(err)
	}
	mutating := []string{"Put", "Create", "Delete", "Update", "Grant", "Revoke", "Add", "Remove", "Batch", "Register", "Tag"}
	for _, s := range p.Statement {
		if s.Effect != "Allow" {
			continue
		}
		for _, a := range s.Action {
			verb := a[strings.Index(a, ":")+1:]
			for _, m := range mutating {
				if strings.HasPrefix(verb, m) && a != "s3:PutObject" {
					t.Errorf("statement %s allows mutating action %s", s.Sid, a)
				}
			}
			if a == "s3:PutObject" && strings.Join(s.Resource, ",") != "arn:aws:s3:::results/sales/*" {
				t.Errorf("s3:PutObject must be limited to results prefixes, got %v", s.Resource)
			}
		}
	}
}

// TestAssumeWithTags: the tag source's session assumes the persona with the case's tags, in key
// order, and the session is cached per key (spec 004 T050)
func TestAssumeWithTags(t *testing.T) {
	base := &fakeSTS{exp: time.Now().Add(time.Hour)}
	chained := &fakeSTS{exp: time.Now().Add(time.Hour)}
	a := &Assumer{STS: base, RunID: "abc123", NewSTS: func(aws.Config) STSAPI { return chained }}
	ctx := context.Background()
	via, err := a.Config(ctx, "abac_idp", "arn:aws:iam::1:role/idp")
	if err != nil {
		t.Fatal(err)
	}
	tags := map[string]string{"Employment": "Employee", "Department": "Finance"}
	key := "abac_ng#" + TagsKey(tags)
	if key != "abac_ng#Department=Finance,Employment=Employee" {
		t.Errorf("tags key: %s", key)
	}
	for range 2 {
		if _, err := a.AssumeWithTags(ctx, key, via, "arn:aws:iam::1:role/ng", "abac_ng", tags); err != nil {
			t.Fatal(err)
		}
	}
	if len(base.calls) != 1 || len(chained.calls) != 1 {
		t.Fatalf("one assume each: base %d, chained %d", len(base.calls), len(chained.calls))
	}
	in := chained.calls[0]
	if aws.ToString(in.RoleSessionName) != "lfverify-abc123-abac_ng" || aws.ToString(in.RoleArn) != "arn:aws:iam::1:role/ng" {
		t.Errorf("assume input: %+v", in)
	}
	var got []string
	for _, tg := range in.Tags {
		got = append(got, aws.ToString(tg.Key)+"="+aws.ToString(tg.Value))
	}
	if strings.Join(got, ",") != "Department=Finance,Employment=Employee" {
		t.Errorf("tags: %v", got)
	}

	if _, err := a.ChainToAttributeRole(ctx, key+"#dept_ar/finance", via, "arn:aws:iam::1:role/lakehouse/abac/x", "abac_ar"); err != nil {
		t.Fatal(err)
	}
	if last := chained.calls[len(chained.calls)-1]; len(last.Tags) != 0 || aws.ToString(last.RoleArn) != "arn:aws:iam::1:role/lakehouse/abac/x" {
		t.Errorf("a chained attribute-role session sets no tags of its own: %+v", last)
	}
}

type denySTS struct{ in *sts.AssumeRoleInput }

func (d *denySTS) AssumeRole(_ context.Context, in *sts.AssumeRoleInput, _ ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	d.in = in
	return nil, &types.PackedPolicyTooLargeException{Message: aws.String("stand-in error")}
}

// TestSelfTag: one uncached attempt that reports the error, carrying the tags it tried to set
func TestSelfTag(t *testing.T) {
	d := &denySTS{}
	a := &Assumer{RunID: "abc123", NewSTS: func(aws.Config) STSAPI { return d }}
	err := a.SelfTag(context.Background(), aws.Config{}, "arn:aws:iam::1:role/ng", "abac_ng", map[string]string{"Department": "Finance"})
	if err == nil {
		t.Fatal("the error must be returned")
	}
	if len(d.in.Tags) != 1 || aws.ToString(d.in.RoleSessionName) != "lfverify-abc123-abac_ng" {
		t.Errorf("attempt: %+v", d.in)
	}
	if len(a.cache) != 0 {
		t.Error("attempts are never cached")
	}
}
