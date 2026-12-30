.DEFAULT_GOAL := help

# The config repo this engine acts on: everything that reaches $HOME comes from
# there, and nothing does from here. Unset is the normal case — the playbook
# resolves it the same four ways (inventory/group_vars/all.yml). Set it to work
# against a config repo somewhere else:  make check CONFIG=~/other-config
CONFIG ?=

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

.PHONY: install
install: ## Set up this machine: guided on a Mac, plain on Linux
	./install.sh $(if $(CONFIG),--config "$(CONFIG)")

.PHONY: install-plain
install-plain: ## The same install without the screens (what Linux always gets)
	./bootstrap.sh $(if $(CONFIG),--config "$(CONFIG)")

.PHONY: secrets
secrets: ## Make an encrypted backup of your keys and tokens
	./install.sh secrets $(if $(CONFIG),--config "$(CONFIG)")

.PHONY: secrets-restore
secrets-restore: ## Put them back from that backup
	./install.sh secrets restore $(if $(FILE),"$(FILE)")

.PHONY: secrets-status
secrets-status: ## Say whether the last secrets backup is out of date
	@./install.sh secrets status $(if $(CONFIG),--config "$(CONFIG)")

.PHONY: demo
demo: ## Show the guided installer's screens, changing nothing (needs go)
	go run ./cmd/nodramas --demo

.PHONY: test-go
test-go: ## Unit tests for the guided installer (needs go)
	go vet ./... && go test -race ./...

.PHONY: check
check: ## Dry run: what would the playbook change?
	ansible-playbook playbooks/main.yml --check --diff $(if $(CONFIG),-e config_root="$(CONFIG)")

.PHONY: requirements
requirements: ## What this engine needs from a config repo, and what yours provides
	@ansible-playbook playbooks/requirements.yml $(if $(CONFIG),-e config_root="$(CONFIG)")

.PHONY: scaffold
scaffold: ## Build a starter config repo from this machine: make scaffold DIR=~/nodramas-config
	@scripts/scaffold.sh $(if $(DIR),"$(DIR)")

.PHONY: pull
pull: ## Copy this machine's live config back into the config repo, to review and commit
	ansible-playbook playbooks/capture.yml $(if $(CONFIG),-e config_root="$(CONFIG)")

.PHONY: compare
compare: ## List what this machine has that the config repo doesn't, changing neither
	@scripts/compare.sh $(if $(CONFIG),"$(CONFIG)")

.PHONY: lint
lint: ## Static checks on the engine — syntax, and that it ships no config at all
	@tests/lint.sh

# The data rules. They belong to a config repo's contents, not to this repo, so
# they take the config root as an argument. CI points them at the fixture; you
# point them at yours.
.PHONY: lint-config
lint-config: ## Check a config repo: make lint-config CONFIG=~/nodramas-config
	@tests/lint-config.sh $(if $(CONFIG),"$(CONFIG)",tests/fixtures/config)

.PHONY: lint-fixture
lint-fixture:
	@tests/lint-config.sh tests/fixtures/config

.PHONY: test
test: ## Integration suite in a Linux container (needs docker)
	@tests/integration.sh

.PHONY: test-full
test-full: ## As `test`, but from bare Ubuntu so bootstrap.sh installs everything (~10 min)
	@tests/integration.sh --full

# Everything a fresh clone can check on its own: the engine's own rules, the data
# rules against the fixture, and a real run in a container. No private config, no
# secrets, nothing of yours. If this ever needs one, the split has rotted shut.
.PHONY: ci
ci: lint lint-fixture test ## Everything, against the fixture — needs no config of yours
