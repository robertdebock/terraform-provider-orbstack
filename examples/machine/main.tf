terraform {
  required_providers {
    orbstack = {
      source  = "robertdebock/orbstack"
      version = ">= 4.0.0"
    }
  }
}

provider "orbstack" {}

resource "orbstack_machine" "example" {
  name            = "example-vm"
  image           = "ubuntu"
  default_machine = true
}

resource "orbstack_machine" "amd64" {
  name  = "ubuntu-amd64-vm"
  arch  = "amd64"
  image = "ubuntu:noble"
}

resource "orbstack_machine" "ubuntu_tagged" {
  name  = "ubuntu-noble-vm"
  image = "ubuntu:noble"
}

resource "orbstack_machine" "username_arch" {
  name     = "demo-with-username"
  image    = "ubuntu:noble"
  username = "demo"
  arch     = "arm64"
}
