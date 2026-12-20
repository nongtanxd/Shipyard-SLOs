# Step 2 of the AWS setup: install the platform add-ons onto the k3s node created by
# ../ (step 1). It is a separate root because Helm needs the cluster's kubeconfig, which
# only exists after the server boots. tasks.py aws-up runs both steps in order.

terraform {
  required_version = ">= 1.6"
  required_providers {
    helm = {
      source  = "hashicorp/helm"
      version = "~> 3.0"
    }
  }
}

variable "kubeconfig" {
  description = "Path to the kubeconfig fetched from the k3s node."
  type        = string
}

provider "helm" {
  kubernetes = {
    config_path = var.kubeconfig
  }
}

module "platform" {
  source               = "../../modules/platform"
  repo_url             = "https://github.com/nongtanxd/Shipyard-SLOs.git"
  repo_path            = "deploy/argocd/local" # same apps as the laptop cluster
  local_anonymous_read = false                 # reachable over the internet: keep logins on
  node_ports           = { argocd = 30081, prometheus = 30090, grafana = 30300 }
}
