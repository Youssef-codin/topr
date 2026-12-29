variable "aws_region" {
  description = "The Lambdas' region. Must be the one portl's gateway signs for."
  type        = string
}

variable "gateway_principal_arn" {
  description = "The IAM principal portl's gateway signs as (its portl-gateway user). The only one that may call the API."
  type        = string
}

variable "db_url" {
  description = "Postgres connection string for all three functions."
  type        = string
  sensitive   = true
}

variable "stripe_secret_key" {
  description = "For the api function."
  type        = string
  sensitive   = true
}

variable "stripe_webhook_secret" {
  description = "For the webhook function: the signing secret of the Stripe endpoint that points at webhook_url."
  type        = string
  sensitive   = true
}

variable "lambda_zip" {
  description = "Made by `just build-lambda`, relative to this directory."
  type        = string
  default     = "../bin/lambda.zip"
}

variable "log_retention_days" {
  type    = number
  default = 14
}

variable "scheduler_schedule" {
  description = "When due transfers run. topr-web offers only :00 and :30, so these ticks are on time. A cron, because a rate counts from when the rule was made. Each tick keeps a Neon compute awake for 5 minutes (README.md, \"Database compute\")."
  type        = string
  default     = "cron(0/30 * * * ? *)"
}

variable "cloudflare_account_id" {
  type = string
}

variable "web_hostname" {
  description = "topr-web's address. Must be on the gateway's site, since the session cookie is SameSite=Lax."
  type        = string
}

variable "web_project_name" {
  description = "The Cloudflare Pages project, as in topr-web's wrangler.jsonc. Also its <name>.pages.dev, if that is free."
  type        = string
  default     = "topr"
}
