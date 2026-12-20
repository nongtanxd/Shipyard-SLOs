# Local platform: a kind cluster plus the platform add-ons, all from code.
#   terraform -chdir=infra/local init && terraform -chdir=infra/local apply
# After apply, Argo CD takes over: it reads deploy/ from the git repo and deploys the apps.

terraform {
  required_version = ">= 1.6"
  required_providers {
    kind = {
      source  = "tehcyx/kind"
      version = "~> 0.9"
    }
    helm = {
      source  = "hashicorp/helm"
      version = "~> 3.0"
    }
  }
}

resource "kind_cluster" "this" {
  name           = var.cluster_name
  wait_for_ready = true

  kind_config {
    kind        = "Cluster"
    api_version = "kind.x-k8s.io/v1alpha4"

    node {
      role = "control-plane"
      # NodePorts reachable from the laptop: hub, Grafana, Argo CD, Prometheus.
      dynamic "extra_port_mappings" {
        for_each = local.ports
        content {
          container_port = extra_port_mappings.value.node_port
          host_port      = extra_port_mappings.value.host_port
          listen_address = "127.0.0.1"
        }
      }
    }
  }
}

locals {
  ports = {
    hub        = { node_port = 30080, host_port = 8080 }
    grafana    = { node_port = 30300, host_port = 3000 }
    argocd     = { node_port = 30081, host_port = 8081 }
    prometheus = { node_port = 30090, host_port = 9090 }
  }
}

provider "helm" {
  kubernetes = {
    host                   = kind_cluster.this.endpoint
    client_certificate     = kind_cluster.this.client_certificate
    client_key             = kind_cluster.this.client_key
    cluster_ca_certificate = kind_cluster.this.cluster_ca_certificate
  }
}

module "platform" {
  source     = "../modules/platform"
  repo_url   = var.repo_url
  repo_path  = var.repo_path
  node_ports = { for k, v in local.ports : k => v.node_port }
  # Read-only viewing without login. Safe here: every port is bound to 127.0.0.1.
  local_anonymous_read = true
  depends_on           = [kind_cluster.this]
}

output "kubeconfig_context" {
  value = "kind-${var.cluster_name}"
}

output "urls" {
  value = {
    firmware_hub = "http://localhost:8080"
    grafana      = "http://localhost:3000 (admin / see: python tasks.py passwords)"
    argocd       = "http://localhost:8081 (admin / see: python tasks.py passwords)"
    prometheus   = "http://localhost:9090"
  }
}
