# sovereign-k8s developer targets (the cluster itself is deployed with ./sk8s.sh)
.PHONY: build test unit unit-go unit-ui unit-py fuzz lint render bundle-test docs console-ui console-ui-check
build:
	CGO_ENABLED=0 go build -trimpath -o . ./cmd/...
test:
	go test -race -count=1 ./...
# Everything the unit-tests workflow runs (reports land in ./reports).
unit: unit-go unit-ui unit-py
unit-go:
	mkdir -p reports
	go test -race -shuffle=on -count=1 -covermode=atomic -coverprofile=reports/coverage.out ./...
	python3 tests/go_coverage.py reports/coverage.out
unit-ui:
	cd console-ui && npm ci --no-audit --no-fund && npm run typecheck && npm run test:coverage
unit-py:
	ruff check bundle/ tests/
	pytest -q tests/unit
fuzz:
	go test -run='^$$' -fuzz=FuzzParseQuantities -fuzztime=30s ./internal/kube
lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
	ansible-playbook site.yml --syntax-check
	ansible-lint --offline site.yml destroy.yml roles/
	python3 tests/check_renovate.py
	ansible-playbook tests/render-templates.yml >/dev/null && python3 tests/check_security.py /tmp/sk8s-render
	shellcheck -x sk8s.sh bundle/*.sh tests/*.sh roles/*/files/*.sh
render:
	ansible-playbook tests/render-templates.yml
	EXPECT_CALICO=1 RENDER_OUT=/tmp/sk8s-render-calico ansible-playbook tests/render-templates.yml -e @tests/render-calico.yml
	EXPECT_CILIUM=1 RENDER_OUT=/tmp/sk8s-render-cilium ansible-playbook tests/render-templates.yml -e @tests/render-cilium.yml
	EXPECT_FLUX=1 RENDER_OUT=/tmp/sk8s-render-flux ansible-playbook tests/render-templates.yml -e @tests/render-flux.yml
	EXPECT_ARGOCD=1 RENDER_OUT=/tmp/sk8s-render-argocd ansible-playbook tests/render-templates.yml -e @tests/render-argocd.yml
	EXPECT_METALLB=1 RENDER_OUT=/tmp/sk8s-render-metallb ansible-playbook tests/render-templates.yml -e @tests/render-metallb.yml
	EXPECT_LXC=1 RENDER_OUT=/tmp/sk8s-render-lxc ansible-playbook tests/render-templates.yml -e @tests/render-lxc.yml
bundle-test:
	bash tests/bundle-roundtrip.sh
	bash tests/update-agent.sh
	bash tests/etcd-member-test.sh
	bash tests/machine-agent.sh
	ansible-playbook tests/replace-logic.yml
	ansible-playbook tests/node-os-logic.yml
	bash tests/node-connection.sh
	bash tests/registry-pull.sh
docs:
	zensical serve
# The console UI (React + PatternFly) is built into web/static and committed,
# so building the Go binaries and the offline bundle needs no Node.js.
console-ui:
	cd console-ui && npm ci --no-audit --no-fund && npm run build
console-ui-check: console-ui
	git diff --exit-code --stat -- web/static || { echo "web/static is out of date: run 'make console-ui' and commit it"; exit 1; }
	test -z "$$(git status --porcelain -- web/static)" || { git status --short -- web/static; echo "web/static has files that are not committed"; exit 1; }
