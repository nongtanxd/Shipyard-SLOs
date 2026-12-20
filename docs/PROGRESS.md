# Shipyard progress log (handoff notes for the next session)

## What this project is
This is a portfolio project for the LINE MAN Wongnai Junior 2027 Software Engineer internship (the Platform Engineering area).
It's a small internal developer platform for the STM32F767 oscilloscope firmware (github.com/pmipheta/project-mad):
- CI builds and tests the firmware in a container and publishes each build as a GitHub Release.
- The Go "firmware-hub" service imports those releases and serves them.
- The hub runs on Kubernetes with GitOps (Argo CD), canary releases (Argo Rollouts), Prometheus SLOs, and Postgres with backups.
- Infrastructure is Terraform: kind locally, plus an optional single EC2 spot server running k3s.
- See `docs/architecture.md` for the diagram.

## Decisions from the user
- Deadline: 2 weeks, so the scope is kept small and simple. No complicated frameworks.
- The whole thing must run locally for free. If AWS is used, it must cost at most 300 THB a month: no EKS, no NAT gateway, on-demand up/down, and a $5 budget alarm.
- Go is for the firmware-hub service. Python is for the build script and helper scripts.
- Kafka and chaos testing are left out (stretch goals only).
- Ask the user before installing tools or MCP servers.
- Update this file every few prompts.

## Done
- [x] `toolchain/Dockerfile` and `toolchain/fw_build.py`: build the firmware with arm-none-eabi-gcc, using the same flags as the CubeIDE Debug configuration. They run `tests/run_all.py` and write a `manifest.json` with test results, size and sha256.
- [x] `services/firmware-hub` (Go):
  - Web UI and JSON API, plus upload with a bearer token.
  - Imports GitHub releases.
  - Postgres store with embedded migrations (`firmware-hub migrate`) and a memory store for development.
  - Prometheus metrics and `FAIL_RATE` failure injection.
  - Tests are in `server_test.go`. The Postgres test runs when `TEST_DATABASE_URL` is set.
- [x] `.github/workflows/firmware.yml`: build and test the firmware, then publish the release `fw-<branch>-<sha7>`.
- [x] `.github/workflows/hub.yml`: tests with Postgres, image build, Trivy scan, push to GHCR, then a bump of the tag in `deploy/apps/firmware-hub`.
- [x] `docs/architecture.md`: the Mermaid workflow diagram.

## Verified on the user's PC (2026-12-20)
- Installed with winget: Go 1.27, Docker Desktop 29 (WSL2), kind, kubectl, Helm, Terraform. Not installed: make (a Python task script will be used instead).
- `go mod tidy`, `gofmt`, `go vet` and `go test` all pass. The Postgres test is skipped locally because TEST_DATABASE_URL isn't set; CI runs it.
- `docker build` works for both images: firmware-hub:dev is 26.5 MB, fw-toolchain:dev is about 2 GB.
- fw_build on project-mad (main, d839af7) compiles 59 files. Size: text=98212 data=620 bss=199448, 11 warnings.
- Host tests: 12/13 pass. `test_osc.py` is the known failure the repo's README mentions.
- Smoke test: uploaded the real build to the hub container, the build page renders, and the downloaded .bin's sha256 matches.
- Fixed: git inside the container needed `safe.directory=*`, because the mounted repo has a different owner.
- Note: the PowerShell tool needs PATH refreshed after the installs. Use `$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')`.
- Not a git repo yet. The user hasn't created the GitHub repo yet, so CI hasn't run on GitHub.

## Next steps
1. `deploy/`: Kustomize manifests (Rollout, Service, Postgres StatefulSet, migrate Job hook, backup CronJob, AnalysisTemplate, ServiceMonitor, PrometheusRule SLO alerts) and Argo CD Applications.
2. `infra/local`: Terraform for kind and the Helm releases (argo-cd, argo-rollouts, kube-prometheus-stack).
3. `infra/aws`: one t4g.small spot instance with k3s, a security group, and an AWS Budget alarm.
4. Grafana dashboard JSON, `make restore-drill`, the canary rollback demo, the README and GIFs.
5. `tasks.py` (Python task runner: up, down, build, upload, restore-drill), `git init`, and push to a GitHub repo the user creates.
