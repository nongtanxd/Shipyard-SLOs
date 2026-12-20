#!/usr/bin/env python3
"""Shipyard task runner (works the same on Windows, macOS and Linux).

  python tasks.py up              create the kind cluster + platform, secrets, hub image
  python tasks.py down            delete the local cluster
  python tasks.py status          rollout, pods and Argo CD apps at a glance
  python tasks.py passwords       Argo CD and Grafana admin passwords
  python tasks.py hub-image       build firmware-hub and load it into kind as :local
  python tasks.py fw-build SRC    build + test firmware from a project-mad checkout into out/
  python tasks.py upload          upload out/ to the local hub (http://localhost:8080)
  python tasks.py backup          run the pg_dump backup job now
  python tasks.py restore-drill   restore the newest backup into a scratch DB and compare
"""
import base64
import json
import secrets
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent
CLUSTER = "shipyard"
CTX = f"kind-{CLUSTER}"
NS = "shipyard"
IMAGE = "ghcr.io/nongtanxd/firmware-hub:local"
SECRETS_FILE = ROOT / ".secrets" / "local.json"


def sh(*cmd, check=True, capture=False, input=None, quiet=False):
    shown = " ".join("Authorization: Bearer ***" if c.startswith("Authorization:") else c for c in cmd)
    if not quiet:
        print("+", shown, flush=True)
    r = subprocess.run(cmd, check=check, text=True, input=input,
                       capture_output=capture)
    return r.stdout.strip() if capture else r.returncode


def kubectl(*args, **kw):
    return sh("kubectl", "--context", CTX, *args, **kw)


def local_secrets() -> dict:
    """Random passwords, generated once and kept outside git in .secrets/local.json."""
    if SECRETS_FILE.exists():
        return json.loads(SECRETS_FILE.read_text())
    SECRETS_FILE.parent.mkdir(exist_ok=True)
    s = {"pg_password": secrets.token_urlsafe(18), "upload_token": secrets.token_urlsafe(24)}
    SECRETS_FILE.write_text(json.dumps(s, indent=2))
    return s


def apply_secrets():
    s = local_secrets()
    db_url = f"postgres://hub:{s['pg_password']}@postgres:5432/hub?sslmode=disable"
    manifests = f"""
apiVersion: v1
kind: Namespace
metadata: {{ name: {NS} }}
---
apiVersion: v1
kind: Secret
metadata: {{ name: postgres-auth, namespace: {NS} }}
stringData: {{ password: "{s['pg_password']}" }}
---
apiVersion: v1
kind: Secret
metadata: {{ name: firmware-hub-env, namespace: {NS} }}
stringData:
  DATABASE_URL: "{db_url}"
  UPLOAD_TOKEN: "{s['upload_token']}"
"""
    kubectl("apply", "-f", "-", input=manifests)


def hub_image():
    sh("docker", "build", "-t", IMAGE, "--build-arg", "VERSION=local",
       str(ROOT / "services" / "firmware-hub"))
    sh("kind", "load", "docker-image", IMAGE, "--name", CLUSTER)


def up():
    tf = ["terraform", f"-chdir={ROOT / 'infra' / 'local'}"]
    sh(*tf, "init", "-input=false")
    sh(*tf, "apply", "-auto-approve", "-input=false")
    apply_secrets()
    hub_image()
    print("\nPlatform is up. Argo CD is now syncing deploy/ from GitHub.")
    print("  firmware-hub  http://localhost:8080")
    print("  Grafana       http://localhost:3000   (python tasks.py passwords)")
    print("  Argo CD       http://localhost:8081")
    print("  Prometheus    http://localhost:9090")


def down():
    sh("terraform", f"-chdir={ROOT / 'infra' / 'local'}", "destroy", "-auto-approve", "-input=false")


def status():
    kubectl("get", "applications", "-n", "argocd", check=False)
    kubectl("get", "rollout,pods", "-n", NS, check=False)


def passwords():
    def secret(ns, name, key):
        raw = kubectl("get", "secret", "-n", ns, name, "-o", f"jsonpath={{.data.{key}}}", capture=True)
        return base64.b64decode(raw).decode()
    print("Argo CD  admin /", secret("argocd", "argocd-initial-admin-secret", "password"))
    print("Grafana  admin /", secret("monitoring", "kube-prometheus-stack-grafana", "admin-password"))
    print("Upload token   /", local_secrets()["upload_token"])


def fw_build(src: str):
    out = ROOT / "out"
    out.mkdir(exist_ok=True)
    src = Path(src).resolve()
    # Read git info here on the host: inside the container a worktree's .git file points
    # at a Windows path that does not exist there.
    def git(*a):
        return sh("git", "-C", str(src), *a, capture=True, check=False, quiet=True)
    env = {"FW_BRANCH": git("rev-parse", "--abbrev-ref", "HEAD"),
           "FW_COMMIT": git("rev-parse", "HEAD"),
           "FW_COMMIT_MSG": git("log", "-1", "--format=%s")}
    sh("docker", "build", "-q", "-t", "fw-toolchain:dev", str(ROOT / "toolchain"))
    sh("docker", "run", "--rm", "-v", f"{src}:/src:ro", "-v", f"{out}:/out",
       *[x for k, v in env.items() if v for x in ("-e", f"{k}={v}")],
       "fw-toolchain:dev", "/src", "/out")


def upload(url="http://localhost:8080"):
    out = ROOT / "out"
    sh("curl", "-sS", "-f", "-X", "POST", "-H", f"Authorization: Bearer {local_secrets()['upload_token']}",
       "-F", f"manifest=@{out / 'manifest.json'}", "-F", f"firmware=@{out / 'oscilloscope.bin'}",
       f"{url}/api/builds")
    print()


def backup() -> None:
    job = f"pg-backup-manual-{int(time.time())}"
    kubectl("create", "job", "-n", NS, job, "--from=cronjob/pg-backup")
    kubectl("wait", "-n", NS, f"job/{job}", "--for=condition=complete", "--timeout=180s")
    kubectl("logs", "-n", NS, f"job/{job}")


RESTORE_SCRIPT = r"""
set -eu
latest=$(ls -t /backups/hub-*.dump | head -1)
initdb -D /tmp/db -U postgres >/dev/null
pg_ctl -D /tmp/db -o "-k /tmp -c listen_addresses=''" -w start >/dev/null
createdb -h /tmp -U postgres hub
pg_restore -h /tmp -U postgres -d hub --no-owner "$latest"
restored=$(psql -h /tmp -U postgres -d hub -tAc "select count(*) from builds")
blobs=$(psql -h /tmp -U postgres -d hub -tAc "select count(*) from firmware_blobs")
live=$(psql -h postgres -U hub -d hub -tAc "select count(*) from builds")
echo "backup file:     $latest"
echo "restored builds: $restored (firmware blobs: $blobs)"
echo "live builds:     $live"
if [ "$restored" = "$live" ] && [ "$blobs" = "$restored" ]; then echo "RESTORE DRILL PASSED"; else echo "RESTORE DRILL FAILED"; exit 1; fi
"""


def restore_drill():
    """Take a fresh backup, restore it into a throwaway Postgres, compare with live data."""
    backup()
    name = f"restore-drill-{int(time.time())}"
    job = {
        "apiVersion": "batch/v1", "kind": "Job",
        "metadata": {"name": name, "namespace": NS},
        "spec": {"backoffLimit": 0, "ttlSecondsAfterFinished": 600, "template": {"spec": {
            "restartPolicy": "Never",
            "securityContext": {"runAsUser": 70, "runAsGroup": 70, "fsGroup": 70},
            "containers": [{
                "name": "drill", "image": "postgres:16-alpine",
                "command": ["sh", "-c", RESTORE_SCRIPT],
                "env": [{"name": "PGPASSWORD", "valueFrom": {"secretKeyRef": {"name": "postgres-auth", "key": "password"}}}],
                "volumeMounts": [{"name": "backups", "mountPath": "/backups", "readOnly": True}],
            }],
            "volumes": [{"name": "backups", "persistentVolumeClaim": {"claimName": "pg-backups"}}],
        }}},
    }
    kubectl("apply", "-f", "-", input=json.dumps(job))
    ok = kubectl("wait", "-n", NS, f"job/{name}", "--for=condition=complete", "--timeout=180s", check=False) == 0
    kubectl("logs", "-n", NS, f"job/{name}", check=False)
    sys.exit(0 if ok else 1)


COMMANDS = {
    "up": up, "down": down, "status": status, "passwords": passwords, "secrets": apply_secrets,
    "hub-image": hub_image, "fw-build": fw_build, "upload": upload, "backup": backup,
    "restore-drill": restore_drill,
}

if __name__ == "__main__":
    if len(sys.argv) < 2 or sys.argv[1] not in COMMANDS:
        sys.exit(__doc__)
    COMMANDS[sys.argv[1]](*sys.argv[2:])
