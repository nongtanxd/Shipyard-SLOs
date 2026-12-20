variable "cluster_name" {
  type    = string
  default = "shipyard"
}

variable "repo_url" {
  description = "Git repo Argo CD deploys from (the GitOps source of truth)."
  type        = string
  default     = "https://github.com/nongtanxd/Shipyard-SLOs.git"
}

variable "repo_path" {
  description = "Folder in the repo holding the Argo CD Applications (app of apps)."
  type        = string
  default     = "deploy/argocd/local"
}
