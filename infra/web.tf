# topr-web is an assets-only Worker that its own repo deploys with `wrangler deploy`. Terraform only gives it
# its domain; Cloudflare makes the DNS record and certificate. Apply after the Worker's first deploy.
resource "cloudflare_workers_custom_domain" "web" {
  account_id = var.cloudflare_account_id
  zone_name  = var.cloudflare_zone
  hostname   = var.web_hostname
  service    = var.web_worker_name
}
