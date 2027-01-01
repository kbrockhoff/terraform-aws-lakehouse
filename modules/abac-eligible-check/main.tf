# ----
# Eligible-role trust check (spec 004 FR-013, T035, T078)
# ----

# A check block allows one scoped data source, so the tenant calls this module once per eligible
# role. Scoped: a missing or unreadable role is a warning, never a plan failure (analysis C2). The
# expressions are inline because a scoped data source cannot be referenced outside its check.
check "abac_eligible_trust" {
  data "aws_iam_role" "eligible" {
    name = var.role_name
  }

  assert {
    condition     = length(var.trusted_tag_sources) > 0
    error_message = "Tenant ${var.tenant}, mappings ${join(", ", var.mappings)}: role ${var.role_arn} has no trusted_tag_sources, so nothing limits who may set its mapped session tags. Declare trusted_tag_sources and apply the abac_trust_statements output to the role."
  }

  # Every principal an Allow statement lets call sts:TagSession must be a declared source
  assert {
    condition = length(flatten([
      for s in try(flatten([jsondecode(data.aws_iam_role.eligible.assume_role_policy).Statement]), []) : [
        for p in try(flatten([for kind, v in s.Principal : flatten([v])]), [tostring(s.Principal)]) : p
        if !contains(var.trusted_tag_sources, p)
      ]
      if try(s.Effect, "") == "Allow" && length(setintersection(toset(flatten([try(s.Action, [])])), toset(["sts:TagSession", "sts:*", "*"]))) > 0
    ])) == 0
    error_message = "Tenant ${var.tenant}, mappings ${join(", ", var.mappings)}: the trust policy of ${var.role_arn} allows sts:TagSession to principals outside trusted_tag_sources, who could set the mapped session tags. Apply the abac_trust_statements output to the role. An SCP denying sts:TagSession with lakehouse:* keys is also required (README, Trusted Session Tag Prerequisites)."
  }

  # native_grant conditions start with the eligibility tag (FR-007)
  assert {
    condition     = var.eligibility_tag == null || try(data.aws_iam_role.eligible.tags[var.eligibility_tag.key], "") == try(var.eligibility_tag.value, "")
    error_message = "Tenant ${var.tenant}, mappings ${join(", ", var.mappings)}: role ${var.role_arn} lacks the IAM tag ${try(var.eligibility_tag.key, "")} = ${try(var.eligibility_tag.value, "")}, so the native grants never apply to its sessions. Its owner must tag the role (abac_eligibility_tag output). An SCP denying sts:TagSession with lakehouse:* keys is required, or any role could claim the tag on its own session (README, Trusted Session Tag Prerequisites)."
  }
}
