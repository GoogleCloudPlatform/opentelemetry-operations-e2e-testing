//go:build e2ecollector

package e2etestrunner_collector

import (
	"context"
	"fmt"
	"log"
	"os"
	"testing"
	"time"

	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting/setuptf"
)

const labelName = "otelcol_google_e2e"

var (
	args           e2etesting.Args
	resourceType   string
	resourceFilter string
)

func applyPersistentCollector(ctx context.Context, args *e2etesting.Args, logger *log.Logger) error {
	return setuptf.ApplyPersistentCollectorWithOptions(
		ctx,
		args.ProjectID,
		args.ApplyPersistent.AutoApprove,
		args.CommonTfVars(),
		collectorTfOptions(args),
		logger,
	)
}

func TestMain(m *testing.M) {
	os.Exit(runMain(m))
}

func runMain(m *testing.M) int {
	logger, ctx, shouldExit := e2etesting.InitTestMain(&args, applyPersistentCollector)
	if shouldExit {
		return 0
	}
	resourceFilter = fmt.Sprintf("otelcol_google_e2e:%s", args.TestRunID)
	var setupFunc e2etesting.SetupCollectorFunc
	switch {
	case args.GceCollector != nil:
		setupFunc = SetupGceCollector
		resourceType = "gce_instance"
	case args.GceCollectorArm != nil:
		setupFunc = SetupGceCollectorArm
		resourceType = "gce_instance"
	case args.GkeCollector != nil:
		setupFunc = SetupGkeCollector
		resourceType = "k8s_container"
	case args.GkeOperatorCollector != nil:
		setupFunc = SetupGkeOperatorCollector
		resourceType = "k8s_container"
	case args.CloudRunCollector != nil:
		setupFunc = SetupCloudRunCollector
		resourceType = "generic_task"
	default:
		logger.Fatalf("unsupported subcommand for e2etestrunner_collector")
	}
	cleanup, err := setupFunc(ctx, &args, logger)

	if !args.SkipCleanup {
		defer cleanup()
	} else {
		logger.Println("Skipping auto-cleanup (explicitly requested)")
	}
	if err != nil {
		logger.Panic(err)
	}

	// wait for instrumented test server to be healthy
	logger.Printf("Waiting for health check on (will timeout after %v)\n", args.HealthCheckTimeout)
	time.Sleep(args.HealthCheckTimeout)
	// Run tests
	logger.Print(e2etesting.BeginOutputArt)
	code := m.Run()
	logger.Print(e2etesting.EndOutputArt)
	return code
}
