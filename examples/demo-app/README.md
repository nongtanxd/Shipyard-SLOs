# shipyard-demo-app

A tiny Go web app hosted on [Shipyard](https://github.com/nongtanxd/Shipyard-SLOs). It shows everything an app needs to get Shipyard's golden path:

- a `Dockerfile`,
- `.github/workflows/shipyard.yml` (8 lines, calls Shipyard's shared build),
- a health check on `/healthz`,
- optionally, `http_requests_total{code}` on `/metrics`, for canary analysis and SLO alerts.

Push to `main`. Shipyard builds, scans and publishes the image, deploys it as a canary within about 10 minutes, and rolls it back automatically if errors rise.
