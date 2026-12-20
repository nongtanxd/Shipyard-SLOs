# Runbooks

The firmware-hub SLO is that **99% of requests succeed over 30 days**. That leaves an error budget of 1%. Dashboard: Grafana → "Shipyard / firmware-hub".

## FirmwareHubErrorBudgetBurnFast
**Meaning:** errors are above 14.4% over both the last 5 minutes and the last hour. At this rate the month's budget is gone in about 2 days.
1. Check whether a release is in progress: `kubectl argo rollouts get rollout firmware-hub -n shipyard`, or open Argo CD.
   If a canary is running, it should abort by itself. If the bad version already reached 100%, roll it back:
   `git revert <deploy commit> && git push`, then Argo CD syncs the previous version back.
2. Check which route is failing: the "Requests/s by status code" panel, or
   `sum by (route, code) (rate(http_requests_total{namespace="shipyard"}[5m]))`.
3. Check the database: `kubectl get pods -n shipyard -l app=postgres`, then the logs of a hub pod. `/readyz` fails if Postgres can't be reached.
4. Check the config: is `FAIL_RATE` set above 0 in `deploy/apps/firmware-hub/kustomization.yaml`?

## FirmwareHubErrorBudgetBurnSlow
**Meaning:** errors are above 6% over both the last 30 minutes and the last 6 hours. Not an emergency yet, but it will use up the budget within days.
Use the same checks as above. Look for a single route or an intermittent dependency, and open an issue if the cause isn't obvious.

## FirmwareHubDown
**Meaning:** Prometheus hasn't scraped any hub pod for 5 minutes.
1. `kubectl get rollout,pods -n shipyard`: look for CrashLoopBackOff, ImagePullBackOff or Pending pods.
2. If the image can't be pulled, check that the GHCR package `firmware-hub` is public, or that the `:local` image was loaded with `python tasks.py hub-image`.
3. If the secret is missing, run `python tasks.py secrets`.

## FirmwareHubSyncStale
**Meaning:** no successful import from GitHub Releases for over an hour.
1. Hub logs: `kubectl logs -n shipyard -l app=firmware-hub | grep sync`.
2. A GitHub API rate limit (HTTP 403) means you should set `GITHUB_TOKEN` in the `firmware-hub-env` secret.
3. Builds already imported keep being served, so users only miss new builds.

## Restore from backup
1. Backups run nightly at 02:00 UTC into the `pg-backups` volume. Take one now with `python tasks.py backup`.
2. Run `python tasks.py restore-drill` to prove the newest dump restores. It restores into a scratch Postgres and compares row counts with the live data.
3. To restore for real:
   `kubectl exec -n shipyard postgres-0 -- pg_restore -U hub -d hub --clean --if-exists /path/to/dump`. First copy the dump in with `kubectl cp`.
