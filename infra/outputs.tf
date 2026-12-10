output "api_function_arn" {
  description = "Goes in portl's product_function_arns, so the gateway's user may invoke it."
  value       = aws_lambda_function.fn["api"].arn
}

output "api_url" {
  description = "portl's TOPR_URL."
  value       = aws_lambda_function_url.api.function_url
}

output "webhook_url" {
  description = "Point a Stripe endpoint at <webhook_url>webhook/stripe."
  value       = aws_lambda_function_url.webhook.function_url
}

output "web_origin" {
  description = "portl's TOPR_WEB_ORIGIN."
  value       = "https://${cloudflare_workers_custom_domain.web.hostname}"
}
