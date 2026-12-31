variable "eligible_principals" {
  description = "IAM role or user ARNs allowed to assume the attribute role."
  type        = list(string)

  validation {
    condition     = length(var.eligible_principals) > 0
    error_message = "eligible_principals must not be empty."
  }
}

variable "tag_key" {
  description = "The mapped session tag key whose value selects this attribute role."
  type        = string
}

variable "tag_values" {
  description = "The session tag values whose translation includes this role's label value."
  type        = list(string)

  validation {
    condition     = length(var.tag_values) > 0
    error_message = "tag_values must not be empty."
  }
}

variable "required_tags" {
  description = "Further session tag keys and their allowed values, all required (ANDed) on the assuming session (spec 004 D4)."
  type        = map(list(string))
  default     = {}
  nullable    = false
}

variable "mapped_tag_keys" {
  description = "Every session tag key the tenant's mappings read (mapped, required, and row-filter keys). No eligible session may set or pass them through to this role."
  type        = list(string)
}

variable "federated_providers" {
  description = "IAM SAML or OIDC provider ARNs the eligible session must come from (aws:FederatedProvider, plan D1). Empty disables the condition; the sandbox could not confirm the key, so the tenant module passes []."
  type        = list(string)
  default     = []
  nullable    = false
}
