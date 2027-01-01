output "bucket" {
  description = "S3 bucket with the built site."
  value       = aws_s3_bucket.site.bucket
}

output "distribution_id" {
  description = "CloudFront distribution, for invalidations."
  value       = aws_cloudfront_distribution.site.id
}

output "url" {
  description = "Website URL."
  value       = "https://${var.domain}"
}
