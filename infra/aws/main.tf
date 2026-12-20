# AWS option: the same platform on ONE small spot server running k3s.
#
# Cost design (target: well under 300 THB / ~US$8 a month):
#   - No EKS (its control plane alone is ~US$73/month) and no NAT gateway (~US$32/month).
#   - One ARM spot instance, created only for a demo and destroyed afterwards
#     (python tasks.py aws-up / aws-down). A few demo hours cost a few baht.
#   - An AWS Budget emails you at 80% of US$5 actual or 100% forecast spend.
# Access: SSH, k3s API and the NodePorts are open ONLY to your own IP (admin_cidr).

terraform {
  required_version = ">= 1.6"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

provider "aws" {
  region = var.region
  default_tags {
    tags = { Project = "shipyard", ManagedBy = "terraform" }
  }
}

data "aws_availability_zones" "available" {
  state = "available"
}

# Ubuntu 24.04 LTS for ARM (Graviton), resolved from Canonical's public SSM parameter.
data "aws_ssm_parameter" "ubuntu_arm64" {
  name = "/aws/service/canonical/ubuntu/server/24.04/stable/current/arm64/hvm/ebs-gp3/ami-id"
}

# ---- Network: one public subnet, no NAT (all of it is free) -----------------------------
resource "aws_vpc" "this" {
  cidr_block           = "10.42.0.0/16"
  enable_dns_hostnames = true
  tags                 = { Name = "shipyard" }
}

resource "aws_internet_gateway" "this" {
  vpc_id = aws_vpc.this.id
}

resource "aws_subnet" "public" {
  vpc_id                  = aws_vpc.this.id
  cidr_block              = "10.42.1.0/24"
  availability_zone       = data.aws_availability_zones.available.names[0]
  map_public_ip_on_launch = true
  tags                    = { Name = "shipyard-public" }
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.this.id
  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.this.id
  }
}

resource "aws_route_table_association" "public" {
  subnet_id      = aws_subnet.public.id
  route_table_id = aws_route_table.public.id
}

resource "aws_security_group" "node" {
  name        = "shipyard-node"
  description = "k3s node: SSH, Kubernetes API and NodePorts from the admin IP only"
  vpc_id      = aws_vpc.this.id

  dynamic "ingress" {
    for_each = {
      ssh        = 22
      k8s_api    = 6443
      hub        = 30080
      argocd     = 30081
      prometheus = 30090
      grafana    = 30300
    }
    content {
      description = ingress.key
      from_port   = ingress.value
      to_port     = ingress.value
      protocol    = "tcp"
      cidr_blocks = [var.admin_cidr]
    }
  }

  egress {
    description = "all outbound (image pulls, GitHub)"
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

# ---- The node ----------------------------------------------------------------------------
resource "aws_key_pair" "admin" {
  key_name   = "shipyard-admin"
  public_key = var.ssh_public_key
}

resource "aws_instance" "node" {
  ami                    = data.aws_ssm_parameter.ubuntu_arm64.value
  instance_type          = var.instance_type
  subnet_id              = aws_subnet.public.id
  vpc_security_group_ids = [aws_security_group.node.id]
  key_name               = aws_key_pair.admin.key_name

  # Spot = spare AWS capacity at roughly 60-70% off. AWS may reclaim it; fine for demos.
  instance_market_options {
    market_type = "spot"
    spot_options {
      spot_instance_type             = "one-time"
      instance_interruption_behavior = "terminate"
    }
  }

  root_block_device {
    volume_type           = "gp3"
    volume_size           = 20
    delete_on_termination = true
    encrypted             = true
  }

  metadata_options {
    http_tokens = "required" # IMDSv2 only
  }

  # k3s with its public IP in the API certificate, so kubectl works from your laptop.
  user_data = <<-EOT
    #!/bin/bash
    set -eux
    TOKEN=$(curl -sX PUT http://169.254.169.254/latest/api/token -H "X-aws-ec2-metadata-token-ttl-seconds: 300")
    PUBLIC_IP=$(curl -s -H "X-aws-ec2-metadata-token: $TOKEN" http://169.254.169.254/latest/meta-data/public-ipv4)
    fallocate -l 2G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
    curl -sfL https://get.k3s.io | INSTALL_K3S_CHANNEL="${var.k3s_channel}" sh -s - server \
      --tls-san "$PUBLIC_IP" --disable traefik --write-kubeconfig-mode 0644
  EOT

  tags = { Name = "shipyard-k3s" }
}

# ---- Cost guard --------------------------------------------------------------------------
resource "aws_budgets_budget" "monthly" {
  name         = "shipyard-monthly"
  budget_type  = "COST"
  limit_amount = var.monthly_budget_usd
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 80
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = [var.alert_email]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = [var.alert_email]
  }
}

output "public_ip" {
  value = aws_instance.node.public_ip
}

output "ssh" {
  value = "ssh -i .secrets/aws_ed25519 ubuntu@${aws_instance.node.public_ip}"
}
