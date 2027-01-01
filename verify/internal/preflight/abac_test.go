package preflight

import (
	"context"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lakeformation"
	lftypes "github.com/aws/aws-sdk-go-v2/service/lakeformation/types"

	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/manifest"
)

type grantsLF struct {
	LFAPI
	pages [][]lftypes.PrincipalResourcePermissions
	in    []*lakeformation.ListPermissionsInput
}

func (g *grantsLF) ListPermissions(_ context.Context, in *lakeformation.ListPermissionsInput, _ ...func(*lakeformation.Options)) (*lakeformation.ListPermissionsOutput, error) {
	g.in = append(g.in, in)
	i := len(g.in) - 1
	out := &lakeformation.ListPermissionsOutput{PrincipalResourcePermissions: g.pages[i]}
	if i+1 < len(g.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

// TestAbacLeftovers: only conditioned grants to IAMPrincipals on the run's catalogs count, across
// pages, and the request carries no principal filter, which Lake Formation refuses without a
// resource (T054, run 6cc59a)
func TestAbacLeftovers(t *testing.T) {
	m := &manifest.Manifest{AccountID: "123456789012"}
	m.Styles.Label.Namespaces = map[string]manifest.Namespace{"alpha/curated": {CatalogID: "123456789012:s3tablescatalog/lfv-abc123-curated"}}
	run := aws.String("123456789012:s3tablescatalog/lfv-abc123-curated")
	other := aws.String("123456789012:s3tablescatalog/someone-else")
	iam := &lftypes.DataLakePrincipal{DataLakePrincipalIdentifier: aws.String("123456789012:IAMPrincipals")}
	role := &lftypes.DataLakePrincipal{DataLakePrincipalIdentifier: aws.String("arn:aws:iam::123456789012:role/x")}
	cond := &lftypes.Condition{Expression: aws.String(`context.iam.principalTags["lakehouse:abac-eligible:alpha"] == "true"`)}
	lf := &grantsLF{pages: [][]lftypes.PrincipalResourcePermissions{
		{
			// The module's one-time catalog DESCRIBE has no condition
			{Principal: iam, Resource: &lftypes.Resource{Catalog: &lftypes.CatalogResource{Id: run}}, Permissions: []lftypes.Permission{lftypes.PermissionDescribe}},
			{Principal: iam, Resource: &lftypes.Resource{Database: &lftypes.DatabaseResource{CatalogId: other, Name: aws.String("x")}}, Condition: cond},
		},
		{
			// A conditioned grant to another principal is not the reconciler's
			{Principal: role, Resource: &lftypes.Resource{Table: &lftypes.TableResource{CatalogId: run, DatabaseName: aws.String("alpha"), Name: aws.String("x")}}, Condition: cond},
			{Principal: iam, Resource: &lftypes.Resource{TableWithColumns: &lftypes.TableWithColumnsResource{CatalogId: run, DatabaseName: aws.String("alpha"), Name: aws.String("fin_orders"), ColumnNames: []string{"order_id"}}},
				Permissions: []lftypes.Permission{lftypes.PermissionSelect}, Condition: cond},
		},
	}}
	got, err := AbacLeftovers(context.Background(), lf, m)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], "columns alpha.fin_orders(order_id)") {
		t.Errorf("leftovers: %v", got)
	}
	if lf.in[0].Principal != nil || aws.ToString(lf.in[1].NextToken) != "next" {
		t.Errorf("requests: %+v", lf.in)
	}
}
