package preflight

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lakeformation"
	lftypes "github.com/aws/aws-sdk-go-v2/service/lakeformation/types"

	"github.com/kbrockhoff/terraform-aws-lakehouse/verify/internal/manifest"
)

// AbacLeftovers lists the conditioned grants to the account's IAM principals that remain on the
// run's catalogs once the fixture has removed its native mappings (spec 004 FR-018, Operational
// Validation 6). The reconciler revokes them when its mapping is deleted, so any entry is a
// failure. Grants are scoped to the run by catalog: every label-style catalog is a bucket of the
// run.
func AbacLeftovers(ctx context.Context, lf LFAPI, m *manifest.Manifest) ([]string, error) {
	catalogs := map[string]bool{}
	for _, ns := range m.Styles.Label.Namespaces {
		catalogs[ns.CatalogID] = true
	}
	var out []string
	// ListPermissions refuses a principal filter without a resource (sandbox run 6cc59a), so the
	// whole list is read and filtered here
	principal := m.AccountID + ":IAMPrincipals"
	in := &lakeformation.ListPermissionsInput{}
	for {
		page, err := lf.ListPermissions(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list grants to %s:IAMPrincipals: %w", m.AccountID, err)
		}
		for _, p := range page.PrincipalResourcePermissions {
			if p.Principal == nil || aws.ToString(p.Principal.DataLakePrincipalIdentifier) != principal ||
				p.Condition == nil || aws.ToString(p.Condition.Expression) == "" {
				continue
			}
			catalog, label := grantResource(p.Resource)
			if !catalogs[catalog] {
				continue
			}
			out = append(out, fmt.Sprintf("%s %v when %s", label, p.Permissions, aws.ToString(p.Condition.Expression)))
		}
		if page.NextToken == nil {
			break
		}
		in.NextToken = page.NextToken
	}
	sort.Strings(out)
	return out, nil
}

// grantResource returns a grant's catalog ID and a readable name for it.
func grantResource(r *lftypes.Resource) (string, string) {
	switch {
	case r == nil:
		return "", ""
	case r.Database != nil:
		return aws.ToString(r.Database.CatalogId), "database " + aws.ToString(r.Database.Name)
	case r.Table != nil:
		name := aws.ToString(r.Table.Name)
		if r.Table.TableWildcard != nil {
			name = "*"
		}
		return aws.ToString(r.Table.CatalogId), "table " + aws.ToString(r.Table.DatabaseName) + "." + name
	case r.TableWithColumns != nil:
		t := r.TableWithColumns
		return aws.ToString(t.CatalogId), "columns " + aws.ToString(t.DatabaseName) + "." + aws.ToString(t.Name) + "(" + strings.Join(t.ColumnNames, ",") + ")"
	case r.Catalog != nil:
		return aws.ToString(r.Catalog.Id), "catalog " + aws.ToString(r.Catalog.Id)
	}
	return "", "other resource"
}
