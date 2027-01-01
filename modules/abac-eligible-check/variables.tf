variable "tenant" {
  description = "Tenant name, for the warning messages."
  type        = string
}

variable "role_name" {
  description = "Name of the eligible role (the last segment of its ARN)."
  type        = string
}

variable "role_arn" {
  description = "ARN of the eligible role, for the warning messages."
  type        = string
}

variable "mappings" {
  description = "Mappings the role is eligible for."
  type        = list(string)
}

variable "trusted_tag_sources" {
  description = "Union of those mappings' trusted_tag_sources."
  type        = list(string)
}

variable "eligibility_tag" {
  description = "The IAM tag a native_grant eligible role must carry ({ key, value }), or null when none of its mappings is native_grant."
  type        = object({ key = string, value = string })
  default     = null
}
