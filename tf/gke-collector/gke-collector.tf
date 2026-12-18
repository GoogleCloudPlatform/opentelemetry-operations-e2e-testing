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


resource "kubernetes_pod" "collector" {
  metadata {
    name      = "collector-${terraform.workspace}"
    namespace = var.k8s_namespace != "" ? var.k8s_namespace : null
  }

  spec {
    service_account_name = var.k8s_service_account_name != "" ? var.k8s_service_account_name : null

    container {
      image = var.image
      name  = "collector"
      args  = ["--config=env:OTEL_CONFIG"]

      liveness_probe {
        http_get {
          port = "13133"
          path = "/"
        }
      }

      env {
        name  = "PROJECT_ID"
        value = var.project_id
      }
      env {
        name  = "OTEL_CONFIG"
        value = jsonencode(module.otel_config.config)
      }
      env {
        name = "POD_NAME"
        value_from {
          field_ref {
            field_path = "metadata.name"
          }
        }
      }
      env {
        name = "NAMESPACE_NAME"
        value_from {
          field_ref {
            field_path = "metadata.namespace"
          }
        }
      }
      env {
        name  = "CONTAINER_NAME"
        value = "collector"
      }
      env {
        name  = "OTEL_RESOURCE_ATTRIBUTES"
        value = "k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(NAMESPACE_NAME),k8s.container.name=$(CONTAINER_NAME)"
      }
    }
  }
}

module "otel_config" {
  source                     = "../modules/otel-config"
  test_run_id                = terraform.workspace
  project_id                 = var.project_id
  universe_domain            = var.universe_domain
  disable_gcp_host_type      = local.is_custom_universe
  enable_location_workaround = var.enable_location_workaround
  cluster_location           = var.enable_location_workaround ? local.gke_cluster_location : ""
  health_check_endpoint      = "0.0.0.0:13133"
  enable_logs                = var.enable_logs
  enable_metrics             = var.enable_metrics
  enable_traces              = var.enable_traces
}

variable "image" {
  type        = string
  description = "Collector container image to deploy."
}

variable "k8s_service_account_name" {
  type        = string
  default     = ""
  description = "Optional Kubernetes ServiceAccount name (e.g. Workload Identity bound KSA on GKE Autopilot)."
}

variable "k8s_namespace" {
  type        = string
  default     = ""
  description = "Optional Kubernetes namespace for the collector Pod (defaults to the cluster default namespace)."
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
