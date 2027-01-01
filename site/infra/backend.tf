terraform {
  backend "s3" {
    bucket       = "example-terraform-state"
    key          = "terraform/website.tfstate"
    region       = "eu-west-1"
    profile      = "default"
    use_lockfile = true
  }
}
