package e2etestrunner_collector

import (
	"context"
	"log"

	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting/setuptf"
)

const gkeOperatorCollectorTfDir string = "tf/gke-operator-collector"

// SetupGkeOperatorCollector Set up the collector to run in GKE.
// Creates a new pod and runs the specified container image in a pod.
// The returned cleanup function tears down the whole cluster.
func SetupGkeOperatorCollector(
	ctx context.Context,
	args *e2etesting.Args,
	logger *log.Logger,
) (e2etesting.Cleanup, error) {
	tfVars, err := buildCollectorTfVars(args, args.GkeOperatorCollector.Image, targetGKEOperator)
	if err != nil {
		return e2etesting.NoopCleanup, err
	}
	tfOpts := collectorTfOptions(args)
	cleanup := func() {
		if err := setuptf.CleanupTfWithOptions(ctx, args.ProjectID, args.TestRunID, args.CommonTfVars(), tfOpts, logger); err != nil {
			logger.Printf("cleanup failed for workspace %s: %v", args.TestRunID, err)
		}
	}
	_, err = setuptf.SetupTfWithOptions(
		ctx,
		args.ProjectID,
		args.TestRunID,
		gkeOperatorCollectorTfDir,
		tfVars,
		tfOpts,
		logger,
	)
	return cleanup, err
}
