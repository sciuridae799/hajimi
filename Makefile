.PHONY: bot
bot:
	go build -o bin/hajimi-core ./cmd/im-core
	cargo build --locked --target-dir channels/target --manifest-path channels/Cargo.toml
	cp channels/target/debug/hajimi bin/hajimi

.PHONY: qq-init qq-smoke doc-sandbox
qq-init:
	python3 scripts/setup_qq.py

qq-smoke: bot
	$(if $(wildcard .venv/bin/python),.venv/bin/python,python3) scripts/qq_smoke.py

doc-sandbox:
	$(if $(wildcard /Applications/Docker.app/Contents/Resources/bin/docker),/Applications/Docker.app/Contents/Resources/bin/docker,docker) build -t hajimi-doc-sandbox:v1 docker/doc-sandbox
