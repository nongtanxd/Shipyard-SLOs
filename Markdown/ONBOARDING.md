# Host your own app on Shipyard

Shipyard can run any of your web apps or APIs with the same golden path the Firmware Hub uses:
- an image build with a security scan,
- GitOps deploys,
- canary releases with automatic rollback,
- monitoring and SLO alerts.

## What your app needs (the contract)

1. **A `Dockerfile`** at the repo root. Any language works.
2. **It listens on `$PORT`** (8080 by default) and **runs as a non-root user**. With a distroless image, add `USER 65532:65532`.
3. **A health path** that returns 200 when the app is ready, for example `/healthz`.
4. **Optional, but it unlocks the automatic rollback and SLO alerts:** serve `http_requests_total{code="..."}` on `/metrics`. Most languages have a Prometheus client library. `examples/demo-app/main.go` shows a 20-line hand-written version.
5. **This file** at `.github/workflows/shipyard.yml`:

```yaml
name: shipyard
on:
  push:
    branches: [main]
  workflow_dispatch:
permissions:
  contents: read
  packages: write
jobs:
  build:
    uses: nongtanxd/Shipyard-SLOs/.github/workflows/app-build.yml@main
```

The repo must be **public**, so its image is public and the cluster can pull it without a password.

## Add it to Shipyard (3 steps)

1. Add it to `apps.toml`:
   ```toml
   [[app]]
   name = "todo-api"
   repo = "https://github.com/you/todo-api"
   health = "/healthz"
   metrics = true
   ```
2. Run `python tasks.py apps`. It writes `deploy/apps/todo-api/` and the Argo CD Application.
3. Commit and push. That's it.

## What happens next

1. Every push to your app's `main` builds, scans and publishes `ghcr.io/you/todo-api:<commit>`.
2. Every 10 minutes, Shipyard's **apps-sync** job checks each repo in `apps.toml`. If the newest commit has an image, it writes that tag into `deploy/` and commits. To deploy right away, run the **apps-sync** workflow by hand on GitHub (Actions → apps-sync → Run workflow).
3. Argo CD rolls the new version out as a canary: 50% first, then (if `metrics = true`) a Prometheus check that the canary's error rate is under 5%, then 100%. A failing canary is aborted automatically.
4. The app runs in its own namespace, named after the app.

Open it locally with `python tasks.py open todo-api`, then go to http://localhost:9000.

## Remove an app

Delete its block from `apps.toml`, then run `python tasks.py apps`, commit and push. Argo CD deletes it from the cluster.

## Why polling instead of webhooks?

With polling, the app repo needs **no secret tokens** for Shipyard. It only publishes an image. Shipyard decides when to deploy, and the decision is a git commit you can see and revert. A deploy can take up to 10 minutes longer, which is a fair trade for a personal platform.
