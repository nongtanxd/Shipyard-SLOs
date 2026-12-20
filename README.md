# Shipyard

[![firmware](https://github.com/nongtanxd/Shipyard-SLOs/actions/workflows/firmware.yml/badge.svg)](https://github.com/nongtanxd/Shipyard-SLOs/actions/workflows/firmware.yml)
[![firmware-hub](https://github.com/nongtanxd/Shipyard-SLOs/actions/workflows/hub.yml/badge.svg)](https://github.com/nongtanxd/Shipyard-SLOs/actions/workflows/hub.yml)

**A small internal developer platform for an STM32 oscilloscope firmware team.**
Build, test and publish firmware automatically, and run the service that hosts it the way production services are run: containers, Kubernetes, IaC, GitOps, canary releases with automatic rollback, SLOs and backups.

![Firmware Hub](Markdown/images/hub-builds.png)

## The problem

The firmware ([pmipheta/project-mad](https://github.com/pmipheta/project-mad), a FreeRTOS oscilloscope on a NUCLEO-F767ZI) could only be built inside STM32CubeIDE on one laptop, and its 13 host test suites were run by hand. Nobody could easily answer *"which `.bin` is the latest one that passed its tests, on which branch?"*

## What Shipyard does

| | |
|---|---|
| **Firmware CI** | Every firmware commit is built in a container (arm-none-eabi-gcc, no IDE) and checked by the repo's own host tests. The result is published as a GitHub Release with `manifest.json`: tests, flash/RAM size, sha256. |
| **Firmware Hub** | A Go web app that imports those releases. It shows builds per branch, test results and size changes, and serves the `.bin` with a checksum. |
| **Infrastructure as Code** | Terraform creates the Kubernetes cluster (kind) and installs Argo CD, Argo Rollouts, Prometheus, Grafana and Alertmanager with Helm. |
| **GitOps CD** | CI tests the hub, builds it, scans it with Trivy, pushes it to GHCR, and then only **commits the new image tag to git**. Argo CD makes the cluster match git. A rollback is a `git revert`. |
| **Canary releases** | Argo Rollouts shifts traffic 20% → 50% → 100%. Before each step it asks Prometheus for the canary's own error ratio and **aborts automatically** at 5% or more. |
| **SRE** | A 99% availability SLO with multi-window burn-rate alerts, runbooks, a Grafana dashboard, nightly `pg_dump` backups and an automated restore drill. |

![Architecture](Markdown/images/argocd-hub-tree.png)

Full diagram: [Markdown/architecture.md](Markdown/architecture.md). New to these tools? Start with [Markdown/LEARNING.md](Markdown/LEARNING.md).

## Demo: a bad release is rejected automatically

A config change that makes 30% of requests fail (`FAIL_RATE=0.3`) was pushed to git like any other release:

```text
$ git commit -m "demo: bad release (FAIL_RATE=0.3)" && git push
16:00:04  Rollout Paused  step=1      # canary pod gets 20% of traffic
16:01:06  Rollout Degraded
RolloutAborted: Rollout aborted update to revision 4: Step-based analysis phase error/failed:
Metric "canary-error-ratio" assessed Failed due to failed (1) > failureLimit (0)
canary-error-ratio Failed [0.3206]                         # 32% errors vs 5% limit
$ git revert HEAD && git push                              # GitOps rollback; stable never stopped serving
```

The dashboard shows it: traffic moving between versions (top right), and the bad canary's error spike at 16:00 (bottom right), cut off by the abort.

![Grafana dashboard](Markdown/images/grafana-dashboard.png)

## Real findings the platform surfaced

- **The security gate worked.** Trivy blocked the first images: 49 HIGH/CRITICAL CVEs in outdated Go modules and the old Go toolchain. Upgrading cleared all of them, and only then could anything deploy.
- **A test harness regression.** Branch `feature/remove-llm-comments` builds a **byte-identical** `.bin` to `main` (same sha256), but only 5/13 host test suites pass. Removing comments broke the tests, which find functions in the source by text, not the firmware.

  ![Build detail](Markdown/images/hub-build-detail.png)
- **The rollback demo found a platform bug.** Argo CD pruned the old generated ConfigMap that the *stable* pods still needed. Fixed with `Prune=false` on generated ConfigMaps.

More debugging stories are in [Markdown/LEARNING.md §5](Markdown/LEARNING.md#5-what-actually-happened-while-building-it-real-problems-real-fixes).

## Host your own apps

Shipyard is not just for the firmware. Any web app or API can use the same golden path: add a repo link to [`apps.toml`](apps.toml) and run `python tasks.py apps`.

```toml
[[app]]
name = "demo-app"
repo = "https://github.com/nongtanxd/shipyard-demo-app"
health = "/healthz"
metrics = true
```

The app repo only needs a Dockerfile and an 8-line workflow that calls Shipyard's shared build. Shipyard watches the repo, deploys each new image as a canary, and adds monitoring and SLO alerts. See [Markdown/ONBOARDING.md](Markdown/ONBOARDING.md).

## Run it locally (free)

You need Docker Desktop, kind, kubectl, Helm, Terraform, Go and Python 3.

```bash
python tasks.py up                        # cluster + platform via Terraform, then Argo CD deploys from git
python tasks.py status
python tasks.py fw-build ../project-mad   # build + test any firmware checkout
python tasks.py upload                    # push that build to the local hub
python tasks.py restore-drill             # back up, restore into a scratch DB, compare
python tasks.py down
```

| | |
|---|---|
| Firmware Hub | http://localhost:8080 |
| Grafana (read-only, no login locally) | http://localhost:3000 |
| Argo CD (read-only, no login locally) | http://localhost:8081 |
| Prometheus | http://localhost:9090 |

## Repo map

| Path | What |
|---|---|
| `toolchain/` | Firmware build container and `fw_build.py` (build, run host tests, write manifest) |
| `services/firmware-hub/` | Go service: web UI, API, GitHub release sync, Postgres, Prometheus metrics |
| `.github/workflows/` | `firmware.yml` (firmware CI), `hub.yml` (test, scan, push, GitOps tag bump) |
| `deploy/` | Kustomize apps plus Argo CD Applications (the GitOps source of truth) |
| `infra/` | Terraform: `local` (kind) and `modules/platform` (Helm add-ons) |
| `Markdown/` | Beginner guide, architecture, runbooks, progress log, screenshots |
| `apps.toml`, `apps.py` | Hosted apps: config, plus the renderer and repo watcher |
| `examples/demo-app/` | Smallest app that follows the hosting contract |
| `tasks.py` | Task runner |

## Tech

Go · Python · Docker · Kubernetes (kind) · Terraform · Helm · Kustomize · GitHub Actions · GHCR · Trivy · Argo CD · Argo Rollouts · Prometheus · Grafana · Alertmanager · PostgreSQL
