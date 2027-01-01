package preflight

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/lakeformation"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// The native_grant reconciler (spec 004) leaves these behind when a run stops before terraform
// destroy. Each is named for the run: lfv-<run>-<tenant>-abac-reconciler, its -changes and
// -schedule rules, -dlq queue, -errors/-dlq/-stale alarms, /aws/lambda/<name> log group, and the
// RLS policies lfv-<run>-<tenant>-abac-<mapping> (awslkhs-33w4.1). The execution role is a run
// role and goes with the roles step.

// LambdaAPI lists and deletes functions.
type LambdaAPI interface {
	ListFunctions(context.Context, *lambda.ListFunctionsInput, ...func(*lambda.Options)) (*lambda.ListFunctionsOutput, error)
	DeleteFunction(context.Context, *lambda.DeleteFunctionInput, ...func(*lambda.Options)) (*lambda.DeleteFunctionOutput, error)
}

// LogsAPI lists and deletes log groups.
type LogsAPI interface {
	DescribeLogGroups(context.Context, *cloudwatchlogs.DescribeLogGroupsInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogGroupsOutput, error)
	DeleteLogGroup(context.Context, *cloudwatchlogs.DeleteLogGroupInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DeleteLogGroupOutput, error)
}

// SQSAPI lists and deletes queues.
type SQSAPI interface {
	ListQueues(context.Context, *sqs.ListQueuesInput, ...func(*sqs.Options)) (*sqs.ListQueuesOutput, error)
	DeleteQueue(context.Context, *sqs.DeleteQueueInput, ...func(*sqs.Options)) (*sqs.DeleteQueueOutput, error)
}

// EventsAPI lists and deletes EventBridge rules and their targets.
type EventsAPI interface {
	ListRules(context.Context, *eventbridge.ListRulesInput, ...func(*eventbridge.Options)) (*eventbridge.ListRulesOutput, error)
	ListTargetsByRule(context.Context, *eventbridge.ListTargetsByRuleInput, ...func(*eventbridge.Options)) (*eventbridge.ListTargetsByRuleOutput, error)
	RemoveTargets(context.Context, *eventbridge.RemoveTargetsInput, ...func(*eventbridge.Options)) (*eventbridge.RemoveTargetsOutput, error)
	DeleteRule(context.Context, *eventbridge.DeleteRuleInput, ...func(*eventbridge.Options)) (*eventbridge.DeleteRuleOutput, error)
}

// AlarmsAPI lists and deletes CloudWatch alarms.
type AlarmsAPI interface {
	DescribeAlarms(context.Context, *cloudwatch.DescribeAlarmsInput, ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error)
	DeleteAlarms(context.Context, *cloudwatch.DeleteAlarmsInput, ...func(*cloudwatch.Options)) (*cloudwatch.DeleteAlarmsOutput, error)
}

// RLSAPI lists, detaches, and deletes Lake Formation row-level security policies.
type RLSAPI interface {
	ListRLSPolicies(context.Context, *lakeformation.ListRLSPoliciesInput, ...func(*lakeformation.Options)) (*lakeformation.ListRLSPoliciesOutput, error)
	ListRLSPolicyAttachments(context.Context, *lakeformation.ListRLSPolicyAttachmentsInput, ...func(*lakeformation.Options)) (*lakeformation.ListRLSPolicyAttachmentsOutput, error)
	DetachRLSPolicy(context.Context, *lakeformation.DetachRLSPolicyInput, ...func(*lakeformation.Options)) (*lakeformation.DetachRLSPolicyOutput, error)
	DeleteRLSPolicy(context.Context, *lakeformation.DeleteRLSPolicyInput, ...func(*lakeformation.Options)) (*lakeformation.DeleteRLSPolicyOutput, error)
}

func (s *Sweeper) runName(name string) bool { return strings.HasPrefix(name, s.Prefix+"-") }

// reconcilers deletes the reconciler's event rules first, so nothing invokes the function while it
// goes, then the function, queue, alarms, and log group. Every part runs even if one fails.
func (s *Sweeper) reconcilers(ctx context.Context) error {
	var errs []error
	for _, fn := range []func(context.Context) error{s.eventRules, s.functions, s.queues, s.alarms, s.logGroups} {
		errs = append(errs, fn(ctx))
	}
	return errors.Join(errs...)
}

func (s *Sweeper) eventRules(ctx context.Context) error {
	if s.Events == nil {
		return nil
	}
	var token *string
	for {
		page, err := s.Events.ListRules(ctx, &eventbridge.ListRulesInput{NamePrefix: aws.String(s.Prefix + "-"), NextToken: token})
		if err != nil {
			return err
		}
		for _, r := range page.Rules {
			if !s.runName(aws.ToString(r.Name)) {
				continue
			}
			if err := s.deleteRule(ctx, r.Name); err != nil {
				return err
			}
		}
		if token = page.NextToken; token == nil {
			return nil
		}
	}
}

func (s *Sweeper) deleteRule(ctx context.Context, name *string) error {
	targets, err := s.Events.ListTargetsByRule(ctx, &eventbridge.ListTargetsByRuleInput{Rule: name})
	if err != nil && !notFound(err) {
		return err
	}
	if targets != nil && len(targets.Targets) > 0 {
		var ids []string
		for _, t := range targets.Targets {
			ids = append(ids, aws.ToString(t.Id))
		}
		if _, err := s.Events.RemoveTargets(ctx, &eventbridge.RemoveTargetsInput{Rule: name, Ids: ids, Force: true}); err != nil && !notFound(err) {
			return err
		}
	}
	s.logf("delete event rule %s", aws.ToString(name))
	if _, err := s.Events.DeleteRule(ctx, &eventbridge.DeleteRuleInput{Name: name, Force: true}); err != nil && !notFound(err) {
		return err
	}
	return nil
}

func (s *Sweeper) functions(ctx context.Context) error {
	if s.Lambda == nil {
		return nil
	}
	var marker *string
	for {
		page, err := s.Lambda.ListFunctions(ctx, &lambda.ListFunctionsInput{Marker: marker})
		if err != nil {
			return err
		}
		for _, f := range page.Functions {
			if !s.runName(aws.ToString(f.FunctionName)) {
				continue
			}
			s.logf("delete function %s", aws.ToString(f.FunctionName))
			if _, err := s.Lambda.DeleteFunction(ctx, &lambda.DeleteFunctionInput{FunctionName: f.FunctionName}); err != nil && !notFound(err) {
				return err
			}
		}
		if marker = page.NextMarker; marker == nil {
			return nil
		}
	}
}

func (s *Sweeper) queues(ctx context.Context) error {
	if s.SQS == nil {
		return nil
	}
	var token *string
	for {
		page, err := s.SQS.ListQueues(ctx, &sqs.ListQueuesInput{QueueNamePrefix: aws.String(s.Prefix + "-"), NextToken: token})
		if err != nil {
			return err
		}
		for _, url := range page.QueueUrls {
			// The prefix filter is server-side; the name check keeps a wider match from slipping by
			if !s.runName(url[strings.LastIndex(url, "/")+1:]) {
				continue
			}
			s.logf("delete queue %s", url)
			if _, err := s.SQS.DeleteQueue(ctx, &sqs.DeleteQueueInput{QueueUrl: aws.String(url)}); err != nil && !notFound(err) {
				return err
			}
		}
		if token = page.NextToken; token == nil {
			return nil
		}
	}
}

func (s *Sweeper) alarms(ctx context.Context) error {
	if s.Alarms == nil {
		return nil
	}
	var token *string
	for {
		page, err := s.Alarms.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{AlarmNamePrefix: aws.String(s.Prefix + "-"), NextToken: token})
		if err != nil {
			return err
		}
		var names []string
		for _, a := range page.MetricAlarms {
			if s.runName(aws.ToString(a.AlarmName)) {
				names = append(names, aws.ToString(a.AlarmName))
			}
		}
		if len(names) > 0 {
			s.logf("delete alarms %v", names)
			if _, err := s.Alarms.DeleteAlarms(ctx, &cloudwatch.DeleteAlarmsInput{AlarmNames: names}); err != nil && !notFound(err) {
				return err
			}
		}
		if token = page.NextToken; token == nil {
			return nil
		}
	}
}

func (s *Sweeper) logGroups(ctx context.Context) error {
	if s.Logs == nil {
		return nil
	}
	prefix := "/aws/lambda/" + s.Prefix + "-"
	var token *string
	for {
		page, err := s.Logs.DescribeLogGroups(ctx, &cloudwatchlogs.DescribeLogGroupsInput{LogGroupNamePrefix: aws.String(prefix), NextToken: token})
		if err != nil {
			return err
		}
		for _, g := range page.LogGroups {
			if !strings.HasPrefix(aws.ToString(g.LogGroupName), prefix) {
				continue
			}
			s.logf("delete log group %s", aws.ToString(g.LogGroupName))
			if _, err := s.Logs.DeleteLogGroup(ctx, &cloudwatchlogs.DeleteLogGroupInput{LogGroupName: g.LogGroupName}); err != nil && !notFound(err) {
				return err
			}
		}
		if token = page.NextToken; token == nil {
			return nil
		}
	}
}

// rlsPolicies detaches and deletes the run's RLS policies. It runs before the LF-tags step,
// because the attachments name the run's tags.
func (s *Sweeper) rlsPolicies(ctx context.Context) error {
	if s.RLS == nil {
		return nil
	}
	var token *string
	for {
		page, err := s.RLS.ListRLSPolicies(ctx, &lakeformation.ListRLSPoliciesInput{NextToken: token})
		if err != nil {
			return err
		}
		for _, p := range page.RLSPolicies {
			if !s.runName(aws.ToString(p.Name)) {
				continue
			}
			if err := s.deleteRLSPolicy(ctx, p.Name); err != nil {
				return err
			}
		}
		if token = page.NextToken; token == nil {
			return nil
		}
	}
}

func (s *Sweeper) deleteRLSPolicy(ctx context.Context, name *string) error {
	var token *string
	for {
		page, err := s.RLS.ListRLSPolicyAttachments(ctx, &lakeformation.ListRLSPolicyAttachmentsInput{PolicyName: name, NextToken: token})
		if err != nil {
			if notFound(err) {
				return nil
			}
			return err
		}
		for _, a := range page.RLSPolicyAttachments {
			s.logf("detach RLS policy %s from %s", aws.ToString(name), aws.ToString(a.Principal.DataLakePrincipalIdentifier))
			if _, err := s.RLS.DetachRLSPolicy(ctx, &lakeformation.DetachRLSPolicyInput{
				Name: name, Principal: a.Principal, Resource: a.Resource, Condition: a.Condition,
			}); err != nil && !notFound(err) {
				return err
			}
		}
		if token = page.NextToken; token == nil {
			break
		}
	}
	s.logf("delete RLS policy %s", aws.ToString(name))
	if _, err := s.RLS.DeleteRLSPolicy(ctx, &lakeformation.DeleteRLSPolicyInput{Name: name}); err != nil && !notFound(err) {
		return err
	}
	return nil
}
