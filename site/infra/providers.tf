provider "aws" {
  region  = "eu-west-1"
  profile = "default"

  default_tags {
    tags = {
      project = "cloudminati-website"
    }
  }
}

provider "aws" {
  alias   = "us_east_1"
  region  = "us-east-1"
  profile = "default"
}
