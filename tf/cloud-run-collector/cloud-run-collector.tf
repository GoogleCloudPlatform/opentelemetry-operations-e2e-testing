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

resource "google_cloud_run_service" "default" {
  name     = "e2etest-${terraform.workspace}"
  location = var.region

  timeouts {
    create = "6m"
  }

  metadata {
    annotations = {
      "run.googleapis.com/ingress" = "internal-and-cloud-load-balancing"
    }
  }

  template {
    metadata {
      annotations = {
        "autoscaling.knative.dev/maxScale" = "1"
      }
    }

    spec {
      containers {
        image = var.image
        args  = ["--config=env:OTEL_CONFIG"]

        ports {
          container_port = 8888
        }

        env {
          name  = "PROJECT_ID"
          value = var.project_id
        }
        env {
          name  = "OTEL_CONFIG"
          value = jsonencode(module.otel_config.config)
        }
      }
    }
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
