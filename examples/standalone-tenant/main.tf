# Main AWS provider - uses the current region
provider "aws" {}

# Pricing provider - always uses us-east-1 where the AWS Pricing API is available
provider "aws" {
  alias  = "pricing"
  region = "us-east-1"
}

locals {
  # Generated attribute mappings (spec 004 FR-001): authztools writes one
  # tenants/<tenant>.abac.auto.tfvars.json per tenant. Terraform auto-loads tfvars only from the root
  # directory, and a variable set by several files keeps only the last, so they are merged here.
  abac_files = var.abac_generated_enabled ? fileset("${path.root}/tenants", "*.abac.auto.tfvars.json") : []
  # Eligible principals and tag sources must be in the platform account
  tenant_merged = merge(var.tenants["sales"], var.tenant_overrides)
  tenant = merge(local.tenant_merged, {
    attribute_mappings = jsondecode(replace(jsonencode(try(local.tenant_merged.attribute_mappings, {})), "ACCOUNT_ID", var.platform_contract.account_id))
  })
  abac_attribute_mappings = jsondecode(replace(jsonencode(merge([
    for f in local.abac_files : jsondecode(file("${path.root}/tenants/${f}")).abac_attribute_mappings
  ]...)), "ACCOUNT_ID", var.platform_contract.account_id))
  extra_abac_attribute_mappings = jsondecode(replace(jsonencode(var.extra_abac_attribute_mappings), "ACCOUNT_ID", var.platform_contract.account_id))
}

# A tenant provisioned by its own pipeline, with its own state. In production, read the contract
# from the platform's remote state or SSM parameter (see README); here it comes from the
# platform_contract.auto.tfvars.json fixture.
module "tenant" {
  source = "../../modules/tenant"

  providers = {
    aws         = aws
    aws.pricing = aws.pricing
  }

  platform              = var.platform_contract
  name                  = "sales"
  tenant                = local.tenant
  verify_deployer_admin = var.verify_deployer_admin
  # A standalone tenant uses only its own entry; any other tenant key fails validation
  abac_attribute_mappings = merge({ for t, m in local.abac_attribute_mappings : t => m if t == "sales" }, local.extra_abac_attribute_mappings)
}
