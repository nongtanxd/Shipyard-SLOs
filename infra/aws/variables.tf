variable "region" {
  description = "Singapore is the closest large region to Thailand with cheap ARM spot capacity."
  type        = string
  default     = "ap-southeast-1"
}

variable "instance_type" {
  description = "t4g.medium (2 vCPU ARM, 4 GiB) fits Argo CD + Prometheus + the app. Roughly US$0.01/h as spot."
  type        = string
  default     = "t4g.medium"
}

variable "k3s_channel" {
  description = "k3s release channel (stable = latest well-tested release)."
  type        = string
  default     = "stable"
}

variable "admin_cidr" {
  description = "Your public IP as x.x.x.x/32. tasks.py aws-up fills this in automatically."
  type        = string
  validation {
    condition     = can(cidrhost(var.admin_cidr, 0)) && var.admin_cidr != "0.0.0.0/0"
    error_message = "admin_cidr must be a real CIDR such as 203.0.113.7/32, never 0.0.0.0/0."
  }
}

variable "ssh_public_key" {
  description = "Public key for SSH. tasks.py aws-up creates .secrets/aws_ed25519 if needed."
  type        = string
}

variable "alert_email" {
  description = "Where AWS Budgets sends cost alerts."
  type        = string
}

variable "monthly_budget_usd" {
  description = "Alert threshold. US$5 is about 175 THB, well under the 300 THB cap."
  type        = string
  default     = "5"
}
