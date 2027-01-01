# Terraform Brockhoff Module Makefile
# Optimized for AI agents to reduce LLM calls and token usage

.PHONY: help validate test clean format docs all status pre-commit lint check security-scan plan-examples destroy-examples test-providers test-defaults test-complete test-enabled-false test-tenancy test-account-settings test-abac test-standalone test-deployer test-secondary test-validation test-verify test-verify-fixture lint-verify lint-reconciler test-abac-reconciler verify-dist verify-build verify-new-run verify-consumer-admin verify-upgrade verify-upgrade-check verify-init verify-up verify-seed verify-run verify-apply verify-down verify-abac-teardown-check verify-full verify-detect verify-cleanup verify-probe verify-probe-audit

# Default target
.DEFAULT_GOAL := help

# Colors for output
CYAN := \033[36m
GREEN := \033[32m
YELLOW := \033[33m
RED := \033[31m
RESET := \033[0m

##@ Help
help: ## Display this help message
	@echo "$(CYAN)Terraform AWS Lakehouse Module$(RESET)"
	@echo "$(CYAN)AI-optimized Makefile for efficient development$(RESET)"
	@echo ""
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make $(CYAN)<target>$(RESET)\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  $(CYAN)%-15s$(RESET) %s\n", $$1, $$2 } /^##@/ { printf "\n$(YELLOW)%s$(RESET)\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Validation
pre-commit: ## Run lightweight validation before commit without push (format, validate, lint, docs)
	@echo "$(CYAN)Running pre-commit checks...$(RESET)"
	@$(MAKE) format
	@$(MAKE) check
	@$(MAKE) lint
	@$(MAKE) docs
	@echo "$(GREEN)✓ Pre-commit checks passed$(RESET)"

validate: ## Run complete validation pipeline before commit with push (format, validate, lint, security scan, test, docs)
	@echo "$(CYAN)Running complete validation pipeline...$(RESET)"
	@$(MAKE) format
	@$(MAKE) check
	@$(MAKE) lint
	@$(MAKE) security-scan
	@$(MAKE) test
	@$(MAKE) test-verify
	@$(MAKE) docs
	@echo "$(GREEN)✓ All validations passed$(RESET)"

check: ## Run Terraform validation on all modules and examples
	@echo "$(CYAN)Validating Terraform configuration...$(RESET)"
	@terraform fmt -check -recursive || (echo "$(RED)✗ Code formatting issues found$(RESET)" && exit 1)
	@echo "$(GREEN)✓ Code formatting OK$(RESET)"
	@for dir in modules/*/; do \
		if grep -qs configuration_aliases "$$dir/versions.tf"; then \
			echo "$(YELLOW)↷ $$dir needs provider aliases; validated through the examples$(RESET)"; \
		elif [ -f "$$dir/main.tf" ] || [ -f "$$dir/variables.tf" ] || [ -f "$$dir/outputs.tf" ]; then \
			echo "$(CYAN)Validating $$dir...$(RESET)"; \
			(cd "$$dir" && terraform init -backend=false && terraform validate) || exit 1; \
			echo "$(GREEN)✓ $$dir validation passed$(RESET)"; \
		fi; \
	done
	@for dir in examples/*/; do \
		echo "$(CYAN)Validating $$dir...$(RESET)"; \
		(cd "$$dir" && terraform init -backend=false && terraform validate) || exit 1; \
		echo "$(GREEN)✓ $$dir validation passed$(RESET)"; \
	done
	@echo "$(CYAN)Validating verify/fixture/...$(RESET)"
	@(cd verify/fixture && terraform init -backend=false && terraform validate) || exit 1
	@echo "$(GREEN)✓ verify/fixture/ validation passed$(RESET)"

format: ## Format all Terraform files
	@echo "$(CYAN)Formatting Terraform files...$(RESET)"
	@terraform fmt -recursive
	@echo "$(GREEN)✓ Formatting complete$(RESET)"

lint: ## Run TFLint on all Terraform files, ShellCheck on scripts/, and gosec on verify/
	@echo "$(CYAN)Running TFLint...$(RESET)"
	@if command -v tflint >/dev/null 2>&1; then \
		tflint --init >/dev/null || exit 1; \
		tflint --recursive --minimum-failure-severity=error || { echo "$(RED)✗ TFLint found errors$(RESET)"; exit 1; }; \
		echo "$(GREEN)✓ TFLint passed$(RESET)"; \
	else \
		echo "$(YELLOW)⚠ TFLint not installed, skipping$(RESET)"; \
	fi
	@echo "$(CYAN)Running ShellCheck...$(RESET)"
	@if command -v shellcheck >/dev/null 2>&1; then \
		shellcheck scripts/*.sh || { echo "$(RED)✗ ShellCheck found issues$(RESET)"; exit 1; }; \
		echo "$(GREEN)✓ ShellCheck passed$(RESET)"; \
	else \
		echo "$(YELLOW)⚠ ShellCheck not installed, skipping...$(RESET)"; \
	fi
	@$(MAKE) -s lint-verify
	@$(MAKE) -s lint-reconciler

# bandit runs pinned through uvx, so it can never be skipped as not installed
BANDIT_VERSION := 1.8.6

lint-reconciler: ## Run bandit on the ABAC reconciler
	@echo "$(CYAN)Running bandit $(BANDIT_VERSION) on modules/abac-reconciler/src...$(RESET)"
	@command -v uvx >/dev/null 2>&1 || { echo "$(RED)✗ uvx is required for bandit: install uv (brew install uv)$(RESET)"; exit 1; }
	@uvx --quiet bandit==$(BANDIT_VERSION) -q -r modules/abac-reconciler/src -x modules/abac-reconciler/src/test_reconciler.py || { echo "$(RED)✗ bandit found issues$(RESET)"; exit 1; }
	@echo "$(GREEN)✓ bandit passed$(RESET)"

# gosec runs pinned through go run, so it needs only Go and can never be skipped as not installed.
# Every finding fails; a suppression needs a #nosec comment with a justification.
GOSEC_VERSION := v2.30.0

lint-verify: ## Run gosec on the lfverify Go code
	@echo "$(CYAN)Running gosec $(GOSEC_VERSION) on verify/...$(RESET)"
	@cd verify && go run github.com/securego/gosec/v2/cmd/gosec@$(GOSEC_VERSION) -quiet ./... || { echo "$(RED)✗ gosec found issues$(RESET)"; exit 1; }
	@echo "$(GREEN)✓ gosec passed$(RESET)"

security-scan: ## Run the Checkov security scan with the same flags as CI (extra flags: CHECKOV_ARGS=...)
	@echo "$(CYAN)Running Checkov...$(RESET)"
	@if command -v checkov >/dev/null 2>&1; then \
		checkov --framework terraform --directory . --output cli --skip-check CKV_AWS_144 --quiet --compact $(CHECKOV_ARGS) \
			|| { echo "$(RED)✗ Checkov found failing checks$(RESET)"; exit 1; }; \
		echo "$(GREEN)✓ Checkov passed$(RESET)"; \
	else \
		echo "$(RED)✗ checkov not installed (pip install checkov or uv tool install checkov)$(RESET)"; exit 1; \
	fi

##@ Testing
# Parallel tests each run terraform init in a temp copy of an example. test-providers initializes
# every test directory once, filling a provider cache and the (uncommitted) lock files the copies
# inherit; the tests then install only from that cache as a filesystem mirror, so their inits never
# contact registry.terraform.io (awslkhs-3fnq).
TF_TEST_CACHE := $(CURDIR)/test/.plugin-cache
TF_TEST_DIRS := $(wildcard examples/*) verify/fixture
TF_TEST_ENV := TF_CLI_CONFIG_FILE=$(TF_TEST_CACHE)/mirror.tfrc

test-providers: ## Fill the provider cache and lock files that tests install from offline
	@mkdir -p $(TF_TEST_CACHE)/providers
	@for dir in $(TF_TEST_DIRS); do \
		TF_PLUGIN_CACHE_DIR=$(TF_TEST_CACHE)/providers TF_DATA_DIR=$(TF_TEST_CACHE)/init/$$dir \
			terraform -chdir=$$dir init -backend=false -input=false -no-color >/dev/null \
			|| { echo "$(RED)✗ terraform init failed for $$dir$(RESET)"; exit 1; }; \
	done
	@printf 'provider_installation {\n  filesystem_mirror {\n    path = "%s"\n  }\n}\n' "$(TF_TEST_CACHE)/providers" > $(TF_TEST_CACHE)/mirror.tfrc
	@echo "$(GREEN)✓ Provider cache ready$(RESET)"

# -I keeps the user site and current directory off sys.path; discover adds the test directory itself
test-abac-reconciler: ## Run the ABAC reconciler unit tests (offline, standard library only)
	@command -v python3 >/dev/null 2>&1 || { echo "$(RED)✗ python3 is required for the reconciler tests$(RESET)"; exit 1; }
	@cd modules/abac-reconciler/src && python3 -I -m unittest discover -v -s . -p 'test_reconciler.py' || { echo "$(RED)✗ Reconciler tests failed$(RESET)"; exit 1; }
	@echo "$(GREEN)✓ Reconciler tests passed$(RESET)"

test: check-aws test-providers test-abac-reconciler ## Run all tests
	@echo "$(CYAN)Running tests...$(RESET)"
	@cd test && go mod tidy
	@cd test && $(TF_TEST_ENV) go test -v -timeout 30m -parallel 4
	@echo "$(GREEN)✓ All tests passed$(RESET)"

test-defaults: check-aws test-providers ## Run only defaults example tests
	@echo "$(CYAN)Running defaults test...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 15m -run 'TestTerraformDefaultsExample|TestCostEstimationDisabled'
	@echo "$(GREEN)✓ Defaults test passed$(RESET)"

test-complete: check-aws test-providers ## Run only complete example tests
	@echo "$(CYAN)Running complete test...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 30m -run 'TestTerraformCompleteExample|TestCompleteExampleSecurityControls|TestComplianceDesignationGatesTenantKeys|TestRowFilterExclusionFollowsPrincipal'
	@echo "$(GREEN)✓ Complete test passed$(RESET)"

test-enabled-false: check-aws test-providers ## Run only enabled=false test
	@echo "$(CYAN)Running enabled=false test...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 15m -run TestEnabledFalse
	@echo "$(GREEN)✓ Enabled=false test passed$(RESET)"

test-tenancy: check-aws test-providers ## Run only tenancy tests (tenant isolation, type sync, zone override)
	@echo "$(CYAN)Running tenancy tests (tenant isolation, type sync, zone override)...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 30m -run 'TestAddingTenantTouchesOnlyThatTenant|TestTenantTypeInSync|TestZoneOverrideWithoutConsumption'
	@echo "$(GREEN)✓ test-tenancy passed$(RESET)"

test-account-settings: check-aws test-providers ## Run only account settings and sharing tests (spec 003)
	@echo "$(CYAN)Running account settings and sharing tests...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 45m -run 'TestOwner|TestDataLake|TestCatalog|TestKey|TestIdentityCenter|TestEphemeral|TestNoCatalog|TestShare|TestNoConsumer|TestRemoving|TestDesignatedTenantShare|TestStandaloneTenantRejectsUnapprovedShare'
	@echo "$(GREEN)✓ test-account-settings passed$(RESET)"

test-abac: check-aws test-providers ## Run only attribute-based access contract tests (spec 004, plan only)
	@echo "$(CYAN)Running ABAC contract tests...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 45m -parallel 4 -run 'TestAbac'
	@echo "$(GREEN)✓ ABAC tests passed$(RESET)"

test-standalone: check-aws test-providers ## Run only standalone tenant tests
	@echo "$(CYAN)Running standalone tenant tests...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 30m -run 'TestStandaloneTenant'
	@echo "$(GREEN)✓ test-standalone passed$(RESET)"

test-deployer: check-aws test-providers ## Run only deployer policy tests
	@echo "$(CYAN)Running deployer policy tests...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 30m -run 'TestDeployerPolicies'
	@echo "$(GREEN)✓ test-deployer passed$(RESET)"

test-secondary: check-aws test-providers ## Run only secondary deployment test (needs LAKEHOUSE_TEST_LF_ADMIN=true)
	@echo "$(CYAN)Running secondary deployment test (needs LAKEHOUSE_TEST_LF_ADMIN=true)...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 30m -run 'TestSecondaryExampleSkipsAccountIntegration'
	@echo "$(GREEN)✓ test-secondary passed$(RESET)"

test-validation: check-aws test-providers ## Run only input validation tests
	@echo "$(CYAN)Running input validation tests...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 30m -run 'TestInvalidInputsFailPlan|TestRegulatedDataInBaselineWarns'
	@echo "$(GREEN)✓ test-validation passed$(RESET)"

test-verify: ## Run lfverify vet and unit tests (offline, no AWS credentials)
	@echo "$(CYAN)Running lfverify unit tests...$(RESET)"
	@cd verify && go vet ./... && go test ./...
	@echo "$(GREEN)✓ test-verify passed$(RESET)"

test-verify-fixture: check-aws test-providers ## Run only the plan-only access-verification fixture tests
	@echo "$(CYAN)Running access-verification fixture tests...$(RESET)"
	@cd test && $(TF_TEST_ENV) go test -v -timeout 20m -run TestVerifyFixture
	@echo "$(GREEN)✓ test-verify-fixture passed$(RESET)"

##@ Access verification (live AWS runs; never part of validate or test)
# Full mode deploys verify/fixture into an allow-listed sandbox (verify/sandbox-accounts.txt),
# runs the persona matrix, and destroys everything. Probe mode observes an existing deployment
# without changing it. See verify/README.md.
VERIFY_RUN_FILE := verify/out/.last-run-id
RUN_ID ?= $(shell cat $(VERIFY_RUN_FILE) 2>/dev/null)
VERIFY_OUT = $(CURDIR)/verify/out/$(RUN_ID)
LFVERIFY := $(CURDIR)/verify/out/lfverify
VERIFY_TF = cd verify/fixture && TF_DATA_DIR=$(VERIFY_OUT)/.terraform terraform
# Spec 003: the fixture owns the account settings and supplies a long-lived catalog key
# (LFVERIFY_CATALOG_KEY_ARN, verify/README.md); CATALOG_KEY_ACCESS_MODE picks the mode under test
CATALOG_KEY_ACCESS_MODE ?= service_role
# CONSUMER_PROFILE (an AWS profile for the consumer sandbox account) turns on the sharing cases;
# RELEASE=true makes lfverify fail instead of skipping them
VERIFY_VARS = -var run_id=$(RUN_ID) -var catalog_kms_key_arn=$(LFVERIFY_CATALOG_KEY_ARN) -var catalog_key_access_mode=$(CATALOG_KEY_ACCESS_MODE) $(if $(CONSUMER_PROFILE),-var consumer_profile=$(CONSUMER_PROFILE),) $(if $(IDENTITY_CENTER_INSTANCE_ARN),-var identity_center_instance_arn=$(IDENTITY_CENTER_INSTANCE_ARN),) $(if $(RUNNER_ROLE_ARN),-var runner_role_arn=$(RUNNER_ROLE_ARN),) $(if $(READ_ONLY_RUNNER_ARNS),-var 'read_only_runner_arns=$(READ_ONLY_RUNNER_ARNS)',)
VERIFY_MANIFEST = $(VERIFY_OUT)/manifest.json
INJECT ?=
INJECT_PERSONA ?=

verify-build: ## Build the lfverify CLI into verify/out/lfverify
	@cd verify && go build -o out/lfverify ./cmd/lfverify

# Release archives (spec 002 FR-032, FR-033): six static executables, each packaged with the
# license, the operator docs, and the probe matrix template, plus SHA256SUMS
VERSION ?= dev
DIST := $(CURDIR)/verify/out/dist
DIST_TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

verify-dist: ## Build release archives for every OS and architecture into verify/out/dist (VERSION=...)
	@rm -rf $(DIST) && mkdir -p $(DIST)/stage
	@commit=$$(git rev-parse --short HEAD); \
	for t in $(DIST_TARGETS); do \
	  os=$${t%/*}; arch=$${t#*/}; name=lfverify_$(VERSION)_$${os}_$${arch}; dir=$(DIST)/stage/$$name; exe=lfverify; \
	  [ $$os = windows ] && exe=lfverify.exe; \
	  mkdir -p $$dir && \
	  (cd verify && CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath \
	    -ldflags "-s -w -X main.version=$(VERSION) -X main.commit=$$commit" -o $$dir/$$exe ./cmd/lfverify) || exit 1; \
	  cp LICENSE verify/matrix/probe.example.yaml $$dir/ && cp -R verify/docs $$dir/docs; \
	  if [ $$os = windows ]; then (cd $(DIST)/stage && zip -qr $(DIST)/$$name.zip $$name); \
	  else tar -C $(DIST)/stage -czf $(DIST)/$$name.tar.gz $$name; fi || exit 1; \
	  echo "$(GREEN)✓ $$name$(RESET)"; \
	done
	@rm -rf $(DIST)/stage
	@cd $(DIST) && shasum -a 256 lfverify_* > SHA256SUMS
	@echo "$(GREEN)✓ Release archives and SHA256SUMS in $(DIST)$(RESET)"

verify-new-run: ## Start a new run ID (six hex characters) and remember it
	@mkdir -p verify/out && openssl rand -hex 3 > $(VERIFY_RUN_FILE) && echo "$(CYAN)Run ID: $$(cat $(VERIFY_RUN_FILE))$(RESET)"

verify-init:
	@test -n "$(RUN_ID)" || { echo "$(RED)✗ RUN_ID is not set; run make verify-new-run$(RESET)"; exit 1; }
	@test -n "$(LFVERIFY_CATALOG_KEY_ARN)" || { echo "$(RED)✗ LFVERIFY_CATALOG_KEY_ARN is not set; it names the long-lived catalog key (verify/README.md)$(RESET)"; exit 1; }
	@mkdir -p $(VERIFY_OUT)
	@$(VERIFY_TF) init -input=false -reconfigure -backend-config=path=$(VERIFY_OUT)/terraform.tfstate >/dev/null

verify-consumer-admin: verify-build ## Make LFVERIFY_CONSUMER_ADMIN_ARN a data-lake admin in the CONSUMER_PROFILE account (kept; other settings untouched)
	@test -n "$(CONSUMER_PROFILE)" -a -n "$(LFVERIFY_CONSUMER_ADMIN_ARN)" || { echo "$(RED)✗ set CONSUMER_PROFILE and LFVERIFY_CONSUMER_ADMIN_ARN$(RESET)"; exit 1; }
	@AWS_PROFILE=$(CONSUMER_PROFILE) LFVERIFY_CONSUMER_ADMIN_ARN=$(LFVERIFY_CONSUMER_ADMIN_ARN) $(LFVERIFY) consumer-admin --allow-list $(CURDIR)/verify/sandbox-accounts.txt

verify-up: check-aws verify-build verify-init ## Preflight, then apply fixture stage 1
	@$(LFVERIFY) preflight --mode full --run-id $(RUN_ID) --out $(VERIFY_OUT) --allow-list $(CURDIR)/verify/sandbox-accounts.txt
	@if [ -n "$(CONSUMER_PROFILE)" ] && [ -n "$(LFVERIFY_CONSUMER_ADMIN_ARN)" ]; then $(MAKE) -s verify-consumer-admin; fi
	@$(VERIFY_TF) apply -input=false -auto-approve $(VERIFY_VARS) -var stage=1
	@$(VERIFY_TF) output -json manifest > $(VERIFY_MANIFEST)
	@echo "$(GREEN)✓ Fixture stage 1 applied (run $(RUN_ID))$(RESET)"

verify-seed: check-aws verify-build verify-init ## Seed fixture tables, then apply stage 2
	@$(LFVERIFY) seed --manifest $(VERIFY_MANIFEST) --out $(VERIFY_OUT)
	@$(VERIFY_TF) apply -input=false -auto-approve $(VERIFY_VARS) -var stage=2
	@$(VERIFY_TF) output -json manifest > $(VERIFY_MANIFEST)
	@$(LFVERIFY) preflight --mode full --run-id $(RUN_ID) --out $(VERIFY_OUT) --manifest $(VERIFY_MANIFEST) --allow-list $(CURDIR)/verify/sandbox-accounts.txt
	@echo "$(GREEN)✓ Fixture seeded and stage 2 applied (run $(RUN_ID))$(RESET)"

verify-run: check-aws verify-build ## Run the full-mode matrix against the applied fixture
	@LFVERIFY_REQUIRE_SHARING=$(if $(filter true,$(RELEASE)),true,) $(LFVERIFY) run --mode full --matrix $(CURDIR)/verify/matrix/full.yaml --manifest $(VERIFY_MANIFEST) --out $(VERIFY_OUT)

verify-apply: verify-init ## Re-apply stage 2 with an overlay (INJECT, INJECT_PERSONA); used by detect
	@$(VERIFY_TF) apply -input=false -auto-approve $(VERIFY_VARS) -var stage=2 -var inject=$(INJECT) -var inject_persona=$(INJECT_PERSONA)
	@$(VERIFY_TF) output -json manifest > $(VERIFY_MANIFEST)

verify-down: check-aws verify-build verify-init ## Destroy the fixture, sweep leftovers, restore data-lake settings
	@# A passing preflight records the account and Region it checked. Without that record nothing
	@# was deployed, and with other credentials the stage 1 apply below would deploy into an
	@# unchecked account (FR-003) and cleanup would restore settings into it
	@$(LFVERIFY) check-target --run-id $(RUN_ID) --out $(VERIFY_OUT) || { echo "$(RED)✗ Not tearing down run $(RUN_ID) with these credentials$(RESET)"; exit 1; }
	@# Stage 1 removes the table-level labels, grants, and filters while their tables exist; then
	@# the seeded tables are dropped, because namespaces holding tables cannot be destroyed
	@rm -f $(VERIFY_OUT)/.abac-teardown-failed
	@$(VERIFY_TF) apply -input=false -auto-approve $(VERIFY_VARS) -var stage=1 || echo "$(YELLOW)⚠ stage 1 apply failed; continuing teardown$(RESET)"
	@# Stage 1 also removes the ABAC mappings; the reconciler must have revoked its grants. A
	@# failure is recorded and teardown goes on, so nothing is left behind (spec 004 FR-018)
	@$(MAKE) -s verify-abac-teardown-check RUN_ID=$(RUN_ID) || touch $(VERIFY_OUT)/.abac-teardown-failed
	@$(LFVERIFY) cleanup --tables-only --run-id $(RUN_ID) --out $(VERIFY_OUT)
	@$(VERIFY_TF) destroy -input=false -auto-approve $(VERIFY_VARS) -var stage=2 || echo "$(YELLOW)⚠ terraform destroy failed; cleanup sweeps by prefix$(RESET)"
	@$(LFVERIFY) cleanup --run-id $(RUN_ID) --out $(VERIFY_OUT)
	@test ! -f $(VERIFY_OUT)/.abac-teardown-failed || { echo "$(RED)✗ conditioned ABAC grants survived the mappings' removal (FR-018); run $(RUN_ID) is torn down$(RESET)"; exit 1; }
	@echo "$(GREEN)✓ Run $(RUN_ID) torn down$(RESET)"

verify-abac-teardown-check: verify-build ## Fail if conditioned ABAC grants remain on the run's catalogs (RUN_ID=...; after the mappings are removed)
	@$(LFVERIFY) abac-teardown-check --manifest $(VERIFY_MANIFEST)

verify-full: check-aws ## Full mode: new run, deploy, seed, run, and always tear down
	@$(MAKE) -s verify-new-run
	@run=$$(cat $(VERIFY_RUN_FILE)); start=$$(date +%s); \
	  $(MAKE) verify-up RUN_ID=$$run && $(MAKE) verify-seed RUN_ID=$$run && $(MAKE) verify-run RUN_ID=$$run; status=$$?; \
	  $(MAKE) verify-down RUN_ID=$$run; down=$$?; \
	  [ $$status -eq 0 ] && status=$$down; \
	  echo "$(CYAN)Run $$run finished in $$(( $$(date +%s) - start ))s with status $$status (teardown $$down)$(RESET)"; exit $$status

# Spec 003 upgrade test: the only backward-compatibility guarantee is for ephemeral test
# deployments. Deploys the fixture from a UPGRADE_FROM worktree, then upgrades it to this checkout
# in one apply, which must replace or destroy no Lake Formation grant, and runs the matrix.
UPGRADE_FROM ?= v0.3.1
verify-upgrade: check-aws ## Full mode: deploy at UPGRADE_FROM, upgrade to this checkout in one apply, run, and tear down
	@test -n "$(LFVERIFY_CATALOG_KEY_ARN)" || { echo "$(RED)✗ LFVERIFY_CATALOG_KEY_ARN is not set$(RESET)"; exit 1; }
	@$(MAKE) -s verify-new-run
	@# The legacy worktree holds the run's state and settings snapshot until they are copied here.
	@# Until then teardown runs from the worktree, and the worktree is kept whenever teardown fails.
	@run=$$(cat $(VERIFY_RUN_FILE)); wt=$(CURDIR)/verify/out/upgrade-$$run; \
	  git worktree add --detach $$wt $(UPGRADE_FROM) >/dev/null || exit 1; \
	  if $(MAKE) -C $$wt verify-up verify-seed RUN_ID=$$run && \
	    mkdir -p $(CURDIR)/verify/out/$$run && cp -R $$wt/verify/out/$$run/. $(CURDIR)/verify/out/$$run/; then \
	    $(MAKE) verify-upgrade-check RUN_ID=$$run && $(MAKE) verify-apply RUN_ID=$$run && $(MAKE) verify-run RUN_ID=$$run; status=$$?; \
	    $(MAKE) verify-down RUN_ID=$$run; down=$$?; \
	  else \
	    status=1; echo "$(RED)✗ the $(UPGRADE_FROM) deployment failed; tearing down from $$wt$(RESET)"; \
	    $(MAKE) -C $$wt verify-down RUN_ID=$$run; down=$$?; \
	  fi; \
	  if [ $$down -eq 0 ]; then git worktree remove --force $$wt; \
	  else echo "$(YELLOW)⚠ teardown failed; keeping $$wt for make -C $$wt verify-cleanup RUN_ID=$$run$(RESET)"; fi; \
	  [ $$status -eq 0 ] && status=$$down; \
	  echo "$(CYAN)Upgrade run $$run from $(UPGRADE_FROM) finished with status $$status (teardown $$down)$(RESET)"; exit $$status

verify-upgrade-check: verify-init ## Plan the upgrade of an existing run; fail if a Lake Formation grant would be replaced or destroyed
	@$(VERIFY_TF) plan -input=false -no-color $(VERIFY_VARS) -var stage=2 > $(VERIFY_OUT)/upgrade-plan.txt
	@# Module grants only: the fixture's own owner_* grants are replaced on every re-apply (awslkhs-8oof)
	@grep -E '^  # module\.lakehouse\..*aws_lakeformation_permissions\..* (must be replaced|will be destroyed)' $(VERIFY_OUT)/upgrade-plan.txt && \
	  { echo "$(RED)✗ the upgrade replaces or destroys Lake Formation grants (see $(VERIFY_OUT)/upgrade-plan.txt)$(RESET)"; exit 1; } || true
	@# Generic across starting versions: the data-lake settings must be moved or updated in place,
	@# never recreated, and s3tablescatalog must never be destroyed (spec 003 FR-030, FR-031)
	@grep -E '^  # .*aws_lakeformation_data_lake_settings\..* (must be replaced|will be destroyed)' $(VERIFY_OUT)/upgrade-plan.txt && \
	  { echo "$(RED)✗ the upgrade recreates the data-lake settings$(RESET)"; exit 1; } || true
	@grep -E '^  # .*aws_glue_catalog\..* (must be replaced|will be destroyed)' $(VERIFY_OUT)/upgrade-plan.txt && \
	  { echo "$(RED)✗ the upgrade destroys s3tablescatalog$(RESET)"; exit 1; } || true
	@grep -E 'has moved to|will no longer be managed by Terraform, but will not be destroyed' $(VERIFY_OUT)/upgrade-plan.txt | sed 's/^ *# /  /' || true
	@grep -E '^  # module\.lakehouse\..* must be replaced' $(VERIFY_OUT)/upgrade-plan.txt | sed 's/^  # /  replaced: /' || true
	@grep -E '^Plan:' $(VERIFY_OUT)/upgrade-plan.txt
	@echo "$(GREEN)✓ Upgrade plan keeps every Lake Formation grant$(RESET)"

verify-detect: check-aws ## Full mode: apply each misconfiguration overlay and require a failing case
	@$(MAKE) -s verify-new-run
	@run=$$(cat $(VERIFY_RUN_FILE)); \
	  $(MAKE) verify-up RUN_ID=$$run && $(MAKE) verify-seed RUN_ID=$$run && \
	  $(LFVERIFY) detect --matrix $(CURDIR)/verify/matrix/full.yaml --manifest $(CURDIR)/verify/out/$$run/manifest.json --out $(CURDIR)/verify/out/$$run \
	    --apply-cmd "$(MAKE) -s -C $(CURDIR) verify-apply RUN_ID={run} INJECT={inject} INJECT_PERSONA={persona}"; status=$$?; \
	  $(MAKE) verify-down RUN_ID=$$run; down=$$?; \
	  [ $$status -eq 0 ] && status=$$down; exit $$status

verify-cleanup: check-aws verify-build ## Sweep an interrupted run by prefix and restore settings (RUN_ID=...)
	@test -n "$(RUN_ID)" || { echo "$(RED)✗ RUN_ID is required$(RESET)"; exit 1; }
	@$(LFVERIFY) cleanup --run-id $(RUN_ID) --out $(VERIFY_OUT)

verify-probe: check-aws verify-build ## Probe mode against an existing deployment (MATRIX=...); read-only
	@test -n "$(MATRIX)" || { echo "$(RED)✗ MATRIX is required$(RESET)"; exit 1; }
	@$(MAKE) -s verify-new-run
	@run=$$(cat $(VERIFY_RUN_FILE)); \
	  $(LFVERIFY) probe --matrix $(abspath $(MATRIX)) --run-id $$run --out $(CURDIR)/verify/out/$$run; status=$$?; \
	  echo "$(CYAN)Probe run $$run: audit with make verify-probe-audit RUN_ID=$$run after 15 minutes$(RESET)"; exit $$status

verify-probe-audit: check-aws verify-build ## List change events from a probe run's sessions (RUN_ID=...)
	@test -n "$(RUN_ID)" || { echo "$(RED)✗ RUN_ID is required$(RESET)"; exit 1; }
	@$(LFVERIFY) audit --run-id $(RUN_ID) $(if $(SINCE),--since $(SINCE),)

##@ Documentation
# terraform-docs runs pinned through go run, like gosec: output differs between versions, and CI
# fails when the generated READMEs are not current (awslkhs-8fi7)
TERRAFORM_DOCS_VERSION := v0.24.0

docs: ## Generate documentation
	@echo "$(CYAN)Generating documentation with terraform-docs $(TERRAFORM_DOCS_VERSION)...$(RESET)"
	@go run github.com/terraform-docs/terraform-docs@$(TERRAFORM_DOCS_VERSION) .
	@echo "$(GREEN)✓ Documentation generated$(RESET)"

##@ Examples
plan-examples: check-aws ## Plan all examples (useful for verification)
	@echo "$(CYAN)Planning all examples...$(RESET)"
	@# secondary and standalone-tenant need the caller to already be a Lake Formation data-lake
	@# admin; set LAKEHOUSE_TEST_LF_ADMIN=true in such an account (see test/README.md)
	@for dir in examples/*/; do \
		vars=""; \
		grep -qs 'variable "name_prefix"' "$$dir/variables.tf" && vars="-var=name_prefix=make-$$(date +%s)"; \
		if [ "$${LAKEHOUSE_TEST_LF_ADMIN:-}" != "true" ]; then \
			case "$$dir" in \
				examples/secondary/) echo "$(YELLOW)↷ $$dir skipped (needs LAKEHOUSE_TEST_LF_ADMIN=true)$(RESET)"; continue ;; \
				examples/standalone-tenant/) vars="$$vars -var=verify_deployer_admin=false" ;; \
			esac; \
		fi; \
		echo "$(CYAN)Planning $$dir...$(RESET)"; \
		(cd "$$dir" && \
			terraform init && \
			terraform plan $$vars -out=makefile.tfplan) || exit 1; \
		echo "$(GREEN)✓ $$dir plan successful$(RESET)"; \
	done

apply-examples: check-aws ## Apply examples using existing plans (requires plan-examples first)
	@echo "$(CYAN)Applying all example plans...$(RESET)"
	@echo "$(YELLOW)⚠ This will create real AWS resources and incur costs!$(RESET)"
	@echo "$(YELLOW)Press Ctrl+C within 10 seconds to cancel...$(RESET)"
	@sleep 10
	@for dir in examples/*/; do \
		if [ -f "$$dir/makefile.tfplan" ]; then \
			echo "$(CYAN)Applying $$dir...$(RESET)"; \
			(cd "$$dir" && terraform apply makefile.tfplan) || exit 1; \
			echo "$(GREEN)✓ $$dir applied successfully$(RESET)"; \
		else \
			echo "$(RED)✗ No plan file found for $$dir$(RESET)"; \
			echo "$(YELLOW)Run 'make plan-examples' first$(RESET)"; \
			exit 1; \
		fi; \
	done
	@echo "$(GREEN)✓ All examples applied successfully$(RESET)"
	@echo "$(YELLOW)⚠ Don't forget to run 'make destroy-examples' to cleanup resources$(RESET)"

destroy-examples: check-aws ## Destroy any leftover example resources (cleanup)
	@echo "$(CYAN)Cleaning up example resources...$(RESET)"
	@for dir in examples/*/; do \
		echo "$(CYAN)Destroying $$dir...$(RESET)"; \
		(cd "$$dir" && \
			terraform destroy -auto-approve || true); \
		echo "$(GREEN)✓ $$dir cleanup complete$(RESET)"; \
	done

test-examples-full: check-aws ## Full example workflow: plan -> apply -> destroy
	@echo "$(CYAN)Running full example workflow...$(RESET)"
	@echo "$(YELLOW)⚠ This will create and destroy real AWS resources!$(RESET)"
	@$(MAKE) plan-examples
	@$(MAKE) apply-examples
	@sleep 10 # Give resources time to stabilize
	@$(MAKE) destroy-examples
	@echo "$(GREEN)✓ Full example workflow completed$(RESET)"

##@ Status and Information
status: ## Show comprehensive module status
	@echo "$(CYAN)=== Module Status ===$(RESET)"
	@echo "$(YELLOW)Repository:$(RESET)"
	@git remote get-url origin 2>/dev/null || echo "No remote origin"
	@echo "$(YELLOW)Current Branch:$(RESET)"
	@git branch --show-current 2>/dev/null || echo "Not a git repository"
	@echo "$(YELLOW)Git Status:$(RESET)"
	@git status --porcelain 2>/dev/null | head -10 || echo "Clean working directory"
	@echo "$(YELLOW)Terraform Version:$(RESET)"
	@terraform version | head -1
	@echo "$(YELLOW)Go Version:$(RESET)"
	@go version 2>/dev/null || echo "Go not installed"
	@echo "$(YELLOW)Module Files:$(RESET)"
	@find . -name "*.tf" -not -path "./.terraform/*" | wc -l | xargs echo "Terraform files:"
	@echo "$(YELLOW)Test Files:$(RESET)"
	@find test -name "*_test.go" 2>/dev/null | wc -l | xargs echo "Test files:" || echo "Test files: 0"
	@echo "$(YELLOW)Examples:$(RESET)"
	@find examples -name "main.tf" 2>/dev/null | wc -l | xargs echo "Example directories:" || echo "Example directories: 0"

##@ Cleanup
clean: ## Clean up temporary files and caches
	@echo "$(CYAN)Cleaning up...$(RESET)"
	@find . -name ".terraform" -type d -exec rm -rf {} + 2>/dev/null || true
	@find . -name ".terraform.lock.hcl" -delete 2>/dev/null || true
	@find . -name "terraform.tfstate*" -delete 2>/dev/null || true
	@find . -name "*.tfplan" -delete 2>/dev/null || true
	@find . -name "*.log" -delete 2>/dev/null || true
	@echo "$(GREEN)✓ Cleanup complete$(RESET)"

##@ AWS and Prerequisites
check-aws: ## Check for valid AWS session and credentials
	@echo "$(CYAN)Checking AWS session...$(RESET)"
	@if ! command -v aws >/dev/null 2>&1; then \
		echo "$(RED)✗ AWS CLI not installed$(RESET)"; \
		echo "$(YELLOW)Install with: brew install awscli (macOS) or apt-get install awscli (Ubuntu)$(RESET)"; \
		exit 1; \
	fi
	@if ! aws sts get-caller-identity >/dev/null 2>&1; then \
		echo "$(RED)✗ No valid AWS session found$(RESET)"; \
		echo "$(YELLOW)Configure AWS credentials with:$(RESET)"; \
		echo "  aws configure"; \
		echo "  aws sso login"; \
		echo "  export AWS_PROFILE=your-profile"; \
		exit 1; \
	fi
	@echo "$(GREEN)✓ AWS session valid$(RESET)"
	@echo "$(CYAN)AWS Identity:$(RESET)"
	@aws sts get-caller-identity --output table 2>/dev/null || echo "Could not retrieve identity details"

aws-info: check-aws ## Show detailed AWS session information
	@echo "$(CYAN)=== AWS Session Details ===$(RESET)"
	@echo "$(YELLOW)Identity:$(RESET)"
	@aws sts get-caller-identity --output table
	@echo "$(YELLOW)Region:$(RESET)"
	@aws configure get region 2>/dev/null || echo "Not configured (will use default)"
	@echo "$(YELLOW)Profile:$(RESET)"
	@echo "$${AWS_PROFILE:-default}"

##@ AI Agent Shortcuts
resource-count: ## Show expected resource counts for verification
	@echo "$(CYAN)Expected Resource Counts:$(RESET)"
	@echo "$(YELLOW)Defaults example:$(RESET) 9 resources (KMS key/alias, S3 bucket + configs, DynamoDB table)"
	@echo "$(YELLOW)Complete example:$(RESET) 15 resources (+ SNS topic, 5 CloudWatch alarms)"
	@echo "$(YELLOW)Enabled=false:$(RESET) 0 resources"

verify-tests: ## Verify test structure and names
	@echo "$(CYAN)Test Verification:$(RESET)"
	@cd test && go list -f '{{.Name}}: {{.TestGoFiles}}' . 2>/dev/null || echo "No test package found"
	@echo "$(YELLOW)Expected tests:$(RESET)"
	@echo "  - TestTerraformDefaultsExample"
	@echo "  - TestTerraformCompleteExample" 
	@echo "  - TestEnabledFalse"

##@ Development
update-branch: ## Update current branch with latest main (merge if exists on origin, rebase if local only)
	@if [ -n "$$(git status --porcelain)" ]; then echo "$(RED)✗ Working directory is not clean. Please commit or stash your changes.$(RESET)"; exit 1; fi
	@echo "$(CYAN)Updating branch with latest main...$(RESET)"
	@git fetch origin
	@CURRENT_BRANCH=$$(git branch --show-current); \
	if git show-ref --verify --quiet "refs/remotes/origin/$$CURRENT_BRANCH"; then \
		echo "$(CYAN)Branch $$CURRENT_BRANCH exists on origin, merging main...$(RESET)"; \
		git merge origin/main || (echo "$(RED)✗ Merge conflict detected. Please resolve manually.$(RESET)" && exit 1); \
		echo "$(GREEN)✓ Merged main into $$CURRENT_BRANCH$(RESET)"; \
	else \
		echo "$(CYAN)Branch $$CURRENT_BRANCH is local only, rebasing on main...$(RESET)"; \
		git rebase origin/main || (echo "$(RED)✗ Rebase conflict detected. Please resolve manually.$(RESET)" && exit 1); \
		echo "$(GREEN)✓ Rebased $$CURRENT_BRANCH on main$(RESET)"; \
	fi

all: clean validate ## Run complete development workflow
	@echo "$(GREEN)✓ Complete workflow finished$(RESET)"
