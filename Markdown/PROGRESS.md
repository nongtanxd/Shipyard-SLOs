# Shipyard progress log (handoff notes for the next session)

## What this project is
This is a portfolio project for the LINE MAN Wongnai Junior 2027 Software Engineer internship (the Platform Engineering area).
It's a small internal developer platform for the STM32F767 oscilloscope firmware (github.com/pmipheta/project-mad):
- CI builds and tests the firmware in a container and publishes each build as a GitHub Release.
- The Go "firmware-hub" service imports those releases and serves them.
- The hub runs on Kubernetes with GitOps (Argo CD), canary releases (Argo Rollouts), Prometheus SLOs, and Postgres with backups.
- Infrastructure is Terraform: kind locally, plus an optional single EC2 spot server running k3s.
- See `Markdown/architecture.md` for the diagram.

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
- [x] `Markdown/architecture.md`: the Mermaid workflow diagram.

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


## Session 2 (2026-12-20, later)
- Wrote `deploy/`:
  - Argo CD Applications in `deploy/argocd/local`: postgres, firmware-hub, loadgen.
  - firmware-hub: a Rollout (5 replicas, canary 20%→50% with Prometheus analysis), a PreSync migrate Job, a NodePort 30080, a ServiceMonitor that relabels the pod-template hash, PrometheusRule SLO burn-rate alerts, and the Grafana dashboard ConfigMap.
  - postgres: a StatefulSet and a nightly pg_dump CronJob writing to the `pg-backups` PVC.
  - loadgen: synthetic traffic, so the canary gets measured.
- `infra/local`: kind with NodePorts on localhost (8080 hub, 3000 Grafana, 8081 Argo CD, 9090 Prometheus). `infra/modules/platform`: Helm releases for argo-cd 10.20.12, argo-rollouts 2.44.1 and kube-prometheus-stack 96.9.1, plus argocd-apps 2.0.10 for the root app.
- `tasks.py`: up, down, status, passwords, secrets, hub-image, fw-build, upload, backup, restore-drill. Secrets are random, kept in `.secrets/local.json` (gitignored), and created as k8s Secrets outside git.
- `Markdown/runbooks.md`, README, and `.gitattributes` forcing LF line endings.
- Git: repo initialized with local user nongtanxd / noreply email. Remote is github.com/nongtanxd/Shipyard-SLOs, and commit f9e541e is pushed.
- `python tasks.py up` WORKS: the cluster and all Helm releases are up.
- NETWORK QUIRK: IPv6 to registry.terraform.io/releases.hashicorp.com fails on this PC. The helm 3.3.0 and kind 0.13.0 providers were downloaded over IPv4, verified by checksum, and put into %APPDATA%/terraform.d/plugins (the implicit local mirror). Any new provider (e.g. aws) needs the same trick.
- BLOCKER: the GitHub repo is PRIVATE, so Argo CD gets "Repository not found" and Actions/GHCR are private too. Asked the user to make it public (recommended), or else Argo CD needs a read-only token.
- After that, still to verify: Argo syncs, pods run, the migrate hook works, the CI runs on GitHub (hub.yml bumps the tag → GHCR package must be made public), the canary rollback demo with FAIL_RATE=0.3, and the restore drill.

## Session 3 (2026-12-20): MILESTONE, the core platform works end to end
- The repo is now public. Argo CD syncs the root app and three apps from `deploy/argocd/local`, and all of them are Synced/Healthy.
- Firmware CI on GitHub works: the release fw-main-d839af7 was published, and the hub imported it automatically (sync from GitHub Releases).
- Hub CI is fully green after the fixes:
  - trivy-action is pinned by SHA (v0.36.0).
  - The Go 1.27 toolchain and modules were upgraded, clearing 49 HIGH/CRITICAL CVEs.
  - The deploy job commits a tag bump. The GHCR image is public and pulls without credentials.
- Fixes made during deploy:
  - Numeric uid 65532 (runAsNonRoot).
  - `rollout-transform.yaml` (Kustomize nameReference for Rollout).
  - `Prune=false` on generated ConfigMaps.
- Canary: a real CI image went 20%→analysis→50%→analysis→100%. ROLLBACK DEMO: FAIL_RATE=0.3 gave a canary error ratio of 0.32, so the rollout aborted. A git revert restored health.
- Restore drill PASSED (1 build restored = 1 live).
- When Argo CD gets stuck on an old hook, patch `status.operationState.phase=Terminating` on the Application, then delete the hook Job.
- The CI bot reformats `deploy/apps/firmware-hub/kustomization.yaml` (kustomize edit), so always `git pull --rebase` before editing and pushing.
- Beginner guide written: `Markdown/LEARNING.md`.

## Session 4 (2026-12-20)
- Renamed `docs/` to `Markdown/`, at the user's request, so they can find and read the docs easily. Runbook URLs in the alerts were updated.

## Session 5 (2026-12-20): README polish
- Screenshots are in `Markdown/images`. They were taken with headless Edge (`--headless=new --timeout=...`; avoid `--virtual-time-budget` on the Argo CD SPA, it hangs).
- Terraform `local_anonymous_read=true` (local only): Grafana anonymous Viewer and Argo CD anonymous readonly.
- `tasks.py fw-build` now reads git info on the host (worktrees break git inside the container) and masks the token in logs.
- Uploaded builds of feature/rtos-modules (13/14), feature/remove-uart (12/13) and feature/remove-llm-comments (5/13, identical sha256 to main, a test-harness regression). The pre-FreeRTOS branches use a different layout and aren't supported.
- README rewritten: badges, problem, features, rollback demo transcript, findings, screenshots.

## Session 6 (2026-12-20): AWS code written, NOT applied (no account yet, $0 spent)
- `infra/aws` (step 1): a VPC with one public subnet and an IGW (no NAT), a security group open only to admin_cidr, a t4g.medium spot instance running Ubuntu 24.04 arm64 with k3s (stable channel, traefik off, 2 GB swap), IMDSv2, an encrypted gp3 20 GB disk, and an AWS Budget of $5 with emails at 80% actual / 100% forecast.
- `infra/aws/platform` (step 2): the same platform module through the fetched kubeconfig, with anonymous read OFF.
- `tasks.py aws-up EMAIL`: gets your IPv4 address, makes an ssh key in .secrets, applies step 1, waits for k3s over ssh, fetches the kubeconfig, applies step 2 and creates the secrets. `aws-down` destroys everything.
- The aws provider 6.75.0 is mirrored over IPv4 into the plugins folder. Both roots pass `terraform validate`.
- `.github/workflows/terraform.yml`: fmt check plus init/validate for all 3 roots (no credentials).
- To actually use it: the user creates an AWS account and an access key (env AWS_ACCESS_KEY_ID/SECRET or `aws configure`), then runs `python tasks.py aws-up their@email`. The demo runs, then `aws-down`.

## Session 7 (2026-12-20): option B, hosting other repos
- `apps.toml` (TOML, so Python's stdlib can read it) is the input. Required fields: name and repo.
- `apps.py render` writes `deploy/apps/<name>/` (Rollout with a 50% canary step, plus analysis if `metrics=true`; Service; ServiceMonitor; AnalysisTemplate; PrometheusRule; config) and `deploy/argocd/local/<name>.yaml`. Every app gets its own namespace. Files carry a GENERATED header.
- `apps.py sync`: latest commit on the branch → anonymous GHCR manifest check → bump newTag. Tested against the real GHCR (existing tag True, fake tag False).
- Workflows: `app-build.yml` (reusable, called by app repos) and `apps-sync.yml` (every 10 minutes, on dispatch, and on apps.toml changes; it fails if deploy/ isn't re-rendered).
- `examples/demo-app` (Go stdlib, hand-written /metrics). It was tested in kind with a local image: healthy, and scraped with pod_template_hash.
- `tasks.py apps` / `tasks.py open NAME`.
- The user chose NOT to make a demo repo. The demo-app entry was removed (it's now a commented example in apps.toml). The full loop gets its first real test when the user adds their next real project repo. `examples/demo-app` stays as a template.
- User's Claude Code settings: C:\Users\admin\.claude\settings.json.

## Next steps
1. (CODE DONE; apply later when the user has an AWS account) `infra/aws`: one t4g.small spot instance with k3s, a security group, and an AWS Budget alarm at $5 (max 300 THB a month). Mirror the aws provider over IPv4 (see the network quirk above). Ask the user before creating any AWS resources or an account.
2. (done) README screenshots and polish.
3. Optional: Alertmanager receiver (e.g. email/Discord), the `Markdown/decisions/` ADRs, and README badges.
