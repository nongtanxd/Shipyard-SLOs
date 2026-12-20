# Shipyard, explained from zero

This guide explains every tool and term used in this project, why each one is here, and how the pieces connect. Read it top to bottom once, then use it as a dictionary.

---

## 1. The big picture in one paragraph

Your friend's team writes **firmware** (the C program that runs on the STM32 oscilloscope board).
Shipyard is a **platform**: a set of automated machinery around that code. When someone pushes a change:
1. The firmware is **built and tested automatically**.
2. The result is **published**.
3. A small website, the **Firmware Hub**, lists every build so anyone can download the right `.bin` to flash.

The website itself is deployed and watched the way big companies such as LINE MAN Wongnai run their services:
- It runs in **containers** on **Kubernetes**.
- It's deployed through **GitOps**.
- New versions are released **gradually (canary)**, with an **automatic rollback** if they misbehave.
- It's **monitored against an SLO** and **backed up**.

That's what "Platform Engineering" means: you build the roads, so product teams can drive fast and safely.

---

## 2. Glossary (the words you'll hear)

### Code and building
- **Firmware:** software that runs directly on a microcontroller (here the STM32F767), with no operating system like Windows underneath.
- **Toolchain / cross-compiler (`arm-none-eabi-gcc`):** a compiler that runs on a PC but produces machine code for a *different* chip (ARM Cortex-M7). STM32CubeIDE bundles one, and we use the same compiler without the IDE.
- **`.elf` / `.bin`:** the compiled firmware. `.elf` has debug info. `.bin` is the raw bytes you flash onto the chip.
- **Host tests:** tests that compile pieces of the firmware's C code for the PC (the "host"), so they run without the board. Your repo already had 13 of these suites.
- **Manifest:** a small JSON file describing a build: commit, branch, test results, size and checksum. Our `fw_build.py` writes `manifest.json`.
- **Checksum / SHA-256:** a fingerprint of a file. If even one byte changes, the fingerprint changes. The hub uses it to prove the `.bin` you download is the exact one CI built.

### Containers
- **Container:** a packaged program plus everything it needs (libraries, settings), running isolated from the rest of the computer. It's like a lightweight virtual machine.
- **Image:** the *recipe result* a container starts from, like a frozen snapshot. `firmware-hub:<version>` is an image.
- **Dockerfile:** the recipe for building an image. We have two: `toolchain/Dockerfile` (the firmware build environment) and `services/firmware-hub/Dockerfile`.
- **Docker / Docker Desktop:** the program that builds images and runs containers on your PC.
- **Multi-stage build:** a Dockerfile that compiles in one big image, then copies only the final program into a tiny image. That's why the hub image is about 29 MB instead of about 800 MB.
- **Distroless:** a minimal base image with no shell or package manager, which leaves less for attackers to use.
- **Registry (GHCR):** online storage for images. GHCR is GitHub Container Registry. CI pushes there, and Kubernetes downloads (pulls) from there.

### Kubernetes (k8s)
- **Kubernetes:** a system that runs containers across machines and keeps them in the state you asked for. You say "I want 5 copies of the hub", and it makes that true, restarting any copy that dies.
- **Cluster / node:** a cluster is a group of machines Kubernetes manages, and each machine is a node.
- **kind:** "Kubernetes IN Docker". It runs a whole cluster inside a Docker container on your laptop, for free.
- **k3s:** a lightweight Kubernetes for small servers. It's our plan for the cheap AWS option.
- **kubectl:** the command-line tool for talking to a cluster (`kubectl get pods`).
- **Manifest (YAML):** a text file describing what you want in the cluster. Everything in `deploy/` is YAML manifests.
- **Pod:** the smallest unit, one or more containers running together. Each hub copy is a pod.
- **Deployment / ReplicaSet:** a Deployment says "run N pods of this version". Each version gets a ReplicaSet behind the scenes.
- **StatefulSet:** like a Deployment, but for things with data that must stay put, such as Postgres.
- **Service / NodePort:** a Service is a stable address for a group of pods. NodePort exposes it on the machine, which is how `localhost:8080` reaches the hub.
- **Namespace:** a folder inside the cluster. Our app lives in `shipyard`, monitoring in `monitoring`, and Argo CD in `argocd`.
- **ConfigMap / Secret:** settings given to pods. Secrets hold passwords. Ours are created by `tasks.py` and **never stored in git**.
- **PVC (PersistentVolumeClaim):** a request for disk space that survives pod restarts. Postgres data and the backups use them.
- **Job / CronJob:** a Job runs a task once to completion, and a CronJob runs one on a schedule. Database migrations are a Job, and the nightly backup is a CronJob.
- **Probes (readiness/liveness):** health checks. Readiness means "can this pod take traffic yet?" (it checks the database). Liveness means "is it stuck? If so, restart it."
- **Helm / chart:** a package manager for Kubernetes. A chart is a bundle of YAML for an app. We install Argo CD, Argo Rollouts and Prometheus as charts.
- **Kustomize:** a tool that assembles and tweaks YAML without templates. It sets the image tag and generates ConfigMaps for us.
- **CRD (Custom Resource):** a new object type added to Kubernetes by a tool, for example `Rollout` (from Argo Rollouts) and `ServiceMonitor` (from Prometheus).

### Infrastructure as Code (IaC)
- **IaC:** describing infrastructure (clusters, servers, installed tools) in code files instead of clicking around. It's repeatable, reviewable and version-controlled.
- **Terraform:** the most popular IaC tool. You write `.tf` files, `terraform apply` makes reality match them, and `destroy` removes it all.
- **Provider:** a Terraform plugin that knows how to talk to something. We use `kind` (makes clusters) and `helm` (installs charts). Later we'll add `aws`.
- **State:** Terraform's memory of what it created (`terraform.tfstate`). It's excluded from git because it can contain secrets.
- **Module:** a reusable chunk of Terraform. `infra/modules/platform` installs the add-ons, and both the local and AWS setups reuse it.

### CI/CD and GitOps
- **CI (Continuous Integration):** every push automatically builds and tests the code, so mistakes are caught in minutes.
- **CD (Continuous Delivery/Deployment):** getting tested code onto servers automatically.
- **GitHub Actions / workflow / job / step:**
  - GitHub's CI service runs **workflows** (the YAML files in `.github/workflows/`).
  - A workflow has **jobs**, and a job has **steps**.
  - `needs:` makes a job wait for another job and skip if that one failed.
- **Runner:** the temporary machine GitHub lends you to run a job.
- **GitHub Release:** a tagged snapshot with files attached. Each firmware build becomes the release `fw-<branch>-<sha>`.
- **GitOps:** *git is the single source of truth for what runs*. Nobody runs `kubectl apply` by hand. You change YAML in git, and a robot makes the cluster match. Rolling back is a `git revert`. Every change has an author, a reason and a history.
- **Argo CD:** that robot. It watches `deploy/` in the GitHub repo and syncs the cluster to it.
  - **Synced** means the cluster matches git.
  - **OutOfSync** means it doesn't yet.
  - **Self-heal** means that if someone changes the cluster by hand, Argo CD puts it back.
- **App of apps:** one root Argo CD Application whose only job is to create the other Applications (postgres, firmware-hub, loadgen).
- **Sync hook (PreSync):** a Job Argo CD runs *before* applying changes. We use it to run database migrations first.

### Releasing safely
- **Canary release:** named after canaries in coal mines. A new version first gets a small share of traffic. If it's healthy it gets more. If not, it's pulled out before most users notice.
- **Argo Rollouts / Rollout:** the tool that does canaries. Our `Rollout` goes 20%, then a check, then 50%, then a check, then 100%.
- **AnalysisTemplate / AnalysisRun:** the "check" step. It asks Prometheus for the canary's error ratio and fails if it's 5% or more.
- **Rollback / abort:** when analysis fails, Rollouts scales the canary away and keeps the old (stable) version serving.
- **Pod template hash:** a short ID Kubernetes gives each version of the pods. We copy it into metrics, so Prometheus can tell canary traffic from stable traffic.
- **Load generator (loadgen):** a pod that sends steady fake traffic, so there's always something to measure, even at 3 a.m.

### Observability and reliability (SRE)
- **Metrics:** numbers over time, such as requests per second and errors. The hub exposes them at `/metrics`.
- **Prometheus:** collects (scrapes) metrics from every pod every few seconds, stores them and answers queries in **PromQL**.
- **ServiceMonitor:** tells Prometheus what to scrape.
- **Grafana:** draws dashboards from Prometheus data. Ours is "Shipyard / firmware-hub".
- **Alertmanager:** sends the alerts Prometheus raises (to email, Slack and so on).
- **SLI / SLO / SLA:**
  - **SLI** (indicator) is what you measure, here "% of requests that succeed".
  - **SLO** (objective) is your target, here "99% over 30 days".
  - **SLA** is a contractual promise to customers. We don't have one.
- **Error budget:** the 1% you're *allowed* to fail. If you burn it fast, stop shipping features and fix reliability.
- **Burn rate:** how fast you're spending the budget. 14.4x means the month's budget is gone in about 2 days, which pages someone. 6x means about 5 days, which raises a warning.
- **Runbook:** written steps for responding to a specific alert (`Markdown/runbooks.md`).
- **Backup / restore drill:** a backup you have never restored is just a hope. The drill restores the newest dump into a scratch database and compares it to the live data.
- **Migration:** a versioned change to the database structure (`migrations/0001_init.sql`), applied automatically and exactly once.

### Security
- **CVE:** a publicly known security bug, with an ID like CVE-2025-22869.
- **Trivy:** a scanner that lists the CVEs in an image's libraries. Our CI **refuses to ship** an image with a fixable HIGH or CRITICAL CVE.
- **Non-root, read-only filesystem, dropped capabilities:** container hardening. Even if the app were hacked, it couldn't do much.
- **Pinning by SHA:** referencing a third-party GitHub Action by its exact commit, not a movable tag, so nobody can swap in malicious code under the same name.
- **Token / bearer auth:** the upload API requires a secret token, kept outside git.

---

## 3. What each part of the repo does

| Path | Tech | Job |
|---|---|---|
| `toolchain/` | Docker, Python | A reproducible firmware build: compile, run the 13 test suites, write the manifest |
| `services/firmware-hub/` | Go, Postgres | The web app: lists builds, serves `.bin` files, imports GitHub Releases, exposes metrics |
| `.github/workflows/firmware.yml` | GitHub Actions | CI for the firmware: build, test, publish a Release |
| `.github/workflows/hub.yml` | GitHub Actions, Trivy, GHCR | CI/CD for the hub: test, build image, scan, push, bump the tag in git |
| `deploy/` | Kubernetes YAML, Kustomize, Argo CD | The desired state of the cluster: the GitOps source of truth |
| `infra/` | Terraform, Helm | Creates the cluster and installs Argo CD, Rollouts, Prometheus and Grafana |
| `tasks.py` | Python | One-command shortcuts: up, down, status, backup, restore-drill… |
| `Markdown/` | Markdown, Mermaid | Architecture diagram, runbooks, this guide, progress log |

---

## 4. The two loops, step by step

**Loop 1, firmware (for the oscilloscope team):**
1. Someone pushes to `pmipheta/project-mad`. Our workflow also runs every 6 hours, or on demand.
2. A GitHub runner checks out the firmware and builds the toolchain image (cached after the first time).
3. `fw_build.py` compiles 59 files into `oscilloscope.bin` (96.5 KiB) and runs the 13 test suites (today 12/13 pass, which is a known issue in the repo).
4. The workflow publishes the Release `fw-main-d839af7` with the `.bin` and `manifest.json`.
5. Every 5 minutes the hub (running in Kubernetes) checks GitHub Releases, downloads new ones, verifies the checksum and stores them in Postgres.
6. A teammate opens the hub, sees which build is the "latest green", and downloads it.

**Loop 2, the platform (for the hub itself):**
1. You change the Go code and push.
2. `hub.yml`, job **test**: format check, `go vet` and the tests, including one against a real Postgres.
3. Job **image**: build the image, scan it with Trivy, push it to GHCR as `firmware-hub:<commit-sha>`.
4. Job **deploy**: a bot commits "deploy: firmware-hub <sha>" to `deploy/apps/firmware-hub/kustomization.yaml`. *CI never touches the cluster.*
5. Argo CD sees the commit and runs the migration Job (PreSync), then updates the Rollout.
6. Argo Rollouts sends 20% of pods to the new version and waits 60 s. Analysis asks Prometheus for the canary's error ratio and needs it below 5%. Then 50%, another check, then 100%.
7. If a check fails, the rollout aborts and the stable version keeps serving. You then `git revert` the bad commit.

---

## 5. What actually happened while building it (real problems, real fixes)

These are worth telling in an interview. They show you can debug a platform, not just write YAML.

1. **CI "image" job failed and "deploy" was skipped (twice, for different reasons).**
   - *First time:* the workflow referenced `trivy-action@0.28.0`, a version name that no longer exists. Its releases now start with "v". GitHub couldn't even start the job. **Fix:** pin to the exact commit of v0.36.0. "Deploy" was skipped because it `needs: image`. That's by design, so nothing unbuilt or unscanned can deploy.
   - *Second time:* the scan ran and **found 49 HIGH/CRITICAL CVEs** in old library versions (pgx, x/crypto, the Go standard library). **Fix:** upgrade the Go toolchain to 1.27 and all modules, rescan locally (0 found), push. The pipeline then went fully green. *The security gate did its job.*
2. **"container has runAsNonRoot and image has non-numeric user":** Kubernetes can't verify a *named* user is non-root. **Fix:** use the numeric user ID 65532.
3. **"configmap firmware-hub-config not found":** Kustomize adds a content hash to generated ConfigMap names, but didn't know a `Rollout` refers to them, because Rollout is a CRD. **Fix:** a small `rollout-transform.yaml` that teaches it.
4. **The rollback demo uncovered a bug:** when the bad config was synced, Argo CD *pruned* (deleted) the old ConfigMap that the stable pods still needed, so a restarting stable pod couldn't start. **Fix:** mark generated ConfigMaps `Prune=false`.
5. **Argo CD said "Repository not found":** the repo was private. Making it public fixed Argo CD access, GHCR image pulls and portfolio visibility all at once.
6. **Terraform couldn't download providers:** IPv6 connections to HashiCorp's servers fail on this network. **Fix:** download over IPv4, verify the checksum, and place the providers in Terraform's local plugin folder.

---

## 6. Proof it works (recorded 2026-12-20)

- Firmware CI built and tested `project-mad@d839af7` on GitHub and published the release. The hub imported it by itself.
- The hub CI went **test ✅, image ✅ (0 fixable HIGH/CRITICAL CVEs), deploy ✅**. The bot commit triggered a real canary, which passed both analysis checks.
- **Rollback demo:**
  1. Pushed `FAIL_RATE=0.3`.
  2. The canary measured a **32% error ratio** against a 5% limit.
  3. The rollout aborted with *"Metric canary-error-ratio assessed Failed"*, and the bad version never got past 20%.
  4. A `git revert` restored everything to healthy.
- **Restore drill:** backup `hub-20261220T090235Z.dump` restored, with 1 build in the restored database and 1 in the live one. **PASSED.**

---

## 7. Try it yourself

```bash
python tasks.py status          # what's running
python tasks.py passwords       # logins for Argo CD and Grafana
# open http://localhost:8081 (Argo CD), http://localhost:3000 (Grafana), http://localhost:8080 (hub)
kubectl --context kind-shipyard get rollout firmware-hub -n shipyard -w   # watch a canary live
```

To repeat the rollback demo:
1. Set `FAIL_RATE=0.3` in `deploy/apps/firmware-hub/kustomization.yaml`, then commit and push.
2. Watch the canary get rejected.
3. Undo it with `git revert HEAD && git push`.
