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

  Hosting other repos (see Markdown/ONBOARDING.md):
  python tasks.py apps            render apps.toml into deploy/ (then commit + push)
  python tasks.py open NAME [PORT] open an app at http://localhost:PORT (default 9000)

  AWS (costs money while it runs; see infra/aws/main.tf):
  python tasks.py aws-up EMAIL    create one k3s spot server + platform; EMAIL gets budget alerts
  python tasks.py aws-down        destroy everything on AWS (do this after every demo)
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


KUBE_ARGS = ["--context", CTX]  # aws-up switches this to the AWS kubeconfig


def kubectl(*args, **kw):
    return sh("kubectl", *KUBE_ARGS, *args, **kw)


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
    # Delete the kind container directly instead of `terraform destroy`: uninstalling each
    # Helm chart one by one can hang forever (kube-prometheus-stack waits on finalizers
    # its already-removed operator should clear). Everything lives inside the container,
    # so deleting it removes it all in seconds.
    sh("kind", "delete", "cluster", "--name", CLUSTER)
    # The local Terraform state only describes this throwaway cluster; drop it so the
    # next `up` starts clean instead of refreshing resources that no longer exist.
    local = ROOT / "infra" / "local"
    for name in ("terraform.tfstate", "terraform.tfstate.backup", ".terraform.tfstate.lock.info"):
        (local / name).unlink(missing_ok=True)
    print("Local cluster deleted. Run `python tasks.py up` to start again.")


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


def apps():
    sh(sys.executable, str(ROOT / "apps.py"), "render")


def open_app(name, port="9000"):
    print(f"{name} -> http://localhost:{port}   (Ctrl+C to stop)")
    kubectl("port-forward", "-n", name, f"svc/{name}", f"{port}:80", check=False)


AWS_DIR = ROOT / "infra" / "aws"
AWS_KEY = ROOT / ".secrets" / "aws_ed25519"
AWS_KUBECONFIG = ROOT / ".secrets" / "aws-kubeconfig.yaml"


def aws_vars(email="unused@example.com", cidr="192.0.2.1/32"):
    if not AWS_KEY.exists():
        AWS_KEY.parent.mkdir(exist_ok=True)
        sh("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "shipyard", "-f", str(AWS_KEY))
    pub = Path(str(AWS_KEY) + ".pub").read_text().strip()
    return ["-var", f"admin_cidr={cidr}", "-var", f"ssh_public_key={pub}", "-var", f"alert_email={email}"]


def aws_up(alert_email):
    """Step 1: network + spot server + budget. Step 2: platform add-ons via Helm."""
    global KUBE_ARGS
    my_ip = sh("curl", "-4", "-s", "https://checkip.amazonaws.com", capture=True)
    tf = ["terraform", f"-chdir={AWS_DIR}"]
    sh(*tf, "init", "-input=false")
    sh(*tf, "apply", "-auto-approve", "-input=false", *aws_vars(alert_email, f"{my_ip}/32"))
    ip = sh(*tf, "output", "-raw", "public_ip", capture=True)

    ssh = ["ssh", "-i", str(AWS_KEY), "-o", "StrictHostKeyChecking=accept-new",
           "-o", "ConnectTimeout=10", f"ubuntu@{ip}"]
    print(f"waiting for k3s on {ip} ...", flush=True)
    for _ in range(40):
        if sh(*ssh, "sudo k3s kubectl get nodes", check=False, capture=False, quiet=True) == 0:
            break
        time.sleep(15)
    else:
        sys.exit("k3s did not come up in 10 minutes; check: " + " ".join(ssh) + " 'sudo journalctl -u k3s'")
    kubeconfig = sh(*ssh, "sudo cat /etc/rancher/k3s/k3s.yaml", capture=True, quiet=True)
    kubeconfig = kubeconfig.replace("127.0.0.1", ip).replace(": default", ": shipyard-aws")
    AWS_KUBECONFIG.write_text(kubeconfig)

    ptf = ["terraform", f"-chdir={AWS_DIR / 'platform'}"]
    sh(*ptf, "init", "-input=false")
    sh(*ptf, "apply", "-auto-approve", "-input=false", "-var", f"kubeconfig={AWS_KUBECONFIG}")
    KUBE_ARGS = ["--kubeconfig", str(AWS_KUBECONFIG), "--context", "shipyard-aws"]
    apply_secrets()
    print(f"\nAWS platform is up (reachable only from {my_ip}):")
    print(f"  firmware-hub  http://{ip}:30080      Grafana http://{ip}:30300")
    print(f"  Argo CD       http://{ip}:30081      Prometheus http://{ip}:30090")
    print(f"  kubectl --kubeconfig {AWS_KUBECONFIG} get pods -A")
    print("REMEMBER: python tasks.py aws-down when you are done (it costs money while running).")


def aws_down():
    ptf = ["terraform", f"-chdir={AWS_DIR / 'platform'}"]
    if AWS_KUBECONFIG.exists():
        # Best effort: the server is about to disappear anyway.
        sh(*ptf, "destroy", "-auto-approve", "-input=false", "-var", f"kubeconfig={AWS_KUBECONFIG}", check=False)
    for f in (AWS_DIR / "platform").glob("terraform.tfstate*"):
        f.unlink()
    sh("terraform", f"-chdir={AWS_DIR}", "destroy", "-auto-approve", "-input=false", *aws_vars())
    AWS_KUBECONFIG.unlink(missing_ok=True)
    print("All AWS resources are destroyed. Nothing is running, so nothing is billed.")


COMMANDS = {
    "up": up, "down": down, "status": status, "passwords": passwords, "secrets": apply_secrets,
    "hub-image": hub_image, "fw-build": fw_build, "upload": upload, "backup": backup,
    "restore-drill": restore_drill, "aws-up": aws_up, "aws-down": aws_down,
    "apps": apps, "open": open_app,
}

if __name__ == "__main__":
    if len(sys.argv) < 2 or sys.argv[1] not in COMMANDS:
        sys.exit(__doc__)
    COMMANDS[sys.argv[1]](*sys.argv[2:])
