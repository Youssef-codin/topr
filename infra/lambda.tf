# One binary, three functions, chosen by TOPR_ROLE (cmd/main.go).

locals {
  functions = {
    api = {
      timeout = 10
      env     = { STRIPE_SECRET_KEY = var.stripe_secret_key }
    }
    webhook = {
      timeout = 10
      env     = { STRIPE_WEBHOOK_SECRET = var.stripe_webhook_secret }
    }
    scheduler = {
      # Under the shortest tick, a minute, so a slow run rarely overlaps the next. Overlap is safe:
      # due transfers are claimed in the database.
      timeout = 50
      env     = {}
    }
  }
}

data "aws_iam_policy_document" "lambda_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

# One role each, so a function's grants never widen another's.
resource "aws_iam_role" "fn" {
  for_each           = local.functions
  name               = "topr-${each.key}"
  assume_role_policy = data.aws_iam_policy_document.lambda_assume.json
}

resource "aws_iam_role_policy_attachment" "fn_logs" {
  for_each   = local.functions
  role       = aws_iam_role.fn[each.key].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

# Made here rather than by Lambda, so they get a retention period and go with a destroy.
resource "aws_cloudwatch_log_group" "fn" {
  for_each          = local.functions
  name              = "/aws/lambda/topr-${each.key}"
  retention_in_days = var.log_retention_days
}

resource "aws_lambda_function" "fn" {
  for_each         = local.functions
  function_name    = "topr-${each.key}"
  role             = aws_iam_role.fn[each.key].arn
  filename         = "${path.module}/${var.lambda_zip}"
  source_code_hash = filebase64sha256("${path.module}/${var.lambda_zip}")
  handler          = "bootstrap"
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  memory_size      = 256
  timeout          = each.value.timeout

  environment {
    # The secrets are in this state as well as on the function.
    variables = merge({ TOPR_ROLE = each.key, DB_URL = var.db_url }, each.value.env)
  }

  depends_on = [aws_cloudwatch_log_group.fn, aws_iam_role_policy_attachment.fn_logs]
}

# ── api: only the gateway may call it ─────────────────────────────────────────
# It believes any X-User-Id, so whoever can invoke it can act as any user. Never NONE.

resource "aws_lambda_function_url" "api" {
  function_name      = aws_lambda_function.fn["api"].function_name
  authorization_type = "AWS_IAM"
}

resource "aws_lambda_permission" "api_gateway_url" {
  statement_id           = "portl-gateway-url"
  function_name          = aws_lambda_function.fn["api"].function_name
  action                 = "lambda:InvokeFunctionUrl"
  principal              = var.gateway_principal_arn
  function_url_auth_type = "AWS_IAM"
}

resource "aws_lambda_permission" "api_gateway_invoke" {
  statement_id             = "portl-gateway-invoke"
  function_name            = aws_lambda_function.fn["api"].function_name
  action                   = "lambda:InvokeFunction"
  principal                = var.gateway_principal_arn
  invoked_via_function_url = true
}

# ── webhook: public; Stripe's signature on each event is the check ────────────

resource "aws_lambda_function_url" "webhook" {
  function_name      = aws_lambda_function.fn["webhook"].function_name
  authorization_type = "NONE"
}

resource "aws_lambda_permission" "webhook_public_url" {
  statement_id           = "webhook-public-url"
  function_name          = aws_lambda_function.fn["webhook"].function_name
  action                 = "lambda:InvokeFunctionUrl"
  principal              = "*"
  function_url_auth_type = "NONE"
}

resource "aws_lambda_permission" "webhook_public_invoke" {
  statement_id             = "webhook-public-invoke"
  function_name            = aws_lambda_function.fn["webhook"].function_name
  action                   = "lambda:InvokeFunction"
  principal                = "*"
  invoked_via_function_url = true
}

# ── scheduler: a regular tick, no URL ────────────────────────────────────────

resource "aws_cloudwatch_event_rule" "tick" {
  name                = "topr-scheduler-tick"
  schedule_expression = var.scheduler_schedule
}

resource "aws_cloudwatch_event_target" "tick" {
  rule = aws_cloudwatch_event_rule.tick.name
  arn  = aws_lambda_function.fn["scheduler"].arn

  # The next tick does the same work, so a missed one is not worth retrying.
  retry_policy {
    maximum_retry_attempts       = 0
    maximum_event_age_in_seconds = 60
  }
}

resource "aws_lambda_permission" "tick" {
  statement_id  = "eventbridge-tick"
  function_name = aws_lambda_function.fn["scheduler"].function_name
  action        = "lambda:InvokeFunction"
  principal     = "events.amazonaws.com"
  source_arn    = aws_cloudwatch_event_rule.tick.arn
}

resource "aws_lambda_function_event_invoke_config" "scheduler" {
  function_name                = aws_lambda_function.fn["scheduler"].function_name
  maximum_retry_attempts       = 0
  maximum_event_age_in_seconds = 60
}
