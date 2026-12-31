# Placeholder principals in account 123456789012. Plans do not resolve them; replace them before
# applying.
tenants = {
  sales = {
    owner       = "sales-data@example.com"
    sensitivity = "confidential"
    regulations = ["gdpr"]
    domain      = "sales"
    stewards    = ["arn:aws:iam::123456789012:role/sales-steward"]
    writers = {
      ingest = {
        principal_arn = "arn:aws:iam::123456789012:role/sales-ingest"
        zones         = ["raw", "curated"]
      }
    }
    readers = {
      semantic = {
        principal_arn      = "arn:aws:iam::123456789012:role/semantic-layer"
        zones              = ["consumption"]
        sensitivity_values = ["public", "internal"]
      }
      gdpranalyst = {
        principal_arn      = "arn:aws:iam::123456789012:role/sales-gdpr-analyst"
        sensitivity_values = ["public", "internal", "confidential"]
        regulations        = ["gdpr"]
      }
    }
    # Schema-only personas: a catalog browser, and a migration role that creates tables and alters
    # the ones stewards tag with the tenant's metadata-writer key
    metadata_readers = {
      catalog = {
        principal_arn = "arn:aws:iam::123456789012:role/data-catalog-browser"
      }
    }
    metadata_writers = {
      schema = {
        principal_arn = "arn:aws:iam::123456789012:role/sales-schema-migrator"
        zones         = ["curated"]
      }
    }
    row_filters = {
      eu = {
        reader                = "gdpranalyst"
        zone                  = "curated"
        table                 = "orders"
        row_filter_expression = "region = 'EU'"
      }
    }
    # Read-only, label-scoped share of the consumption zone with an approved consumer account
    shares = {
      partner = {
        account_id         = "111122223333"
        sensitivity_values = ["public", "internal"]
      }
    }
    # Attribute-based access from identity session tags (spec 004). department_domain chains into
    # one attribute role per domain; clearance_sensitivity uses conditioned native grants, managed
    # by the tenant's reconciler. Eligible roles must carry the IAM tag
    # lakehouse:abac-eligible:sales = true for native grants (abac_eligibility_tag output). Eligible
    # principals must be in the deployment account: main.tf replaces ACCOUNT_ID.
    attribute_mappings = {
      department_domain = {
        session_tag_key     = "Department"
        label               = "domain"
        values              = { Finance = ["finance"], FinOps = ["finance", "operations"] }
        zones               = ["consumption"]
        method              = "attribute_role"
        eligible_principals = ["arn:aws:iam::ACCOUNT_ID:role/sales-analyst"]
        sensitivity_values  = ["public", "internal"]
        trusted_tag_sources = ["arn:aws:iam::ACCOUNT_ID:saml-provider/corporate-idp"]
      }
      clearance_sensitivity = {
        session_tag_key     = "Clearance"
        label               = "sensitivity"
        values              = { L1 = ["public"], L2 = ["public", "internal"], L3 = ["public", "internal", "confidential"] }
        eligible_principals = ["arn:aws:iam::ACCOUNT_ID:role/sales-bi"]
        trusted_tag_sources = ["arn:aws:iam::ACCOUNT_ID:saml-provider/corporate-idp"]
      }
    }
  }

  finance = {
    owner                          = "finance-data@example.com"
    sensitivity                    = "confidential"
    domain                         = "finance"
    bytes_scanned_cutoff_per_query = 107374182400 # 100 GB
    readers = {
      semantic = {
        principal_arn      = "arn:aws:iam::123456789012:role/semantic-layer"
        zones              = ["consumption"]
        sensitivity_values = ["public", "internal"]
      }
      controller = {
        principal_arn      = "arn:aws:iam::123456789012:role/finance-controller"
        sensitivity_values = ["public", "internal", "confidential"]
        domains            = ["finance"]
      }
    }
  }

  # compliance_frameworks comes from var.claims_compliance_frameworks (default ["HIPAA"])
  claims = {
    owner       = "claims-data@example.com"
    sensitivity = "restricted"
    regulations = ["hipaa", "gdpr"]
    domain      = "health"
    stewards    = ["arn:aws:iam::123456789012:role/claims-steward"]
    writers = {
      ingest = {
        principal_arn = "arn:aws:iam::123456789012:role/claims-ingest"
      }
    }
    readers = {
      adjuster = {
        principal_arn      = "arn:aws:iam::123456789012:role/claims-adjuster"
        sensitivity_values = ["public", "internal", "confidential", "restricted"]
        regulations        = ["hipaa", "gdpr"]
      }
    }
  }
}
