# sovereign-k8s developer targets (the cluster itself is deployed with ./sk8s.sh)
.PHONY: build test lint render bundle-test docs
build:
	CGO_ENABLED=0 go build -trimpath -o . ./cmd/...
test:
	go test -race -count=1 ./...
lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
	node --check web/static/app.js
	ansible-playbook site.yml --syntax-check
	ansible-lint --offline site.yml destroy.yml roles/
	python3 tests/check_renovate.py
	shellcheck -x sk8s.sh bundle/*.sh tests/*.sh roles/*/files/*.sh scripts/*.sh
render:
	ansible-playbook tests/render-templates.yml
	EXPECT_CALICO=1 RENDER_OUT=/tmp/sk8s-render-calico ansible-playbook tests/render-templates.yml -e @tests/render-calico.yml
	EXPECT_LXC=1 EXPECT_RUNNERS=1 RENDER_OUT=/tmp/sk8s-render-lxc ansible-playbook tests/render-templates.yml -e @tests/render-lxc.yml
bundle-test:
	bash tests/bundle-roundtrip.sh
docs:
	zensical serve
