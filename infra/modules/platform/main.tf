# Platform add-ons, shared by the local kind cluster and the AWS k3s server:
#   Argo CD (GitOps), Argo Rollouts (canary), kube-prometheus-stack (Prometheus, Grafana,
#   Alertmanager), and a root "app of apps" that points Argo CD at deploy/ in git.

terraform {
  required_providers {
    helm = {
      source = "hashicorp/helm"
    }
  }
}

variable "repo_url" { type = string }
variable "repo_path" { type = string }
variable "local_anonymous_read" {
  description = "Let anyone who can reach Grafana/Argo CD view them read-only without logging in. Only for the local cluster, which listens on 127.0.0.1. Keep false anywhere reachable from the internet."
  type        = bool
  default     = false
}
variable "node_ports" {
  description = "NodePorts for grafana, argocd and prometheus."
  type        = map(number)
}

resource "helm_release" "argocd" {
  name             = "argocd"
  namespace        = "argocd"
  create_namespace = true
  repository       = "https://argoproj.github.io/argo-helm"
  chart            = "argo-cd"
  version          = "10.20.12"
  wait             = true
  timeout          = 600

  values = [yamlencode({
    configs = {
      params = { "server.insecure" = true } # plain HTTP on localhost; no TLS to manage
      cm = merge({ "timeout.reconciliation" = "60s" },
      var.local_anonymous_read ? { "users.anonymous.enabled" = "true" } : {})
      rbac = var.local_anonymous_read ? { "policy.default" = "role:readonly" } : {}
    }
    server = {
      service = { type = "NodePort", nodePortHttp = var.node_ports["argocd"] }
    }
    dex           = { enabled = false }
    notifications = { enabled = false }
  })]
}

resource "helm_release" "rollouts" {
  name             = "argo-rollouts"
  namespace        = "argo-rollouts"
  create_namespace = true
  repository       = "https://argoproj.github.io/argo-helm"
  chart            = "argo-rollouts"
  version          = "2.44.1"
  wait             = true
}

resource "helm_release" "monitoring" {
  name             = "kube-prometheus-stack"
  namespace        = "monitoring"
  create_namespace = true
  repository       = "https://prometheus-community.github.io/helm-charts"
  chart            = "kube-prometheus-stack"
  version          = "96.9.1"
  wait             = true
  timeout          = 900

  values = [yamlencode({
    # Control-plane components are not scrapeable on kind/k3s; skip them to avoid noise.
    kubeEtcd              = { enabled = false }
    kubeControllerManager = { enabled = false }
    kubeScheduler         = { enabled = false }
    kubeProxy             = { enabled = false }
    prometheus = {
      service = { type = "NodePort", nodePort = var.node_ports["prometheus"] }
      prometheusSpec = {
        retention      = "3d"
        scrapeInterval = "15s"
        # Pick up ServiceMonitors and rules from every namespace, not only Helm-labelled ones.
        serviceMonitorSelectorNilUsesHelmValues = false
        podMonitorSelectorNilUsesHelmValues     = false
        ruleSelectorNilUsesHelmValues           = false
        resources                               = { requests = { cpu = "100m", memory = "400Mi" } }
      }
    }
    grafana = {
      service = { type = "NodePort", nodePort = var.node_ports["grafana"] }
      # Dashboards come from ConfigMaps labelled grafana_dashboard=1 (see deploy/).
      sidecar = { dashboards = { enabled = true, searchNamespace = "ALL" } }
      "grafana.ini" = var.local_anonymous_read ? {
        "auth.anonymous" = { enabled = true, org_role = "Viewer" }
      } : {}
    }
  })]
}

# Root Application: Argo CD watches deploy/argocd/<env> and creates every app it finds there.
resource "helm_release" "root_app" {
  name       = "root-app"
  namespace  = "argocd"
  repository = "https://argoproj.github.io/argo-helm"
  chart      = "argocd-apps"
  version    = "2.0.10"

  values = [yamlencode({
    applications = {
      root = {
        namespace = "argocd"
        project   = "default"
        source = {
          repoURL        = var.repo_url
          targetRevision = "main"
          path           = var.repo_path
        }
        destination = { server = "https://kubernetes.default.svc", namespace = "argocd" }
        syncPolicy  = { automated = { prune = true, selfHeal = true } }
      }
    }
  })]

  depends_on = [helm_release.argocd, helm_release.rollouts, helm_release.monitoring]
}
