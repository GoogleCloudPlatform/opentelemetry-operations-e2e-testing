variable "test_run_id" {
  type        = string
  description = "Unique test run identifier stamped onto emitted telemetry for readback filtering."
}

variable "project_id" {
  type        = string
  default     = ""
  description = "Optional GCP project ID passed explicitly to the googlecloud exporter."
}

variable "universe_domain" {
  type        = string
  default     = "googleapis.com"
  description = "Google Cloud universe domain (defaults to googleapis.com)."
}

variable "disable_gcp_host_type" {
  type        = bool
  default     = false
  description = "When true, sets resourcedetection gcp.resource_attributes.host.type.enabled=false to suppress default-universe Compute API calls on custom-universe GKE clusters."
}

variable "cluster_location" {
  type        = string
  default     = ""
  description = "Optional GKE cluster location fallback for custom-universe OTTL remediation on zonal GKE clusters where older detectors/gcp drops 3-hyphen u-* locations."
}

variable "enable_logs" {
  type        = bool
  default     = true
  description = "Whether to enable the logs pipeline and internal log self-telemetry."
}

variable "enable_metrics" {
  type        = bool
  default     = true
  description = "Whether to enable the metrics pipeline and internal OTLP metric self-telemetry."
}

variable "enable_traces" {
  type        = bool
  default     = null
  description = "Whether to enable the traces pipeline and internal trace self-telemetry. Defaults to true on googleapis.com and false in custom universes."
}

variable "exporter_timeout" {
  type        = string
  default     = ""
  description = "Optional googlecloud exporter timeout override (defaults to 30s in custom universes, exporter default on googleapis.com)."
}

variable "health_check_endpoint" {
  type        = string
  default     = ""
  description = "Optional bind address for the health_check extension (e.g. 0.0.0.0:13133 for GKE liveness probes)."
}

locals {
  universe_domain    = lower(trimspace(var.universe_domain)) != "" ? lower(trimspace(var.universe_domain)) : "googleapis.com"
  is_custom_universe = local.universe_domain != "googleapis.com"
  enable_traces      = var.enable_traces != null ? var.enable_traces : !local.is_custom_universe
  exporter_timeout   = var.exporter_timeout != "" ? var.exporter_timeout : (local.is_custom_universe ? "30s" : "")

  # OTTL resource remediation for custom-universe u-* location parsing bugs in older detectors/gcp builds:
  # 1. Zonal GKE fallback when a 3-hyphen u-* cluster-location is dropped by detectors/gcp.
  # 2. Populate underscore gcp.project_id from cloud.account.id.
  # 3. Reconstruct cloud.region from cloud.availability_zone when u-* was truncated to u-<geo> (e.g. "u-us").
  # 4. Strip trailing zone suffix from 3-hyphen u-* values in cloud.region (e.g. u-us-east1-b -> u-us-east1).
  # 5. Delete misclassified 2-hyphen regional u-* values from cloud.availability_zone on GKE.
  custom_universe_resource_statements = concat(
    var.cluster_location != "" ? [
      "set(resource.attributes[\"cloud.availability_zone\"], ${format("%q", var.cluster_location)}) where resource.attributes[\"cloud.availability_zone\"] == nil and resource.attributes[\"cloud.region\"] == nil",
    ] : [],
    [
      "set(resource.attributes[\"gcp.project_id\"], resource.attributes[\"cloud.account.id\"]) where resource.attributes[\"gcp.project_id\"] == nil and resource.attributes[\"cloud.account.id\"] != nil",
      "set(resource.attributes[\"cloud.region\"], resource.attributes[\"cloud.availability_zone\"]) where resource.attributes[\"cloud.availability_zone\"] != nil and IsMatch(resource.attributes[\"cloud.availability_zone\"], \"^u-[^-]+-[^-]+\") and (resource.attributes[\"cloud.region\"] == nil or IsMatch(resource.attributes[\"cloud.region\"], \"^u-[^-]+$\"))",
      "replace_pattern(resource.attributes[\"cloud.region\"], \"^(u-[^-]+-[^-]+)-[^-]+$\", \"$$1\") where resource.attributes[\"cloud.region\"] != nil",
      "delete_key(resource.attributes, \"cloud.availability_zone\") where resource.attributes[\"cloud.platform\"] == \"gcp_kubernetes_engine\" and resource.attributes[\"cloud.availability_zone\"] != nil and IsMatch(resource.attributes[\"cloud.availability_zone\"], \"^u-[^-]+-[^-]+$\")",
    ]
  )

  otlp_metric_reader_enabled = var.enable_metrics ? [true] : []

  metric_readers = concat(
    [for _ in local.otlp_metric_reader_enabled : {
      periodic = {
        interval = 10000
        exporter = {
          otlp = {
            protocol = "grpc"
            endpoint = "http://localhost:14317"
          }
        }
      }
    }],
    [
      {
        pull = {
          exporter = {
            prometheus = {
              host = "0.0.0.0"
              port = 8888
            }
          }
        }
      }
    ]
  )

  resourcedetection_processor = merge(
    {
      detectors = ["gcp"]
    },
    var.disable_gcp_host_type ? {
      gcp = {
        resource_attributes = {
          "host.type" = {
            enabled = false
          }
        }
      }
    } : {}
  )

  transform_processor = merge(
    {
      error_mode = "ignore"
    },
    var.enable_metrics ? {
      metric_statements = concat(
        local.is_custom_universe ? [
          {
            context    = "resource"
            statements = local.custom_universe_resource_statements
          }
        ] : [],
        [
          {
            context = "datapoint"
            statements = [
              "set(attributes[\"otelcol_google_e2e\"], ${format("%q", var.test_run_id)})"
            ]
          }
        ]
      )
    } : {},
    var.enable_logs ? {
      log_statements = concat(
        local.is_custom_universe ? [
          {
            context    = "resource"
            statements = local.custom_universe_resource_statements
          }
        ] : [],
        [
          {
            context = "log"
            statements = [
              "set(attributes[\"otelcol_google_e2e\"], ${format("%q", var.test_run_id)})"
            ]
          }
        ]
      )
    } : {},
    local.enable_traces ? {
      trace_statements = concat(
        local.is_custom_universe ? [
          {
            context    = "resource"
            statements = local.custom_universe_resource_statements
          }
        ] : [],
        [
          {
            context = "spanevent"
            statements = [
              "set(resource.attributes[\"otelcol_google_e2e\"], ${format("%q", var.test_run_id)})"
            ]
          }
        ]
      )
    } : {}
  )

  googlecloud_exporter = merge(
    var.project_id != "" ? { project = var.project_id } : {},
    local.exporter_timeout != "" ? { timeout = local.exporter_timeout } : {},
    {
      log = merge(
        {
          default_log_name = "google-otelcol/smoke-test"
        },
        local.is_custom_universe ? { universe_domain = local.universe_domain } : {}
      )
    },
    local.is_custom_universe && var.enable_metrics ? {
      metric = {
        universe_domain = local.universe_domain
      }
    } : {},
    local.is_custom_universe && local.enable_traces ? {
      trace = {
        universe_domain = local.universe_domain
      }
    } : {}
  )

  pipelines = merge(
    var.enable_metrics ? {
      metrics = {
        receivers  = ["otlp/internal"]
        processors = ["resourcedetection", "transform"]
        exporters  = ["googlecloud"]
      }
    } : {},
    local.enable_traces ? {
      traces = {
        receivers  = ["otlp/internal"]
        processors = ["resourcedetection", "transform"]
        exporters  = ["googlecloud"]
      }
    } : {},
    var.enable_logs ? {
      logs = {
        receivers  = ["otlp/internal"]
        processors = ["resourcedetection", "transform"]
        exporters  = ["googlecloud"]
      }
    } : {}
  )

  telemetry = merge(
    var.enable_logs ? {
      logs = {
        processors = [
          {
            batch = {
              exporter = {
                otlp = {
                  protocol = "http/protobuf"
                  endpoint = "http://localhost:14318"
                }
              }
            }
          }
        ]
      }
    } : {},
    {
      metrics = {
        readers = local.metric_readers
      }
    },
    local.enable_traces ? {
      traces = {
        processors = [
          {
            batch = {
              exporter = {
                otlp = {
                  protocol = "grpc"
                  endpoint = "http://localhost:14317"
                }
              }
            }
          }
        ]
      }
    } : {}
  )
}

output "config" {
  value = {
    receivers = {
      "otlp/internal" = {
        protocols = {
          grpc = {
            endpoint = "localhost:14317"
          }
          http = {
            endpoint = "localhost:14318"
          }
        }
      }
    }
    processors = {
      resourcedetection = local.resourcedetection_processor
      transform         = local.transform_processor
    }
    exporters = {
      googlecloud = local.googlecloud_exporter
    }
    extensions = {
      "health_check" = var.health_check_endpoint != "" ? {
        endpoint = var.health_check_endpoint
      } : {}
    }
    service = {
      extensions = ["health_check"]
      pipelines  = local.pipelines
      telemetry  = local.telemetry
    }
  }
}
