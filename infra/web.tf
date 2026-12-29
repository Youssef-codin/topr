# topr-web is static files on Cloudflare Pages. Its own repo uploads them with `wrangler pages deploy`. Pages,
# not a Worker, because a Worker's domain needs the zone's DNS on Cloudflare and Pages needs only a CNAME.
resource "cloudflare_pages_project" "web" {
  account_id        = var.cloudflare_account_id
  name              = var.web_project_name
  production_branch = "main"
}

# Stays pending until the CNAME in the web_cname output exists at the domain's DNS host.
resource "cloudflare_pages_domain" "web" {
  account_id   = var.cloudflare_account_id
  project_name = cloudflare_pages_project.web.name
  name         = var.web_hostname
}
