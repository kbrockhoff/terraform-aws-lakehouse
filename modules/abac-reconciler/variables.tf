variable "name" {
  description = "Function, role, and log group name: <prefix>-<tenant>-abac-reconciler."
  type        = string

  # The key policy and deployer patterns match this suffix
  validation {
    condition     = endswith(var.name, "-abac-reconciler") && length(var.name) <= 64
    error_message = "name must end with -abac-reconciler and be at most 64 characters."
  }
}

variable "tenant" {
  description = "Tenant name."
  type        = string
}

variable "account_id" {
  description = "Deployment account ID."
  type        = string
}

variable "partition" {
  description = "AWS partition."
  type        = string
}

variable "region" {
  description = "AWS Region."
  type        = string
}

variable "desired_state" {
  description = "The tenant's desired state, rendered to desired.json in the function package (spec 004 T024)."
  type        = any
}

variable "zone_catalog_ids" {
  description = "Bucket catalog ID per tenant zone (<account>:s3tablescatalog/<bucket>)."
  type        = map(string)
}

variable "database_name" {
  description = "The tenant's database (namespace) name in each zone catalog."
  type        = string
}

variable "kms_key_arn" {
  description = "Platform KMS key for the log group and the dead-letter queue."
  type        = string
}

variable "log_retention_days" {
  description = "Reconciler log retention in days."
  type        = number
}

variable "schedule_expression" {
  description = "Safety-net reconcile schedule (EventBridge rate or cron expression)."
  type        = string

  validation {
    condition     = can(regex("^(rate|cron)\\(", var.schedule_expression))
    error_message = "schedule_expression must be an EventBridge rate(...) or cron(...) expression."
  }
}

variable "alarms_enabled" {
  description = "Create the error, dead-letter, and staleness alarms."
  type        = bool
}

variable "alarm_sns_topic_arn" {
  description = "SNS topic for alarm actions."
  type        = string
  default     = ""
}

variable "grants_ready" {
  description = "IDs of the reconciler's Lake Formation scope grants. Included in the invocation input, so the reconcile runs after them and the destroy-time revoke_all runs before they are removed."
  type        = list(string)
  default     = []
}

variable "role_name" {
  description = "Existing execution role to use, created by the caller with this module's trust (role_trust_json output pattern); empty creates the role here. The platform root creates it, because it must be a read-only admin before the tenant applies (sandbox run 6cc59a)."
  type        = string
  default     = ""
}

variable "permissions_boundary_arn" {
  description = "Permissions boundary for the execution role; empty for none."
  type        = string
  default     = ""
}

variable "tags" {
  description = "Tags for every resource."
  type        = map(string)
  default     = {}
}
