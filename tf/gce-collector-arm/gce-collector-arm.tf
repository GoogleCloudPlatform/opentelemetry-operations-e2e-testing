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

locals {
  cos_project         = var.cos_project != "" ? var.cos_project : local.cos_image_project
  image_registry_host = can(regex("^[^/]+(\\.|:)[^/]*/", var.image)) ? split("/", var.image)[0] : "us-docker.pkg.dev"
  docker_registry     = var.docker_registry != "" ? var.docker_registry : local.image_registry_host
  docker_registries   = local.is_custom_universe ? [local.docker_registry] : distinct([local.docker_registry, "us-docker.pkg.dev", "us-central1-docker.pkg.dev", "gcr.io"])
  source_image        = var.source_image != "" ? var.source_image : "projects/${local.cos_project}/global/images/family/cos-arm64-stable"
}

resource "google_compute_instance" "default" {
  # The terraform workspace will be given a random name (test run id) which we
  # can use to get unique resource names.
  name                      = "e2etest-${terraform.workspace}"
  machine_type              = var.machine_type
  zone                      = local.zone
  allow_stopping_for_update = true

  boot_disk {
    initialize_params {
      image        = local.source_image
      type         = var.boot_disk_type != "" ? var.boot_disk_type : null
      architecture = "ARM64"
    }
  }

  metadata = {
    google-logging-enabled = "true"
    startup-script = templatefile("${path.module}/startup_script.sh", {
      image           = var.image
      docker_registry = local.docker_registry
      registries      = join(",", local.docker_registries)
      config          = jsonencode(module.otel_config.config)
    })
  }

  network_interface {
    network = "default"

    // TODO: remove this to not allocate external IP. Tried but GCE container
    // doesn't seem to boot without public IP
    access_config {
      // Ephemeral IP
    }
  }

  service_account {
    email  = var.service_account_email != "" ? var.service_account_email : null
    scopes = ["cloud-platform"]
  }
}

module "otel_config" {
  source                     = "../modules/otel-config"
  test_run_id                = terraform.workspace
  project_id                 = var.project_id
  universe_domain            = var.universe_domain
  enable_location_workaround = var.enable_location_workaround
  enable_logs                = var.enable_logs
  enable_metrics             = var.enable_metrics
  enable_traces              = var.enable_traces
}

variable "image" {
  type        = string
  description = "Collector container image to deploy."
}

variable "machine_type" {
  type        = string
  default     = "c4a-standard-1"
  description = "GCE ARM64 machine type for the collector test VM."
}

variable "source_image" {
  type        = string
  default     = ""
  description = "Optional boot disk image override (defaults to projects/<cos_project>/global/images/family/cos-arm64-stable)."
}

variable "boot_disk_type" {
  type        = string
  default     = ""
  description = "Optional GCE boot disk type override (e.g. hyperdisk-balanced for c4a machine types)."
}

variable "cos_project" {
  type        = string
  default     = ""
  description = "Optional Container-Optimized OS image project override (defaults to <project-domain>:cos-cloud in custom universes or cos-cloud in the default universe)."
}

variable "docker_registry" {
  type        = string
  default     = ""
  description = "Optional Docker registry host for startup-script credential configuration (derived from var.image when empty)."
}

variable "service_account_email" {
  type        = string
  default     = ""
  description = "Optional GCE service account email (defaults to the project's default Compute Engine service account)."
}

variable "enable_logs" {
  type        = bool
  default     = true
  description = "Whether to enable the collector logs pipeline."
}

variable "enable_metrics" {
  type        = bool
  default     = true
  description = "Whether to enable the collector metrics pipeline."
}

variable "enable_traces" {
  type        = bool
  default     = true
  description = "Whether to enable the collector traces pipeline."
}

variable "enable_location_workaround" {
  type        = bool
  default     = false
  description = "Opt in to OTTL resource-location rewrites for legacy detectors/gcp builds that misparse u-* custom-universe locations."
}
