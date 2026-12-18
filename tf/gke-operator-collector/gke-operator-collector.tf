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


resource "kubernetes_namespace_v1" "namespace" {
  count = var.k8s_namespace == "" ? 1 : 0
  metadata {
    name = "operator-${terraform.workspace}"
  }
}

resource "kubernetes_manifest" "collector" {
  manifest = {
    apiVersion = "opentelemetry.io/v1beta1"
    kind       = "OpenTelemetryCollector"

    metadata = {
      name      = var.k8s_namespace != "" ? "collector-${terraform.workspace}" : "collector"
      namespace = var.k8s_namespace != "" ? var.k8s_namespace : kubernetes_namespace_v1.namespace[0].metadata[0].name
    }

    spec = merge(
      {
        image           = var.image
        config          = module.otel_config.config
        mode            = "deployment"
        configVersions  = 3
        ipFamilyPolicy  = "SingleStack"
        managementState = "managed"
        upgradeStrategy = "automatic"
        env = [
          {
            name = "POD_NAME"
            valueFrom = {
              fieldRef = {
                fieldPath = "metadata.name"
              }
            }
          },
          {
            name = "NAMESPACE_NAME"
            valueFrom = {
              fieldRef = {
                fieldPath = "metadata.namespace"
              }
            }
          },
          {
            name  = "CONTAINER_NAME"
            value = "collector"
          },
          {
            name  = "OTEL_RESOURCE_ATTRIBUTES"
            value = "k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(NAMESPACE_NAME),k8s.container.name=$(CONTAINER_NAME)"
          },
        ]
      },
      var.k8s_service_account_name != "" ? {
        serviceAccount = var.k8s_service_account_name
      } : {}
    )
  }
  computed_fields = [
    "metadata.annotations",
    "metadata.labels",
    "metadata.finalizers",
    "spec.targetAllocator",
  ]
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
  description = "Optional Kubernetes ServiceAccount name for the OpenTelemetryCollector workload."
}

variable "k8s_namespace" {
  type        = string
  default     = ""
  description = "Optional existing Kubernetes namespace for the OpenTelemetryCollector CR (creates operator-<workspace> when empty)."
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
