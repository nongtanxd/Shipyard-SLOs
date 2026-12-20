# Shipyard

**A small internal developer platform for an STM32 oscilloscope firmware team.**

The firmware ([pmipheta/project-mad](https://github.com/pmipheta/project-mad)) used to build only inside STM32CubeIDE on one laptop, and its tests were run by hand. Nobody could easily answer which `.bin` was the latest one that passed its tests. Shipyard fixes that:

- **Firmware CI:** every firmware commit is built in a container (arm-none-eabi-gcc, no IDE needed) and checked by the repo's 13 host test suites. The result is published as a release with a manifest of test results, flash/RAM size and checksum.
- **Firmware Hub:** a small Go web app where teammates see every build by branch, which one is the "latest green" build, and how the size changed. They download the `.bin` to flash from there.
- **The platform behind the hub:**
  - Kubernetes, built with Terraform.
  - GitOps deploys with Argo CD.
  - Canary releases with Argo Rollouts, which roll back automatically when Prometheus sees errors.
  - A 99% SLO with burn-rate alerts and runbooks.
  - Postgres with nightly backups and a restore drill.

See [Markdown/architecture.md](Markdown/architecture.md) for the diagram. New to these tools? Start with [Markdown/LEARNING.md](Markdown/LEARNING.md).

## Run it locally (free)

You need Docker Desktop, kind, kubectl, Helm, Terraform, Go and Python 3.

```bash
python tasks.py up          # kind cluster + Argo CD + Rollouts + Prometheus/Grafana, then GitOps takes over
python tasks.py status
python tasks.py passwords
```

| | |
|---|---|
| Firmware Hub | http://localhost:8080 |
| Grafana | http://localhost:3000 |
| Argo CD | http://localhost:8081 |
| Prometheus | http://localhost:9090 |

## Repo map

| Path | What |
|---|---|
| `toolchain/` | Firmware build container and `fw_build.py` (build, run host tests, write manifest) |
| `services/firmware-hub/` | Go service: web UI, API, GitHub release sync, Postgres, Prometheus metrics |
| `.github/workflows/` | `firmware.yml` (firmware CI), `hub.yml` (test, scan, push, GitOps tag bump) |
| `deploy/` | Kustomize apps plus Argo CD Applications (the GitOps source of truth) |
| `infra/` | Terraform: `local` (kind), `modules/platform` (Helm add-ons) |
| `Markdown/` | All the docs: beginner guide (LEARNING.md), architecture diagram, runbooks, progress log |
| `tasks.py` | Task runner: up, down, fw-build, upload, backup, restore-drill |
