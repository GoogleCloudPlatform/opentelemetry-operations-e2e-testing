# Copyright 2021 Google LLC
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#      https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# This file is symlinked from tf/common/main-common.tf into each terraform
# subdirectory. It has common provider setup and variables.

terraform {
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "6.49.3"
    }
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "2.35.1"
    }
  }

  backend "gcs" {
    # Terraform doesn't allow using input variables in backend config. As a
    # workaround, specify bucket when running terraform init with
    # -backend-config="bucket=$PROJECT_ID-e2e-tfstate"

    # bucket  = "${var.project_id}-e2e-tfstate"
    # Keep in sync with tfStatePrefix in e2etesting/setuptf/setuptf.go.
    prefix = "terraform/state"
  }
}

provider "google" {
  project         = var.project_id
  region          = var.region
  zone            = local.zone
  universe_domain = local.universe_domain
}

variable "project_id" {
  type        = string
  description = "GCP project ID (may include a domain prefix such as example-org:my-project)."
}

variable "universe_domain" {
  type        = string
  default     = "googleapis.com"
  description = "Google Cloud universe domain (defaults to googleapis.com)."
}

variable "region" {
  type        = string
  default     = "us-central1"
  description = "GCP region for test resources (e.g. u-us-east1 in a custom universe)."
}

variable "zone" {
  type        = string
  default     = ""
  description = "GCP zone for zonal test resources. Defaults to <region>-a when empty."
}

variable "gke_cluster_name" {
  type        = string
  default     = "e2etest-default"
  description = "Name of the persistent GKE cluster used across GKE tests."
}

variable "gke_cluster_location" {
  type        = string
  default     = ""
  description = "Region or zone of the GKE cluster. Defaults to var.region when empty."
}

locals {
  # Common labels to be assigned to all resources
  common_labels = { "otel-e2e-tests" = true }

  zone               = var.zone != "" ? var.zone : "${var.region}-a"
  universe_domain    = lower(trimspace(var.universe_domain)) != "" ? lower(trimspace(var.universe_domain)) : "googleapis.com"
  is_custom_universe = local.universe_domain != "googleapis.com"
  project_domain     = length(split(":", var.project_id)) > 1 ? split(":", var.project_id)[0] : ""
  cos_image_project  = local.is_custom_universe && local.project_domain != "" ? "${local.project_domain}:cos-cloud" : "cos-cloud"

  # Name and location of persistent GKE cluster used across tests
  gke_cluster_name     = var.gke_cluster_name
  gke_cluster_location = var.gke_cluster_location != "" ? var.gke_cluster_location : var.region
}
