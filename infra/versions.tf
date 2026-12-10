terraform {
  required_version = ">= 1.10"

  # Bucket and region come from backend.hcl (see README.md, "Deploying"). The state holds secrets.
  backend "s3" {
    key          = "topr.tfstate"
    use_lockfile = true
  }

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.75"
    }
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 5.30"
    }
  }
}

# Credentials come from the laptop: the AWS CLI and CLOUDFLARE_API_TOKEN.
provider "aws" {
  region = var.aws_region

  default_tags {
    tags = { project = "topr" }
  }
}

provider "cloudflare" {}
