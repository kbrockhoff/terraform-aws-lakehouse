package preflight

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	logtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/aws/aws-sdk-go-v2/service/lakeformation"
	lftypes "github.com/aws/aws-sdk-go-v2/service/lakeformation/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// calls records every mutating call in order, as "<op> <name>"
type calls []string

func (c *calls) add(op, name string) { *c = append(*c, op+" "+name) }

type fakeLambda struct {
	pages [][]string
	log   *calls
}

func (f *fakeLambda) ListFunctions(_ context.Context, in *lambda.ListFunctionsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionsOutput, error) {
	i := 0
	if in.Marker != nil {
		i = int(aws.ToString(in.Marker)[0] - '0')
	}
	out := &lambda.ListFunctionsOutput{}
	for _, n := range f.pages[i] {
		out.Functions = append(out.Functions, lambdatypes.FunctionConfiguration{FunctionName: aws.String(n)})
	}
	if i+1 < len(f.pages) {
		out.NextMarker = aws.String(string(rune('0' + i + 1)))
	}
	return out, nil
}

func (f *fakeLambda) DeleteFunction(_ context.Context, in *lambda.DeleteFunctionInput, _ ...func(*lambda.Options)) (*lambda.DeleteFunctionOutput, error) {
	f.log.add("delete-function", aws.ToString(in.FunctionName))
	return &lambda.DeleteFunctionOutput{}, nil
}

type fakeLogs struct {
	groups []string
	log    *calls
}

func (f *fakeLogs) DescribeLogGroups(_ context.Context, in *cloudwatchlogs.DescribeLogGroupsInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogGroupsOutput, error) {
	out := &cloudwatchlogs.DescribeLogGroupsOutput{}
	for _, g := range f.groups {
		// The service filters by prefix; return a foreign group too, to check the local filter
		out.LogGroups = append(out.LogGroups, logtypes.LogGroup{LogGroupName: aws.String(g)})
	}
	return out, nil
}

func (f *fakeLogs) DeleteLogGroup(_ context.Context, in *cloudwatchlogs.DeleteLogGroupInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DeleteLogGroupOutput, error) {
	f.log.add("delete-log-group", aws.ToString(in.LogGroupName))
	return &cloudwatchlogs.DeleteLogGroupOutput{}, nil
}

type fakeSQS struct {
	urls []string
	log  *calls
}

func (f *fakeSQS) ListQueues(_ context.Context, _ *sqs.ListQueuesInput, _ ...func(*sqs.Options)) (*sqs.ListQueuesOutput, error) {
	return &sqs.ListQueuesOutput{QueueUrls: f.urls}, nil
}

func (f *fakeSQS) DeleteQueue(_ context.Context, in *sqs.DeleteQueueInput, _ ...func(*sqs.Options)) (*sqs.DeleteQueueOutput, error) {
	f.log.add("delete-queue", aws.ToString(in.QueueUrl))
	return &sqs.DeleteQueueOutput{}, nil
}

type fakeEvents struct {
	rules   []string
	targets map[string][]string
	log     *calls
}

func (f *fakeEvents) ListRules(_ context.Context, _ *eventbridge.ListRulesInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListRulesOutput, error) {
	out := &eventbridge.ListRulesOutput{}
	for _, r := range f.rules {
		out.Rules = append(out.Rules, ebtypes.Rule{Name: aws.String(r)})
	}
	return out, nil
}

func (f *fakeEvents) ListTargetsByRule(_ context.Context, in *eventbridge.ListTargetsByRuleInput, _ ...func(*eventbridge.Options)) (*eventbridge.ListTargetsByRuleOutput, error) {
	out := &eventbridge.ListTargetsByRuleOutput{}
	for _, id := range f.targets[aws.ToString(in.Rule)] {
		out.Targets = append(out.Targets, ebtypes.Target{Id: aws.String(id)})
	}
	return out, nil
}

func (f *fakeEvents) RemoveTargets(_ context.Context, in *eventbridge.RemoveTargetsInput, _ ...func(*eventbridge.Options)) (*eventbridge.RemoveTargetsOutput, error) {
	f.log.add("remove-targets", aws.ToString(in.Rule)+" "+slices.Concat(in.Ids)[0])
	return &eventbridge.RemoveTargetsOutput{}, nil
}

func (f *fakeEvents) DeleteRule(_ context.Context, in *eventbridge.DeleteRuleInput, _ ...func(*eventbridge.Options)) (*eventbridge.DeleteRuleOutput, error) {
	f.log.add("delete-rule", aws.ToString(in.Name))
	return &eventbridge.DeleteRuleOutput{}, nil
}

type fakeAlarms struct {
	names []string
	log   *calls
}

func (f *fakeAlarms) DescribeAlarms(_ context.Context, _ *cloudwatch.DescribeAlarmsInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error) {
	out := &cloudwatch.DescribeAlarmsOutput{}
	for _, n := range f.names {
		out.MetricAlarms = append(out.MetricAlarms, cwtypes.MetricAlarm{AlarmName: aws.String(n)})
	}
	return out, nil
}

func (f *fakeAlarms) DeleteAlarms(_ context.Context, in *cloudwatch.DeleteAlarmsInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.DeleteAlarmsOutput, error) {
	for _, n := range in.AlarmNames {
		f.log.add("delete-alarm", n)
	}
	return &cloudwatch.DeleteAlarmsOutput{}, nil
}

type fakeRLS struct {
	policies    []string
	attachments map[string][]lftypes.RLSPolicyAttachment
	detached    []*lakeformation.DetachRLSPolicyInput
	log         *calls
}

func (f *fakeRLS) ListRLSPolicies(_ context.Context, _ *lakeformation.ListRLSPoliciesInput, _ ...func(*lakeformation.Options)) (*lakeformation.ListRLSPoliciesOutput, error) {
	out := &lakeformation.ListRLSPoliciesOutput{}
	for _, p := range f.policies {
		out.RLSPolicies = append(out.RLSPolicies, lftypes.RLSPolicy{Name: aws.String(p)})
	}
	return out, nil
}

func (f *fakeRLS) ListRLSPolicyAttachments(_ context.Context, in *lakeformation.ListRLSPolicyAttachmentsInput, _ ...func(*lakeformation.Options)) (*lakeformation.ListRLSPolicyAttachmentsOutput, error) {
	return &lakeformation.ListRLSPolicyAttachmentsOutput{RLSPolicyAttachments: f.attachments[aws.ToString(in.PolicyName)]}, nil
}

func (f *fakeRLS) DetachRLSPolicy(_ context.Context, in *lakeformation.DetachRLSPolicyInput, _ ...func(*lakeformation.Options)) (*lakeformation.DetachRLSPolicyOutput, error) {
	f.detached = append(f.detached, in)
	f.log.add("detach-rls", aws.ToString(in.Name)+" "+aws.ToString(in.Principal.DataLakePrincipalIdentifier))
	return &lakeformation.DetachRLSPolicyOutput{}, nil
}

func (f *fakeRLS) DeleteRLSPolicy(_ context.Context, in *lakeformation.DeleteRLSPolicyInput, _ ...func(*lakeformation.Options)) (*lakeformation.DeleteRLSPolicyOutput, error) {
	f.log.add("delete-rls", aws.ToString(in.Name))
	return &lakeformation.DeleteRLSPolicyOutput{}, nil
}

// TestSweepReconcilers: only the run's reconciler resources go, across pages, and event rules lose
// their targets first (awslkhs-33w4.1). Another run with a longer ID sharing the prefix characters
// (lfv-abc1234) and unrelated resources stay.
func TestSweepReconcilers(t *testing.T) {
	var log calls
	fn := "lfv-abc123-alpha-abac-reconciler"
	s := &Sweeper{
		Prefix: "lfv-abc123",
		Lambda: &fakeLambda{pages: [][]string{{"other-fn", "lfv-abc1234-alpha-abac-reconciler"}, {fn}}, log: &log},
		Logs:   &fakeLogs{groups: []string{"/aws/lambda/" + fn, "/aws/lambda/lfv-abc1234-x"}, log: &log},
		SQS: &fakeSQS{urls: []string{
			"https://sqs.us-east-1.amazonaws.com/123456789012/" + fn + "-dlq",
			"https://sqs.us-east-1.amazonaws.com/123456789012/lfv-abc1234-x-dlq",
		}, log: &log},
		Events: &fakeEvents{rules: []string{fn + "-changes", fn + "-schedule", "lfv-abc1234-x-changes"},
			targets: map[string][]string{fn + "-changes": {"reconciler"}, fn + "-schedule": {"reconciler"}}, log: &log},
		Alarms: &fakeAlarms{names: []string{fn + "-errors", fn + "-dlq", fn + "-stale", "lfv-abc1234-x-errors"}, log: &log},
	}
	if err := s.reconcilers(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := calls{
		"remove-targets " + fn + "-changes reconciler", "delete-rule " + fn + "-changes",
		"remove-targets " + fn + "-schedule reconciler", "delete-rule " + fn + "-schedule",
		"delete-function " + fn,
		"delete-queue https://sqs.us-east-1.amazonaws.com/123456789012/" + fn + "-dlq",
		"delete-alarm " + fn + "-errors", "delete-alarm " + fn + "-dlq", "delete-alarm " + fn + "-stale",
		"delete-log-group /aws/lambda/" + fn,
	}
	if !slices.Equal(log, want) {
		t.Errorf("calls:\n got %q\nwant %q", log, want)
	}
}

// TestSweepReconcilersSkipsUnset: a Sweeper without the ABAC clients, as older callers build it,
// does nothing for these steps
func TestSweepReconcilersSkipsUnset(t *testing.T) {
	s := &Sweeper{Prefix: "lfv-abc123"}
	if err := errors.Join(s.reconcilers(context.Background()), s.rlsPolicies(context.Background())); err != nil {
		t.Fatal(err)
	}
}

// TestSweepRLSPolicies: each run policy is detached from every attachment, with the attachment's
// own principal, resource, and condition, and then deleted; other policies stay
func TestSweepRLSPolicies(t *testing.T) {
	var log calls
	pol := "lfv-abc123-alpha-abac-emp_rows"
	tagPolicy := &lftypes.Resource{LFTagPolicy: &lftypes.LFTagPolicyResource{ResourceType: lftypes.ResourceTypeTable}}
	rls := &fakeRLS{
		policies: []string{"prod-abac-x", pol, "lfv-abc1234-alpha-abac-y"},
		attachments: map[string][]lftypes.RLSPolicyAttachment{pol: {
			{Principal: &lftypes.DataLakePrincipal{DataLakePrincipalIdentifier: aws.String("arn:aws:iam::123456789012:role/lfv-abc123-abac-eligible-ng")}, Resource: tagPolicy},
			{Principal: &lftypes.DataLakePrincipal{DataLakePrincipalIdentifier: aws.String("arn:aws:iam::123456789012:role/other")}, Resource: tagPolicy,
				Condition: &lftypes.Condition{Expression: aws.String("true")}},
		}},
		log: &log,
	}
	s := &Sweeper{Prefix: "lfv-abc123", RLS: rls}
	if err := s.rlsPolicies(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := calls{
		"detach-rls " + pol + " arn:aws:iam::123456789012:role/lfv-abc123-abac-eligible-ng",
		"detach-rls " + pol + " arn:aws:iam::123456789012:role/other",
		"delete-rls " + pol,
	}
	if !slices.Equal(log, want) {
		t.Errorf("calls:\n got %q\nwant %q", log, want)
	}
	if rls.detached[0].Resource != tagPolicy || aws.ToString(rls.detached[1].Condition.Expression) != "true" {
		t.Errorf("detach must pass the attachment's resource and condition: %+v", rls.detached[1])
	}
}

// TestRunGrant: run roles anywhere, and IAMPrincipals only on the run's catalogs
func TestRunGrant(t *testing.T) {
	s := &Sweeper{Prefix: "lfv-abc123"}
	iam := func(id string) *lftypes.DataLakePrincipal {
		return &lftypes.DataLakePrincipal{DataLakePrincipalIdentifier: aws.String(id)}
	}
	db := func(catalog string) *lftypes.Resource {
		return &lftypes.Resource{Database: &lftypes.DatabaseResource{CatalogId: aws.String(catalog), Name: aws.String("alpha")}}
	}
	for _, tc := range []struct {
		name string
		g    lftypes.PrincipalResourcePermissions
		want bool
	}{
		{"run role", lftypes.PrincipalResourcePermissions{Principal: iam("arn:aws:iam::123456789012:role/lfv-abc123-reader-single"), Resource: db("123456789012")}, true},
		{"other run role", lftypes.PrincipalResourcePermissions{Principal: iam("arn:aws:iam::123456789012:role/lfv-abc1234-reader-single"), Resource: db("123456789012")}, false},
		{"IAMPrincipals on a run catalog", lftypes.PrincipalResourcePermissions{Principal: iam("123456789012:IAMPrincipals"), Resource: db("123456789012:s3tablescatalog/lfv-abc123-raw")}, true},
		{"IAMPrincipals on another catalog", lftypes.PrincipalResourcePermissions{Principal: iam("123456789012:IAMPrincipals"), Resource: db("123456789012:s3tablescatalog/prod-raw")}, false},
		{"IAMPrincipals on another run's catalog", lftypes.PrincipalResourcePermissions{Principal: iam("123456789012:IAMPrincipals"), Resource: db("123456789012:s3tablescatalog/lfv-abc1234-raw")}, false},
		{"no principal", lftypes.PrincipalResourcePermissions{Resource: db("123456789012:s3tablescatalog/lfv-abc123-raw")}, false},
	} {
		if got := s.runGrant(tc.g); got != tc.want {
			t.Errorf("%s: runGrant = %v, want %v", tc.name, got, tc.want)
		}
	}
}
