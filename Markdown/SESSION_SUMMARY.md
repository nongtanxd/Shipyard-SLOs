# Shipyard: full session summary (2026-12-20)

> **For a new Claude session:** this file explains the whole project as it stands at the end of the build session. The user will mostly ask *questions* about it, to learn it and prepare for interviews. They'll come back to *building* when they (a) onboard a real project repo or (b) use the paid AWS server. For a deeper read, see `Markdown/LEARNING.md` (beginner guide and glossary), `Markdown/PROGRESS.md` (detailed log), `Markdown/ONBOARDING.md` (hosting other repos) and `Markdown/runbooks.md`.

---

## 1. Why this exists

- **Goal:** a portfolio project for the **LINE MAN Wongnai Junior 2027 Software Engineer internship**, in the **Platform Engineering** area.
  - The posting's wording: *"Build the platforms and tools that other teams rely on to ship quickly and safely."*
  - Its stack list includes Kubernetes, AWS/GCP, CI/CD, GitOps, test automation, Prometheus/Grafana, and Go/Python.
- **The user's preferences:**
  - Simple but effective, no over-complicated frameworks. Go for the service, Python for scripts.
  - Free to run locally. AWS capped at **300 THB a month**. Kafka and chaos testing left out.
  - Estimate time in *Claude build speed*. The user studies the result separately.
  - Write explainer docs only at milestones.
- **Repo:** https://github.com/nongtanxd/Shipyard-SLOs. It's public and the branch is **`main`**: keep that name, because Argo CD and the workflows depend on it.
- **Local folder:** `C:\Users\admin\Documents\Project_Speedrun\shipyard`

## 2. What Shipyard is (in one breath)

A small **internal developer platform**. It was built first around a real project, the STM32F767 oscilloscope firmware [pmipheta/project-mad](https://github.com/pmipheta/project-mad), and extended so it can host **any of the user's future web apps**.

### Loop 1: firmware
1. A commit to project-mad triggers GitHub Actions (`firmware.yml`). It builds the firmware in a Docker toolchain (arm-none-eabi-gcc, no STM32CubeIDE needed) and runs the repo's 13 host test suites.
2. It publishes a GitHub Release `fw-<branch>-<sha7>` with the `.bin` and a `manifest.json` (tests, flash/RAM size, sha256).
3. **Firmware Hub**, a Go web app running in Kubernetes, imports new releases every 5 minutes, verifies their checksums and stores them in Postgres.
4. Teammates browse builds per branch, see the "latest green" build and download the `.bin`.

### Loop 2: the platform (GitOps)
1. A hub code push triggers `hub.yml`: gofmt, vet, tests (including against a real Postgres), Docker build, **Trivy** scan, push to GHCR.
2. A bot then commits the new image tag to `deploy/`.
3. **Argo CD** syncs the cluster to git. It runs a PreSync migration Job, then **Argo Rollouts** does a canary: 20%, then a Prometheus error-ratio check (must be under 5%), then 50%, another check, then 100%. A bad canary is **aborted automatically**, and you undo it with `git revert`.
4. Monitoring:
   - Prometheus with an **SLO** (99% success over 30 days).
   - Multi-window burn-rate alerts with runbooks.
   - A Grafana dashboard.
   - Nightly `pg_dump` backups, with a **restore drill**.

### Loop 3: hosting other repos (option B, the "golden path")
1. Add a `[[app]]` block (name and repo URL) to **`apps.toml`**, run `python tasks.py apps`, then commit and push.
2. The app repo needs a `Dockerfile` and an 8-line `.github/workflows/shipyard.yml` that calls Shipyard's reusable `app-build.yml` (build, scan, push `ghcr.io/<owner>/<repo>:<sha>`).
3. Shipyard's **`apps-sync.yml`** runs every 10 minutes. It checks each listed repo's newest commit for a published image and commits the tag. Argo CD then canary-deploys the app into its own namespace.
4. `apps.toml` can hold **any number of repos**: one block each. The limit is laptop memory.
5. **Status:** the pieces were tested (rendered manifests ran in kind and were scraped; the GHCR check works against the real registry). The **full loop with a real second repo hasn't run yet**. The user decided to wait for their next real project. `examples/demo-app/` is the template to copy.

## 3. Tech stack and where each piece lives

| Area | Tech | Path |
|---|---|---|
| Firmware build | Docker, Python (`fw_build.py`) | `toolchain/` |
| Service | Go 1.27 stdlib + pgx + client_golang, Postgres 16 | `services/firmware-hub/` |
| CI/CD | GitHub Actions, GHCR, Trivy (pinned by SHA) | `.github/workflows/` (firmware, hub, terraform, app-build, apps-sync) |
| Kubernetes manifests | Kustomize, Argo Rollouts CRDs, ServiceMonitor/PrometheusRule | `deploy/apps/*` |
| GitOps | Argo CD, app of apps | `deploy/argocd/local/*` |
| IaC (local) | Terraform: kind + helm providers | `infra/local`, `infra/modules/platform` |
| IaC (AWS, not applied) | Terraform aws provider, k3s on EC2 spot | `infra/aws`, `infra/aws/platform` |
| App onboarding | TOML config + Python renderer/watcher | `apps.toml`, `apps.py` |
| Task runner | Python | `tasks.py` |
| Docs | Markdown, Mermaid, screenshots | `Markdown/` |

Helm chart versions: argo-cd 10.20.12, argo-rollouts 2.44.1, kube-prometheus-stack 96.9.1, argocd-apps 2.0.10.

## 4. Verified results (all real, not simulated)

- **Firmware CI on GitHub:** built project-mad@d839af7 (59 files, 96.5 KiB) with 12/13 suites passing (`test_osc.py` is a known failure listed in that repo's README). The hub auto-imported it.
- **Extra branch builds uploaded:**
  - feature/rtos-modules: 13/14
  - feature/remove-uart: 12/13
  - feature/remove-llm-comments: **5/13 but a byte-identical .bin** to main. Removing comments broke the test harness, which finds functions by text, not the firmware.
- **Hub CI fully green:** test, image (0 fixable HIGH/CRITICAL CVEs), deploy. A real CI image passed a full canary.
- **Rollback demo:** pushed `FAIL_RATE=0.3`. The canary error ratio was **0.32**, giving `RolloutAborted ... canary-error-ratio assessed Failed`. `git revert` restored health.
- **Restore drill:** PASSED (restored build count = live count).
- **Terraform CI:** fmt, init and validate pass for all three roots.
- **Screenshots:** in `Markdown/images/` (hub list, build detail, Grafana dashboard showing the rollback, Argo CD tree).

## 5. Debugging stories (good interview material)

1. **CI image job failed and deploy was skipped:**
   - `trivy-action@0.28.0` no longer existed. Fixed by pinning the v0.36.0 commit SHA.
   - Trivy then found **49 HIGH/CRITICAL CVEs** in old modules and the old Go toolchain. Upgraded to Go 1.27 and current modules. The security gate did its job.
   - Deploy was skipped *by design*, because it `needs: image`.
2. **runAsNonRoot with a named user (`nonroot`):** Kubernetes can't verify a named user is non-root. Fixed with numeric uid 65532.
3. **ConfigMap not found:** Kustomize didn't rewrite hashed ConfigMap names inside a Rollout, which is a CRD. Fixed with `rollout-transform.yaml` (nameReference).
4. **The rollback demo found a bug:** Argo CD pruned the old ConfigMap the stable pods still used. Fixed with `Prune=false` on generated ConfigMaps.
5. **"Repository not found" in Argo CD:** the repo was private. Making it public fixed Argo CD access, GHCR pulls and visibility.
6. **Terraform providers wouldn't download:** this PC's IPv6 to HashiCorp fails. Fixed by downloading over IPv4, verifying the checksums and using the local plugin mirror (`%APPDATA%\terraform.d\plugins`).
7. **Terraform CI failed on Linux:** the lock files only had Windows checksums. Ran `terraform providers lock` for linux_amd64, windows_amd64 and darwin_arm64.
8. **Stuck Argo CD sync on an old hook:** patched `status.operationState.phase=Terminating` and deleted the hook Job.

## 6. How to run it (local, free)

Docker Desktop must be running. Sign-in isn't needed; it's free for personal and student use.

```powershell
cd C:\Users\admin\Documents\Project_Speedrun\shipyard
python tasks.py up          # ~10 min: kind + Argo CD + Rollouts + Prometheus/Grafana, then GitOps deploys
python tasks.py status
python tasks.py passwords   # Argo CD / Grafana admin + upload token
python tasks.py restore-drill
python tasks.py down        # free the laptop's memory when done
```

- Hub: http://localhost:8080
- Grafana: http://localhost:3000 ("Shipyard / firmware-hub" dashboard, read-only without login locally)
- Argo CD: http://localhost:8081 (read-only without login locally)
- Prometheus: http://localhost:9090
- Secrets are generated into `.secrets/local.json`, which is gitignored. They're never in git.
- Hands-on experiments to try: delete a pod (self-healing), scale the Rollout by hand (Argo CD reverts it), repeat the FAIL_RATE rollback demo, run the restore drill.

## 7. Resuming later

### (a) Onboard a real project repo
1. Copy `examples/demo-app/Dockerfile` (adapted to the language) and `.github/workflows/shipyard.yml` into the project.
2. The app must:
   - listen on `$PORT` (default 8080);
   - run as non-root (uid 65532);
   - have a health path;
   - optionally serve `http_requests_total{code}` on `/metrics` (this enables the canary analysis and SLO alerts);
   - be in a **public** repo.
3. Add a `[[app]]` block to `apps.toml`, run `python tasks.py apps`, commit and push.
4. Deploy right away by running the **apps-sync** workflow by hand (Actions tab), or wait up to 10 minutes. Open the app with `python tasks.py open <name>` (http://localhost:9000).
5. It's the first real end-to-end test of loop 3, so verify each step: app build → image in GHCR → apps-sync commit → Argo CD → canary → pods healthy.

### (b) Use AWS (costs money only while running)
- **Design:**
  - One **t4g.medium spot** instance running k3s (Ubuntu 24.04 arm64) in ap-southeast-1.
  - A VPC with a public subnet; no NAT, no EKS.
  - A security group open **only to the user's IP**.
  - IMDSv2 only, and an encrypted 20 GB gp3 disk.
  - An **AWS Budget of $5** that emails at 80% actual / 100% forecast spend.
- **Cost estimate (unverified):** about 0.5 THB an hour while running. If left on 24/7 it's about 350–400 THB a month, over the 300 THB cap, so **always run `aws-down` after a demo**.
- **Free credits:** new AWS accounts reportedly get up to $200 over 6 months on a free plan; check the current terms. The clock starts at sign-up, so sign up only when ready.
- **Steps:**
  1. Create an AWS account and an IAM access key. Set `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY`, or install the AWS CLI and run `aws configure`.
  2. Run `python tasks.py aws-up you@email`. It gets your IP, creates an ssh key in `.secrets/`, applies `infra/aws`, waits for k3s, fetches the kubeconfig, applies `infra/aws/platform` and creates the secrets.
  3. Use it at `http://<ip>:30080` (hub), `:30300` (Grafana), `:30081` (Argo CD).
  4. Run `python tasks.py aws-down`.
- The code is written and validated but has **never been applied**, so expect small first-run fixes, such as the k3s boot timing or the Argo CD admin login on AWS.

## 8. Environment quirks to remember

- **Tools** were installed with winget: Go 1.27, Docker Desktop, kind, kubectl, Helm, Terraform. Python 3.15 was already there. No `make`; `tasks.py` replaces it.
- **PATH:** in a fresh PowerShell inside Claude Code, refresh it first: `$env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User')`. Git Bash may not find `docker`; use PowerShell for docker, kind and terraform.
- **IPv6 to registry.terraform.io / releases.hashicorp.com fails** on this network. Any *new* Terraform provider must be downloaded over IPv4 into `%APPDATA%\terraform.d\plugins\registry.terraform.io/<ns>/<name>/<ver>/windows_amd64/`. Already mirrored: helm 3.3.0, kind 0.13.0, aws 6.75.0.
- **The CI bot commits to `main`** (image-tag bumps). Always `git pull --rebase` before pushing. It also reformats `deploy/apps/firmware-hub/kustomization.yaml`.
- **Anonymous GitHub API rate limit:** 60 requests an hour per IP.
- **Commit messages:** git identity is nongtanxd / nongtanxd@users.noreply.github.com, set repo-local. No AI attribution lines in commit messages from now on (the user's latest instruction).
- **Claude Code settings:** `C:\Users\admin\.claude\settings.json`.

## 9. Progress status

About 95% of everything planned is done. Open items:
- **(user-triggered)** The first real app in `apps.toml`.
- **(user-triggered)** The first real `aws-up` run.
- **(optional)** An Alertmanager receiver (Discord or email), short ADR notes in `Markdown/decisions/`, a GIF of the rollback demo.

## 10. Honest framing for interviews

- The build was done quickly *with an AI coding assistant*, which the posting lists as a plus ("experience using AI coding tools to build and ship faster").
- What the user must own is the **understanding**: why canary over rolling, what an error budget is, why GitOps, how the rollback was proven, and the debugging stories in section 5.
- The user plans to study `Markdown/LEARNING.md` and run the experiments in section 6 themselves.
