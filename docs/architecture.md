# Shipyard architecture

```mermaid
flowchart LR
  dev([Firmware dev pushes to<br/>pmipheta/project-mad])
  hubdev([Platform dev pushes to<br/>shipyard/services/firmware-hub])

  subgraph GHA[GitHub Actions]
    fwci["firmware.yml<br/>toolchain container:<br/>arm-none-eabi-gcc build<br/>+ 13 host test suites"]
    hubci["hub.yml<br/>gofmt · vet · tests + Postgres<br/>docker build · Trivy scan"]
  end

  rel[(GitHub Releases<br/>fw-branch-sha:<br/>manifest.json + .bin)]
  ghcr[(GHCR<br/>firmware-hub image)]
  gitops[(deploy/ in git<br/>Kustomize manifests)]

  subgraph K8s["Kubernetes (kind on laptop, or k3s on one EC2 spot)"]
    argo[Argo CD]
    rollout["Argo Rollouts<br/>canary 20% → 50% → 100%"]
    hub["firmware-hub pods (Go)"]
    pg[(Postgres<br/>builds + .bin)]
    prom[Prometheus + Grafana<br/>SLO 99% success]
    cron[pg_dump backup CronJob]
  end

  user([Teammate opens<br/>Firmware Hub, downloads<br/>latest green .bin, flashes board])

  dev --> fwci --> rel
  hubdev --> hubci --> ghcr
  hubci -- "bump image tag" --> gitops
  gitops --> argo --> rollout --> hub
  ghcr --> hub
  hub -- "sync every 5 min" --> rel
  hub --> pg
  cron --> pg
  prom -- "error rate check:<br/>bad canary = auto rollback" --> rollout
  hub -. metrics .-> prom
  user --> hub
```

**Two loops:**
1. **Firmware loop:** a firmware commit triggers a containerised build and the host tests. The result becomes a GitHub Release, the hub imports it, and teammates download it.
2. **Platform loop:** a hub code change goes through tests, an image scan and a git commit with the new image tag. Argo CD then deploys it as a canary. Prometheus checks it, and the rollout is promoted or rolled back automatically.
