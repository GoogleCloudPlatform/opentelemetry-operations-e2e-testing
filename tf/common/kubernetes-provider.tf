# Copyright 2026 Google LLC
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

variable "enable_kubernetes_provider" {
  type        = bool
  default     = true
  description = "Whether to look up the GKE cluster and configure the Kubernetes provider. Set to false when destroying non-Kubernetes workspaces in projects without a GKE cluster."
}

data "google_container_cluster" "default" {
  count    = var.enable_kubernetes_provider ? 1 : 0
  name     = local.gke_cluster_name
  location = local.gke_cluster_location
}

data "google_client_config" "default" {
  count = var.enable_kubernetes_provider ? 1 : 0
}

provider "kubernetes" {
  host                   = var.enable_kubernetes_provider ? "https://${data.google_container_cluster.default[0].endpoint}" : null
  cluster_ca_certificate = var.enable_kubernetes_provider ? base64decode(data.google_container_cluster.default[0].master_auth[0].cluster_ca_certificate) : null
  token                  = var.enable_kubernetes_provider ? data.google_client_config.default[0].access_token : null
}
