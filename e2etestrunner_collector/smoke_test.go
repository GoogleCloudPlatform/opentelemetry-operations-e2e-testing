//go:build e2ecollector

package e2etestrunner_collector

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"cloud.google.com/go/logging"
	"cloud.google.com/go/logging/logadmin"
	monitoring "cloud.google.com/go/monitoring/apiv3/v2"
	monitoringpb "cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting"
	"google.golang.org/api/cloudtrace/v1"
	"google.golang.org/api/iterator"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestMetrics(t *testing.T) {
	mode, err := args.EffectiveMetricsMode()
	if err != nil {
		t.Fatal(err)
	}
	if mode == e2etesting.SignalModeSkip {
		t.Skipf("Skipping TestMetrics (metrics mode=%s)", mode)
	}

	ctx := context.Background()
	c, err := monitoring.NewMetricClient(ctx, collectorClientOptions(args.EffectiveUniverseDomain())...)
	if err != nil {
		handleSignalFailure(t, mode, "Failed to create Cloud Monitoring client (universe=%q): %v", args.EffectiveUniverseDomain(), err)
		return
	}
	defer c.Close()

	metricType := effectiveRepresentativeMetric(&args)
	filter := buildMetricsFilter(metricType, resourceType, labelName, args.TestRunID)

	found := verifyMetrics(ctx, t, mode, args.IsCustomUniverse(), resourceType, metricType, defaultQueryRetryDelay, func(ctx context.Context) ([]*monitoringpb.TimeSeries, error) {
		window := 10 * time.Minute
		now := time.Now()
		fmt.Printf("resource.type = %q\n", resourceType)
		req := &monitoringpb.ListTimeSeriesRequest{
			Name:   "projects/" + args.ProjectID,
			Filter: filter,
			Interval: &monitoringpb.TimeInterval{
				EndTime:   timestamppb.New(now),
				StartTime: timestamppb.New(now.Add(-window)),
			},
			View: monitoringpb.ListTimeSeriesRequest_FULL,
		}

		tsList := make([]*monitoringpb.TimeSeries, 0)
		tsIter := c.ListTimeSeries(ctx, req)
		for {
			series, err := tsIter.Next()
			if errors.Is(err, iterator.Done) {
				break
			}
			if err != nil {
				return nil, err
			}
			if len(series.Points) == 0 {
				continue
			}
			tsList = append(tsList, series)
		}
		return tsList, nil
	})
	if found != nil {
		fmt.Printf("Found representative metric: %v\n", found.Metric)
	}
}

func TestLogging(t *testing.T) {
	mode, err := args.EffectiveLogsMode()
	if err != nil {
		t.Fatal(err)
	}
	if mode == e2etesting.SignalModeSkip {
		t.Skipf("Skipping TestLogging (logs mode=%s)", mode)
	}

	ctx := context.Background()
	client, err := logadmin.NewClient(ctx, args.ProjectID, collectorClientOptions(args.EffectiveUniverseDomain())...)
	if err != nil {
		handleSignalFailure(t, mode, "Failed to create Cloud Logging client (universe=%q): %v", args.EffectiveUniverseDomain(), err)
		return
	}
	defer client.Close()

	filter := buildLoggingFilter(resourceType, labelName, args.TestRunID, time.Now().Add(-time.Hour))
	entry := verifyLogging(ctx, t, mode, args.IsCustomUniverse(), resourceType, filter, defaultQueryRetryDelay, func(ctx context.Context) (*logging.Entry, error) {
		entries := client.Entries(ctx, logadmin.Filter(filter))
		return entries.Next()
	})
	if entry != nil {
		fmt.Printf("Entry found: %v\n", entry)
	}
}

func TestTraces(t *testing.T) {
	mode, err := args.EffectiveTracesMode()
	if err != nil {
		t.Fatal(err)
	}
	if mode == e2etesting.SignalModeSkip {
		t.Skipf("Skipping TestTraces (traces mode=%s)", mode)
	}

	ctx := context.Background()
	cloudService, err := cloudtrace.NewService(ctx, collectorClientOptions(args.EffectiveUniverseDomain())...)
	if err != nil {
		handleSignalFailure(t, mode, "Failed to create Cloud Trace service (universe=%q): %v", args.EffectiveUniverseDomain(), err)
		return
	}

	tracesFound := verifyTraces(t, mode, resourceFilter, func() (int, error) {
		req := cloudService.Projects.Traces.List(args.ProjectID)
		req.Filter(resourceFilter)
		resp, err := req.Do()
		if err != nil {
			return 0, err
		}
		return len(resp.Traces), nil
	})
	if tracesFound > 0 {
		fmt.Printf("Found traces with resource attribute %s\n", resourceFilter)
	}
}
