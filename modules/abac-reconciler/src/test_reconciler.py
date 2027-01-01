"""Offline tests for reconciler.py (spec 004, tasks T026, T069, T074, T076).

The Lake Formation and Glue clients are replaced by a small stateful fake rather than botocore
Stubber: the reconciler's correctness is about what it lists, grants, and revokes across runs, which
a fake that keeps grants and RLS policies checks directly, and the tests then need neither boto3
nor credentials (python3 -I -m unittest).
"""

import copy
import io
import json
import os
import tempfile
import unittest
from contextlib import redirect_stdout

import reconciler as r

ACCT = "111122223333"
CAT = f"{ACCT}:s3tablescatalog/p-consumption"
CAT_RAW = f"{ACCT}:s3tablescatalog/p-raw"
SENS, DOM, ZONE, TEN = "p-sensitivity", "p-domain", "p-zone", "p-tenant-sales"
REGS = {"gdpr": "p-reg-gdpr", "hipaa": "p-reg-hipaa"}
IAMP = f"{ACCT}:IAMPrincipals"


def base_state():
    return {
        "version": 1,
        "tenant": "sales",
        "account_id": ACCT,
        "name_prefix": "p",
        "tenant_tag": {"key": TEN, "value": "member"},
        "zone_key": ZONE,
        "zones": {"consumption": {"catalog_id": CAT, "database": "sales"}, "raw": {"catalog_id": CAT_RAW, "database": "sales"}},
        "lf_keys": {"sensitivity": SENS, "domain": DOM, "regulations": REGS},
        "sensitivity_order": ["public", "internal", "confidential", "restricted"],
        "eligibility_tag": "lakehouse:abac-eligible:sales",
        "mappings": {
            "dept": {
                "session_tag_key": "Department",
                "label": "domain",
                "values": {"Sales": ["sales"], "Finance": ["finance"]},
                "zones": ["consumption"],
                "eligible_principals": [f"arn:aws:iam::{ACCT}:role/analyst", f"arn:aws:iam::{ACCT}:role/bi"],
                "sensitivity_values": ["public", "internal"],
                "regulations": [],
                "domains": None,
                "require_session_tags": {},
                "row_filter": None,
            }
        },
    }


def tag(key, value):
    return {"CatalogId": ACCT, "TagKey": key, "TagValues": [value]}


DB_TAGS = [tag(TEN, "member"), tag(SENS, "confidential"), tag(DOM, "sales"), tag(REGS["gdpr"], "no"), tag(REGS["hipaa"], "no")]


class NotFound(Exception):
    pass


class FakeGlue:
    class exceptions:  # noqa: N801 - mirrors the boto3 client attribute
        EntityNotFoundException = NotFound

    def __init__(self, tables):
        self.tables = tables  # {(catalog, db): [{"Name":..., "columns": [...]}]}

    def get_tables(self, CatalogId, DatabaseName, NextToken=None):  # noqa: N803
        if (CatalogId, DatabaseName) not in self.tables:
            raise NotFound()
        return {"TableList": [{"Name": t["Name"], "StorageDescriptor": {"Columns": [{"Name": c} for c in t["columns"]]}}
                              for t in self.tables[(CatalogId, DatabaseName)]]}


class FakeLF:
    def __init__(self, table_tags=None):
        self.grants = []
        self.table_tags = table_tags or {}  # name -> (table tags, {column: tags})
        self.rls = {}  # name -> policy
        self.attachments = []  # dicts with PolicyName, Principal, Resource, DefaultRLSPolicy
        self.calls = []

    def _log(self, name, **kw):
        self.calls.append((name, copy.deepcopy(kw)))

    # Grants
    @staticmethod
    def _table_of(res):
        t = res.get("Table") or res.get("TableWithColumns")
        return None if t is None else (t["CatalogId"], t["DatabaseName"], t.get("Name"))

    def list_permissions(self, Resource, NextToken=None):  # noqa: N803
        self._log("list_permissions", Resource=Resource)
        if "Database" in Resource:
            hits = [g for g in self.grants if g["Resource"].get("Database") == Resource["Database"]]
        else:
            want = self._table_of(Resource)
            hits = [g for g in self.grants if self._table_of(g["Resource"]) == want]
        return {"PrincipalResourcePermissions": copy.deepcopy(hits)}

    def grant_permissions(self, Principal, Resource, Permissions, Condition=None, PermissionsWithGrantOption=None):  # noqa: N803
        self._log("grant_permissions", Principal=Principal, Resource=Resource, Permissions=Permissions, Condition=Condition,
                  PermissionsWithGrantOption=PermissionsWithGrantOption)
        entry = {"Principal": Principal, "Resource": Resource, "Permissions": Permissions}
        if Condition:
            entry["Condition"] = Condition
        self.grants.append(copy.deepcopy(entry))

    def revoke_permissions(self, Principal, Resource, Permissions, Condition=None):  # noqa: N803
        self._log("revoke_permissions", Principal=Principal, Resource=Resource, Permissions=Permissions, Condition=Condition)
        before = len(self.grants)
        self.grants = [g for g in self.grants if not (g["Principal"] == Principal and g["Resource"] == Resource and
                                                       g.get("Condition") == Condition)]
        assert len(self.grants) == before - 1, "revoked a grant that does not exist"

    def get_resource_lf_tags(self, Resource, ShowAssignedLFTags):  # noqa: N803
        name = Resource["Table"]["Name"]
        table, columns = self.table_tags.get(name, ([], {}))
        return {"LFTagOnDatabase": DB_TAGS, "LFTagsOnTable": table,
                "LFTagsOnColumns": [{"Name": c, "LFTags": t} for c, t in columns.items()]}

    # RLS
    def list_rls_policies(self, NextToken=None):  # noqa: N803
        return {"RLSPolicies": copy.deepcopy(list(self.rls.values()))}

    def create_rls_policy(self, Name, AttachmentColumns, FilterExpression):  # noqa: N803
        self._log("create_rls_policy", Name=Name, FilterExpression=FilterExpression)
        self.rls[Name] = {"Name": Name, "AttachmentColumns": AttachmentColumns, "FilterExpression": FilterExpression}

    def update_rls_policy(self, Name, FilterExpression):  # noqa: N803
        self._log("update_rls_policy", Name=Name, FilterExpression=FilterExpression)
        self.rls[Name]["FilterExpression"] = FilterExpression

    def delete_rls_policy(self, Name):  # noqa: N803
        self._log("delete_rls_policy", Name=Name)
        assert not [a for a in self.attachments if a["PolicyName"] == Name], "policy deleted while attached"
        del self.rls[Name]

    def list_rls_policy_attachments(self, PolicyName, NextToken=None):  # noqa: N803
        return {"RLSPolicyAttachments": copy.deepcopy([a for a in self.attachments if a["PolicyName"] == PolicyName])}

    def attach_rls_policy(self, Name, Principal, Resource, Condition=None, SetDefault=False):  # noqa: N803
        self._log("attach_rls_policy", Name=Name, Principal=Principal, Resource=Resource, Condition=Condition, SetDefault=SetDefault)
        self.attachments.append({"PolicyName": Name, "Principal": Principal, "Resource": copy.deepcopy(Resource), "DefaultRLSPolicy": False})

    def detach_rls_policy(self, Name, Principal, Resource, Condition=None, RemoveDefault=False):  # noqa: N803
        self._log("detach_rls_policy", Name=Name, Principal=Principal)
        self.attachments = [a for a in self.attachments if not (a["PolicyName"] == Name and a["Principal"] == Principal)]

    def mutating_calls(self):
        return [c for c in self.calls if not c[0].startswith(("list", "get"))]


def world(table_tags=None, tables=None):
    tables = tables if tables is not None else {(CAT, "sales"): [{"Name": "orders", "columns": ["id", "amount", "ssn"]}]}
    return FakeLF(table_tags if table_tags is not None else {}), FakeGlue(tables)


def owned(lf, tenant="sales"):
    return [g for g in lf.grants if r.is_owned(g, tenant)]


class ConfigTests(unittest.TestCase):
    def test_malformed_config_makes_no_aws_calls(self):
        lf, glue = world()
        with tempfile.TemporaryDirectory() as d:
            bad = os.path.join(d, "desired.json")
            with open(bad, "w", encoding="utf-8") as f:
                f.write('{"version": 1, "tenant": "sales"}')
            os.environ["CONFIG_PATH"] = bad  # absolute path wins over the module directory
            try:
                with redirect_stdout(io.StringIO()) as out, self.assertRaises(r.ConfigError):
                    r.handler({"action": "reconcile"}, None, lf=lf, glue=glue)
            finally:
                del os.environ["CONFIG_PATH"]
        self.assertEqual(lf.calls, [])
        self.assertIn("ReconcileErrors", out.getvalue())

    def test_unknown_version_and_bad_label_rejected(self):
        s = base_state()
        s["version"] = 2
        with self.assertRaises(r.ConfigError):
            r.validate_desired(s)
        s = base_state()
        s["mappings"]["dept"]["label"] = "tenant"
        with self.assertRaises(r.ConfigError):
            r.validate_desired(s)


class ConditionTests(unittest.TestCase):
    def test_escaping_ordering_eligibility_first_and_marker_last(self):
        c = r.cedar_condition("sales", "lakehouse:abac-eligible:sales", "Dept", ['b"x', "a\\y", "a\\y"])
        self.assertTrue(c.startswith('context.iam.principalTags.hasTag("lakehouse:abac-eligible:sales")'))
        self.assertIn('["a\\\\y", "b\\"x"].contains(context.iam.principalTags.getTag("Dept"))', c)
        self.assertTrue(c.endswith('"lakehouse-abac:sales" == "lakehouse-abac:sales"'))

    def test_required_tags_anded_before_marker(self):
        c = r.cedar_condition("sales", "e", "Dept", ["Sales"], {"Employment": ["Employee"], "Badge": ["Blue", "Red"]})
        self.assertLess(c.index('getTag("Badge")'), c.index('getTag("Employment")'))
        self.assertLess(c.index('getTag("Employment")'), c.index('"lakehouse-abac:sales" =='))
        self.assertTrue(r.is_owned({"Condition": {"Expression": c}}, "sales"))

    def test_marker_is_tenant_specific(self):
        c = r.cedar_condition("finance", "e", "Dept", ["x"])
        self.assertFalse(r.is_owned({"Condition": {"Expression": c}}, "sales"))
        self.assertFalse(r.is_owned({}, "sales"))


class LabelTests(unittest.TestCase):
    def test_inheritance_and_column_override(self):
        table, cols = r.effective_labels([tag(SENS, "internal")], {"id": [], "ssn": [tag(SENS, "restricted")]}, DB_TAGS)
        self.assertEqual(table[SENS], "internal")
        self.assertEqual(cols["id"][SENS], "internal")
        self.assertEqual(cols["ssn"][SENS], "restricted")
        self.assertEqual(cols["id"][DOM], "sales")

    def test_unlabeled_table_inherits_database_ceiling(self):
        _, cols = r.effective_labels([], {"id": []}, DB_TAGS)
        self.assertEqual(cols["id"][SENS], "confidential")


class ReconcileTests(unittest.TestCase):
    def run_once(self, lf, glue, state, **kw):
        with redirect_stdout(io.StringIO()):
            return r.reconcile(lf, glue, state, **kw)

    def test_grants_matching_columns_to_iamprincipals_once(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {"ssn": [tag(SENS, "restricted")]})})
        res = self.run_once(lf, glue, base_state())
        table = [g for g in lf.grants if "TableWithColumns" in g["Resource"]]
        self.assertEqual(len(table), 1, "two eligible principals still give one grant")
        g = table[0]
        self.assertEqual(g["Principal"]["DataLakePrincipalIdentifier"], IAMP)
        self.assertEqual(sorted(g["Resource"]["TableWithColumns"]["ColumnNames"]), ["amount", "id"])
        self.assertEqual(g["Permissions"], ["SELECT"])
        self.assertIn('["Sales"]', g["Condition"]["Expression"])
        self.assertNotIn("Finance", g["Condition"]["Expression"])
        dbs = [g for g in lf.grants if "Database" in g["Resource"]]
        self.assertEqual([d["Resource"]["Database"]["CatalogId"] for d in dbs], [CAT], "only mapping zones")
        self.assertIn('["Finance", "Sales"]', dbs[0]["Condition"]["Expression"])
        self.assertEqual(res["granted"], 2)
        for name, kw in lf.mutating_calls():
            self.assertFalse(kw.get("PermissionsWithGrantOption"), "never grantable")
        # No conditioned table DESCRIBE (sandbox S3)
        self.assertFalse([g for g in lf.grants if "Table" in g["Resource"]])

    def test_idempotent(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        self.run_once(lf, glue, base_state())
        lf.calls.clear()
        res = self.run_once(lf, glue, base_state())
        self.assertEqual((res["granted"], res["revoked"]), (0, 0))
        self.assertEqual(lf.mutating_calls(), [])

    def test_regulation_driven_match(self):
        s = base_state()
        s["mappings"] = {"priv": {
            "session_tag_key": "Privacy", "label": "regulation", "values": {"trained": ["gdpr"]},
            "zones": ["consumption"], "eligible_principals": [f"arn:aws:iam::{ACCT}:role/dpo"],
            "sensitivity_values": ["public", "internal", "confidential"], "regulations": [], "domains": None,
            "require_session_tags": {}, "row_filter": None}}
        lf, glue = world({"orders": ([tag(REGS["gdpr"], "yes")], {}), "claims": ([tag(REGS["hipaa"], "yes")], {})},
                         {(CAT, "sales"): [{"Name": "orders", "columns": ["id"]}, {"Name": "claims", "columns": ["id"]}]})
        self.run_once(lf, glue, s)
        names = sorted(g["Resource"]["TableWithColumns"]["Name"] for g in lf.grants if "TableWithColumns" in g["Resource"])
        self.assertEqual(names, ["orders"], "gdpr table reached, hipaa table not")

    def test_changed_translation_revokes_then_grants(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        s = base_state()
        self.run_once(lf, glue, s)
        s["mappings"]["dept"]["values"] = {"SalesTeam": ["sales"]}
        lf.calls.clear()
        res = self.run_once(lf, glue, s)
        kinds = [c[0] for c in lf.mutating_calls()]
        self.assertEqual(res["revoked"], 2)
        self.assertEqual(res["granted"], 2)
        self.assertLess(max(i for i, k in enumerate(kinds) if k == "revoke_permissions"),
                        min(i for i, k in enumerate(kinds) if k == "grant_permissions"))
        self.assertTrue(all("SalesTeam" in g["Condition"]["Expression"] for g in owned(lf)))

    def test_changed_required_values_replace_grants(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        s = base_state()
        s["mappings"]["dept"]["require_session_tags"] = {"Employment": ["Employee"], "Region": ["EU"]}
        self.run_once(lf, glue, s)
        s["mappings"]["dept"]["require_session_tags"] = {"Employment": ["Employee", "Contractor"], "Region": ["EU"]}
        res = self.run_once(lf, glue, s)
        self.assertEqual((res["revoked"], res["granted"]), (2, 2))
        self.assertTrue(all('["Contractor", "Employee"]' in g["Condition"]["Expression"] for g in owned(lf)))

    def test_removed_mapping_revokes_only_marked_grants(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        static = {"Principal": {"DataLakePrincipalIdentifier": f"arn:aws:iam::{ACCT}:role/reader"},
                  "Resource": {"Database": {"CatalogId": CAT, "Name": "sales"}}, "Permissions": ["DESCRIBE"]}
        lf.grants.append(copy.deepcopy(static))
        s = base_state()
        self.run_once(lf, glue, s)
        s["mappings"] = {}
        res = self.run_once(lf, glue, s)
        self.assertEqual(res["revoked"], 2)
        self.assertEqual(lf.grants, [static], "unconditioned grant untouched")

    def test_removed_principal_grant_found_by_resource_and_revoked(self):
        # A marked grant left for a principal-specific condition no longer in desired.json
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        stale = {"Principal": {"DataLakePrincipalIdentifier": f"arn:aws:iam::{ACCT}:role/departed"},
                 "Resource": {"TableWithColumns": {"CatalogId": CAT, "DatabaseName": "sales", "Name": "orders", "ColumnNames": ["id"]}},
                 "Permissions": ["SELECT"], "Condition": {"Expression": r.cedar_condition("sales", "e", "Department", ["Sales"])}}
        lf.grants.append(copy.deepcopy(stale))
        self.run_once(lf, glue, base_state())
        self.assertNotIn(stale, lf.grants)

    def test_unmarked_conditioned_grant_untouched(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        steward = {"Principal": {"DataLakePrincipalIdentifier": IAMP},
                   "Resource": {"Database": {"CatalogId": CAT, "Name": "sales"}}, "Permissions": ["DESCRIBE"],
                   "Condition": {"Expression": 'context.iam.principalTags.hasTag("Department")'}}
        lf.grants.append(copy.deepcopy(steward))
        s = base_state()
        self.run_once(lf, glue, s)
        self.run_once(lf, glue, s, revoke_all=True)
        self.assertEqual(lf.grants, [steward])

    def test_other_tenant_marker_untouched(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        other = {"Principal": {"DataLakePrincipalIdentifier": IAMP},
                 "Resource": {"Database": {"CatalogId": CAT, "Name": "sales"}}, "Permissions": ["DESCRIBE"],
                 "Condition": {"Expression": r.cedar_condition("finance", "e", "Department", ["Finance"])}}
        lf.grants.append(copy.deepcopy(other))
        self.run_once(lf, glue, base_state(), revoke_all=True)
        self.assertEqual(lf.grants, [other])

    def test_zone_dropped_from_mapping_is_cleaned_up(self):
        tables = {(CAT, "sales"): [{"Name": "orders", "columns": ["id"]}], (CAT_RAW, "sales"): [{"Name": "events", "columns": ["id"]}]}
        lf, glue = world({}, tables)
        s = base_state()
        s["mappings"]["dept"]["zones"] = ["consumption", "raw"]
        self.run_once(lf, glue, s)
        self.assertTrue([g for g in owned(lf) if CAT_RAW in json.dumps(g["Resource"])])
        s["mappings"]["dept"]["zones"] = ["consumption"]
        self.run_once(lf, glue, s)
        self.assertFalse([g for g in owned(lf) if CAT_RAW in json.dumps(g["Resource"])])

    def test_only_this_tenants_catalogs_are_listed(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        glue.tables[(f"{ACCT}:s3tablescatalog/p-finance", "finance")] = [{"Name": "ledger", "columns": ["id"]}]
        self.run_once(lf, glue, base_state())
        listed = json.dumps([c[1] for c in lf.calls if c[0] == "list_permissions"])
        self.assertNotIn("finance", listed.replace('"Finance"', ""))

    def test_missing_database_is_skipped(self):
        lf, glue = world({}, {})
        res = self.run_once(lf, glue, base_state())
        self.assertEqual(res["tables"], 0)


class RouteTests(unittest.TestCase):
    def test_terraform_delete_and_revoke_all(self):
        self.assertEqual(r.route({"action": "reconcile", "tf": {"action": "delete"}}), "revoke_all")
        self.assertEqual(r.route({"action": "revoke_all"}), "revoke_all")
        self.assertEqual(r.route({"action": "reconcile", "tf": {"action": "create"}}), "reconcile")
        self.assertEqual(r.route({"detail-type": "AWS API Call via CloudTrail"}), "reconcile")
        self.assertEqual(r.route(None), "reconcile")

    def test_handler_revoke_all_on_destroy(self):
        lf, glue = world({"orders": ([tag(SENS, "internal")], {})})
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "desired.json")
            with open(path, "w", encoding="utf-8") as f:
                json.dump(base_state(), f)
            os.environ["CONFIG_PATH"] = path
            try:
                with redirect_stdout(io.StringIO()) as out:
                    r.handler({"action": "reconcile"}, None, lf=lf, glue=glue)
                    res = r.handler({"action": "reconcile", "tf": {"action": "delete"}}, None, lf=lf, glue=glue)
            finally:
                del os.environ["CONFIG_PATH"]
        self.assertEqual(res["action"], "revoke_all")
        self.assertEqual(owned(lf), [])
        self.assertIn("ReconcileSuccess", out.getvalue())


class RowFilterTests(unittest.TestCase):
    def state(self, expression="employee_id = ${context.iam.EmployeeId}", columns=None):
        s = base_state()
        s["mappings"]["dept"]["row_filter"] = {"expression": expression, "columns": columns or {"employee_id": "string"}}
        return s

    def run_once(self, lf, glue, state, **kw):
        with redirect_stdout(io.StringIO()):
            return r.reconcile(lf, glue, state, **kw)

    def test_create_and_attach_per_principal_never_default(self):
        lf, glue = world({}, {})
        res = self.run_once(lf, glue, self.state())
        self.assertEqual(list(lf.rls), ["p-sales-abac-dept"])
        self.assertEqual(res["rls_attached"], 2)
        for name, kw in lf.calls:
            if name == "attach_rls_policy":
                self.assertFalse(kw["SetDefault"])
                self.assertIsNone(kw["Condition"])
                self.assertEqual(kw["Resource"]["LFTagPolicy"]["ResourceType"], "TABLE")
        lf.calls.clear()
        self.run_once(lf, glue, self.state())
        self.assertEqual(lf.mutating_calls(), [], "idempotent")

    def test_update_on_expression_change(self):
        lf, glue = world({}, {})
        self.run_once(lf, glue, self.state())
        res = self.run_once(lf, glue, self.state(expression="emp = ${context.iam.EmployeeId}"))
        self.assertEqual(res["rls_updated"], 1)
        self.assertEqual(lf.rls["p-sales-abac-dept"]["FilterExpression"], "emp = ${context.iam.EmployeeId}")

    def test_column_change_recreates(self):
        lf, glue = world({}, {})
        self.run_once(lf, glue, self.state())
        res = self.run_once(lf, glue, self.state(columns={"emp": "string"}))
        self.assertEqual((res["rls_deleted"], res["rls_created"], res["rls_attached"]), (1, 1, 2))

    def test_extra_attachment_removed_and_default_left(self):
        lf, glue = world({}, {})
        self.run_once(lf, glue, self.state())
        lf.attachments.append({"PolicyName": "p-sales-abac-dept", "Principal": {"DataLakePrincipalIdentifier": f"arn:aws:iam::{ACCT}:role/x"},
                               "Resource": {"Table": {"CatalogId": CAT, "DatabaseName": "sales", "Name": "orders"}}, "DefaultRLSPolicy": False})
        res = self.run_once(lf, glue, self.state())
        self.assertEqual(res["rls_detached"], 1)
        self.assertEqual(len(lf.attachments), 2)

    def test_revoke_all_removes_policies_but_not_other_prefixes(self):
        lf, glue = world({}, {})
        lf.rls["p-finance-abac-x"] = {"Name": "p-finance-abac-x", "AttachmentColumns": [], "FilterExpression": "1=1"}
        self.run_once(lf, glue, self.state())
        self.run_once(lf, glue, self.state(), revoke_all=True)
        self.assertEqual(list(lf.rls), ["p-finance-abac-x"])
        self.assertEqual(lf.attachments, [])

    # Review findings on PR #15: eligibility is tenant-wide, and no grant may exist without its filter

    def readable(self):
        return world({"orders": ([tag(SENS, "internal")], {})})

    def test_attaches_to_every_native_eligible_principal(self):
        s = self.state()
        s["mappings"]["other"] = {**copy.deepcopy(base_state()["mappings"]["dept"]), "session_tag_key": "Team",
                                  "zones": ["raw"], "eligible_principals": [f"arn:aws:iam::{ACCT}:role/dpo"]}
        lf, glue = world({}, {})
        self.run_once(lf, glue, s)
        attached = sorted(a["Principal"]["DataLakePrincipalIdentifier"] for a in lf.attachments)
        self.assertEqual(attached, sorted(f"arn:aws:iam::{ACCT}:role/{n}" for n in ("analyst", "bi", "dpo")),
                         "a principal eligible through another native mapping satisfies this mapping's grants too")

    def test_filter_in_place_before_grants(self):
        lf, glue = self.readable()
        self.run_once(lf, glue, self.state())
        names = [c[0] for c in lf.mutating_calls()]
        self.assertLess(max(i for i, n in enumerate(names) if n == "attach_rls_policy"),
                        min(i for i, n in enumerate(names) if n == "grant_permissions"))

    def test_rls_failure_withholds_and_revokes_filtered_grants(self):
        lf, glue = self.readable()
        self.run_once(lf, glue, self.state())
        self.assertTrue(owned(lf))
        # Someone detaches the filter, and re-attaching fails
        lf.attachments = []

        def fail(**kw):
            raise RuntimeError("AccessDenied")
        lf.attach_rls_policy = fail
        with self.assertRaises(r.RowFilterError):
            self.run_once(lf, glue, self.state())
        self.assertEqual(owned(lf), [], "grants of a mapping whose filter is not attached are revoked")

    def test_rls_failure_keeps_unfiltered_mappings(self):
        s = self.state()
        s["mappings"]["plain"] = {**copy.deepcopy(base_state()["mappings"]["dept"]), "session_tag_key": "Team"}
        lf, glue = self.readable()
        lf.create_rls_policy = lambda **kw: (_ for _ in ()).throw(RuntimeError("AccessDenied"))
        with self.assertRaises(r.RowFilterError):
            self.run_once(lf, glue, s)
        conditions = [g["Condition"]["Expression"] for g in owned(lf)]
        self.assertTrue(conditions and all("Team" in c for c in conditions), conditions)

    def test_column_change_revokes_before_detach_and_regrants(self):
        lf, glue = self.readable()
        self.run_once(lf, glue, self.state())
        before = sorted(map(repr, owned(lf)))
        lf.calls.clear()
        self.run_once(lf, glue, self.state(columns={"emp": "string"}))
        names = [c[0] for c in lf.mutating_calls()]
        self.assertLess(names.index("revoke_permissions"), names.index("detach_rls_policy"))
        self.assertLess(max(i for i, n in enumerate(names) if n == "attach_rls_policy"), names.index("grant_permissions"))
        self.assertEqual(sorted(map(repr, owned(lf))), before)


if __name__ == "__main__":
    unittest.main()
