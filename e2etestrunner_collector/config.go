// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package e2etestrunner_collector

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cloud.google.com/go/logging"
	monitoringpb "cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting/setuptf"
	"google.golang.org/api/option"
	monitoredrespb "google.golang.org/genproto/googleapis/api/monitoredres"
)

const (
	defaultRepresentativeMetric = "workload.googleapis.com/otelcol_exporter_sent_metric_points"
	queryMaxAttempts            = 3
	defaultQueryRetryDelay      = 10 * time.Second
)

type collectorTarget string

const (
	targetGCE         collectorTarget = "gce"
	targetGCEArm      collectorTarget = "gce-arm"
	targetGKE         collectorTarget = "gke"
	targetGKEOperator collectorTarget = "gke-operator"
	targetCloudRun    collectorTarget = "cloud-run"
)

var (
	truncatedUniverseLocationRe = regexp.MustCompile(`^u-[^-]+$`)
	universeRegionOrZoneRe      = regexp.MustCompile(`^u-[^-]+-[^-]+(-[^-]+)?$`)
	universeZoneRe              = regexp.MustCompile(`^u-[^-]+-[^-]+-[^-]+$`)
)

// collectorClientOptions returns Google API client options configured for the
// target universe domain.
func collectorClientOptions(universeDomain string) []option.ClientOption {
	ud := strings.ToLower(strings.TrimSpace(universeDomain))
	if ud == "" {
		ud = e2etesting.DefaultUniverseDomain
	}
	return []option.ClientOption{
		option.WithUniverseDomain(ud),
	}
}

func collectorTfOptions(args *e2etesting.Args) setuptf.Options {
	return args.TfOptions()
}

func effectiveRepresentativeMetric(args *e2etesting.Args) string {
	if args != nil {
		if m := strings.TrimSpace(args.RepresentativeMetric); m != "" {
			return m
		}
	}
	return defaultRepresentativeMetric
}

// buildCollectorTfVars constructs the OpenTofu input variables for a collector
// deployment target, including universe, region/zone, and signal-gating flags.
func buildCollectorTfVars(args *e2etesting.Args, image string, target collectorTarget) (map[string]string, error) {
	logsMode, err := args.EffectiveLogsMode()
	if err != nil {
		return nil, err
	}
	metricsMode, err := args.EffectiveMetricsMode()
	if err != nil {
		return nil, err
	}
	tracesMode, err := args.EffectiveTracesMode()
	if err != nil {
		return nil, err
	}

	vars := args.CommonTfVars()
	vars["image"] = image
	vars["enable_logs"] = strconv.FormatBool(logsMode != e2etesting.SignalModeSkip)
	vars["enable_metrics"] = strconv.FormatBool(metricsMode != e2etesting.SignalModeSkip)
	vars["enable_traces"] = strconv.FormatBool(tracesMode != e2etesting.SignalModeSkip)
	if args.EnableLocationWorkaround {
		vars["enable_location_workaround"] = "true"
	}

	switch target {
	case targetGCE, targetGCEArm:
		if mt := strings.TrimSpace(args.GceMachineType); mt != "" {
			vars["machine_type"] = mt
		}
		if img := strings.TrimSpace(args.SourceImage); img != "" {
			vars["source_image"] = img
		}
		if dt := strings.TrimSpace(args.BootDiskType); dt != "" {
			vars["boot_disk_type"] = dt
		}
		if sa := strings.TrimSpace(args.GceServiceAccount); sa != "" {
			vars["service_account_email"] = sa
		}
		if reg := strings.TrimSpace(args.DockerRegistry); reg != "" {
			vars["docker_registry"] = reg
		}
	case targetGKE, targetGKEOperator:
		if sa := strings.TrimSpace(args.K8sServiceAccount); sa != "" {
			vars["k8s_service_account_name"] = sa
		}
		if ns := strings.TrimSpace(args.K8sNamespace); ns != "" {
			vars["k8s_namespace"] = ns
		}
	case targetCloudRun:
		// Uses common vars + signal flags + image only.
	}

	return vars, nil
}

// validateCustomUniverseResourceLocation verifies that a MonitoredResource
// emitted in a custom universe carries an intact zone/location (not missing,
// "global", or truncated to "u-<geo>" by legacy detectors/gcp parsing).
func validateCustomUniverseResourceLocation(expectedResourceType string, res *monitoredrespb.MonitoredResource) error {
	if res == nil {
		return fmt.Errorf("telemetry entry is missing MonitoredResource (expected resource.type=%q)", expectedResourceType)
	}
	switch expectedResourceType {
	case "gce_instance":
		zone := strings.TrimSpace(res.Labels["zone"])
		if zone == "" || zone == "global" {
			return fmt.Errorf("gce_instance resource has invalid custom-universe zone %q", zone)
		}
		if strings.HasPrefix(zone, "u-") && (truncatedUniverseLocationRe.MatchString(zone) || !universeZoneRe.MatchString(zone)) {
			return fmt.Errorf("gce_instance resource has malformed/truncated custom-universe zone %q (expected u-<geo>-<region>-<zone>)", zone)
		}
	case "k8s_container":
		loc := strings.TrimSpace(res.Labels["location"])
		if loc == "" || loc == "global" {
			return fmt.Errorf("k8s_container resource has invalid custom-universe location %q", loc)
		}
		if strings.HasPrefix(loc, "u-") && (truncatedUniverseLocationRe.MatchString(loc) || !universeRegionOrZoneRe.MatchString(loc)) {
			return fmt.Errorf("k8s_container resource has malformed/truncated custom-universe location %q (expected u-<geo>-<region>[-<zone>])", loc)
		}
	default:
		if loc := strings.TrimSpace(res.Labels["location"]); loc != "" && truncatedUniverseLocationRe.MatchString(loc) {
			return fmt.Errorf("%s resource has truncated custom-universe location %q", expectedResourceType, loc)
		}
	}
	return nil
}

// buildMetricsFilter builds a Cloud Monitoring ListTimeSeries filter with
// properly quoted values (including hyphenated test run IDs such as Cloud Build
// UUIDs) and a single exact metric.type predicate.
func buildMetricsFilter(metricType, resType, lblName, testRunID string) string {
	filters := []string{
		fmt.Sprintf("metric.type = %q", metricType),
		fmt.Sprintf("resource.type = %q", resType),
		fmt.Sprintf("metric.labels.%s = %q", lblName, testRunID),
	}
	return strings.Join(filters, " AND ")
}

// buildLoggingFilter builds a Cloud Logging ListLogEntries filter targeting
// resource.type and the test run label without filtering on logName (avoiding
// domain-scoped colon-containing logName escaping issues).
func buildLoggingFilter(resType, lblName, testRunID string, since time.Time) string {
	return fmt.Sprintf(
		"resource.type=%q AND labels.%s=%q AND timestamp > %q",
		resType,
		lblName,
		testRunID,
		since.Format(time.RFC3339),
	)
}

type signalReporter interface {
	Helper()
	Fatalf(format string, args ...any)
	Skipf(format string, args ...any)
}

func handleSignalFailure(r signalReporter, mode e2etesting.SignalMode, format string, msgArgs ...any) {
	r.Helper()
	if mode == e2etesting.SignalModeWarn {
		r.Skipf("Non-fatal in warn mode: "+format, msgArgs...)
		return
	}
	r.Fatalf(format, msgArgs...)
}

func verifyMetrics(
	ctx context.Context,
	r signalReporter,
	mode e2etesting.SignalMode,
	isCustomUniverse bool,
	resType string,
	metricType string,
	retryDelay time.Duration,
	fetchFn func(ctx context.Context) ([]*monitoringpb.TimeSeries, error),
) *monitoringpb.TimeSeries {
	r.Helper()
	if mode == e2etesting.SignalModeSkip {
		r.Skipf("Skipping TestMetrics (metrics mode=%s)", mode)
		return nil
	}

	var tsList []*monitoringpb.TimeSeries
	var lastErr error
	for attempt := 1; attempt <= queryMaxAttempts; attempt++ {
		lastErr = nil
		tsList, lastErr = fetchFn(ctx)
		if lastErr == nil && len(tsList) > 0 {
			break
		}
		if attempt < queryMaxAttempts && retryDelay > 0 {
			time.Sleep(retryDelay)
		}
	}

	if lastErr != nil {
		handleSignalFailure(r, mode, "Timeseries query failed for %q: %v", metricType, lastErr)
		return nil
	}
	if len(tsList) == 0 {
		handleSignalFailure(r, mode, "Could not find representative metric %q", metricType)
		return nil
	}
	if isCustomUniverse {
		if locErr := validateCustomUniverseResourceLocation(resType, tsList[0].Resource); locErr != nil {
			r.Fatalf("Metric time series failed monitored resource location check: %v (resource=%v)", locErr, tsList[0].Resource)
			return nil
		}
	}
	return tsList[0]
}

func verifyLogging(
	ctx context.Context,
	r signalReporter,
	mode e2etesting.SignalMode,
	isCustomUniverse bool,
	resType string,
	filter string,
	retryDelay time.Duration,
	fetchFn func(ctx context.Context) (*logging.Entry, error),
) *logging.Entry {
	r.Helper()
	if mode == e2etesting.SignalModeSkip {
		r.Skipf("Skipping TestLogging (logs mode=%s)", mode)
		return nil
	}

	var entry *logging.Entry
	var lastErr error
	for attempt := 1; attempt <= queryMaxAttempts; attempt++ {
		entry, lastErr = fetchFn(ctx)
		if lastErr == nil && entry != nil {
			break
		}
		if attempt < queryMaxAttempts && retryDelay > 0 {
			time.Sleep(retryDelay)
		}
	}

	if lastErr != nil || entry == nil {
		handleSignalFailure(r, mode, "Could not find any logs matching filter %s: %v", filter, lastErr)
		return nil
	}
	if isCustomUniverse {
		if locErr := validateCustomUniverseResourceLocation(resType, entry.Resource); locErr != nil {
			r.Fatalf("Log entry failed monitored resource location check: %v (entry=%v)", locErr, entry)
			return nil
		}
	}
	return entry
}

func verifyTraces(
	r signalReporter,
	mode e2etesting.SignalMode,
	filter string,
	fetchCountFn func() (int, error),
) int {
	r.Helper()
	if mode == e2etesting.SignalModeSkip {
		r.Skipf("Skipping TestTraces (traces mode=%s)", mode)
		return 0
	}

	count, err := fetchCountFn()
	if err != nil {
		handleSignalFailure(r, mode, "Cloud Trace list failed: %v", err)
		return 0
	}
	if count == 0 {
		handleSignalFailure(r, mode, "Could not find traces with resource attribute: %s", filter)
		return 0
	}
	return count
}
