// Copyright 2021 Google LLC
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

package e2etesting

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting/setuptf"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etestrunner/testclient"
	"github.com/alexflint/go-arg"
)

const (
	DefaultUniverseDomain = "googleapis.com"
	DefaultRegion         = "us-central1"
)

// SignalMode controls how a telemetry signal (logs, metrics, traces) is gated
// during collector smoke tests.
type SignalMode string

const (
	// SignalModeAuto selects the universe-appropriate default:
	// required in the default universe (googleapis.com); in custom universes,
	// logs=required, metrics=warn, traces=skip.
	SignalModeAuto SignalMode = ""
	// SignalModeRequired fails the test if the signal cannot be verified.
	SignalModeRequired SignalMode = "required"
	// SignalModeWarn runs verification as a non-fatal probe, skipping with a
	// warning if the backend does not retain or return data yet.
	SignalModeWarn SignalMode = "warn"
	// SignalModeSkip skips the signal test and disables its collector pipeline.
	SignalModeSkip SignalMode = "skip"
)

func parseSignalMode(raw SignalMode, defaultMode SignalMode) (SignalMode, error) {
	normalized := SignalMode(strings.ToLower(strings.TrimSpace(string(raw))))
	switch normalized {
	case SignalModeAuto:
		return defaultMode, nil
	case SignalModeRequired, SignalModeWarn, SignalModeSkip:
		return normalized, nil
	default:
		return "", fmt.Errorf("invalid signal mode %q: expected one of required, warn, skip", raw)
	}
}

type ApplyPersistent struct {
	AutoApprove bool `arg:"--auto-approve" default:"false" help:"Approve without prompting. Default is false."`
}

type CmdWithProjectId struct {
	ProjectID string `arg:"required,--project-id,env:PROJECT_ID" help:"GCP project id/name"`
}

type CmdWithImage struct {
	Image string `arg:"required" help:"docker container image to deploy and test"`
}

type LocalCmd struct {
	CmdWithImage

	Port string `default:"8000"`

	// Needed when running without a metadata server for credentials
	GoogleApplicationCredentials string `arg:"--google-application-credentials,env:GOOGLE_APPLICATION_CREDENTIALS" help:"Path to google credentials key file to mount into test server container"`

	// May be needed when running this binary in a container
	Network string `help:"Docker network to use when starting the container, optional"`

	ContainerUser string `arg:"--container-user" help:"Optional user to use when running the container"`
}

type GceCmd struct {
	CmdWithImage
}

type GceMigCmd struct {
	CmdWithImage

	Regional bool `arg:"--regional" default:"false" help:"Create a regional MIG instead of a zonal MIG"`
}

type GceCollectorCmd struct {
	CmdWithImage
}

type GceCollectorArmCmd struct {
	CmdWithImage
}

type GkeCollectorCmd struct {
	CmdWithImage
}

type GkeOperatorCollectorCmd struct {
	CmdWithImage
}

type GkeCmd struct {
	CmdWithImage
}

type GaeCmd struct {
	CmdWithImage

	Runtime string `arg:"required" help:"The language runtime for the instrumented test server, used in naming the service"`
}

type GaeStandardCmd struct {
	Runtime    string `arg:"required" help:"The language runtime for the instrumented test server, used in naming the service"`
	AppSource  string `arg:"required" help:"The full path of the zip file that contains the source code to run in GAE"`
	Entrypoint string `help:"Optional entrypoint to control how GAE starts the application. See https://cloud.google.com/appengine/docs/standard/reference/app-yaml#entrypoint"`
}

type CloudRunCmd struct {
	CmdWithImage
}

type CloudRunCollectorCmd struct {
	CmdWithImage
}

type CloudFunctionsGen2Cmd struct {
	// Needed to configure which language will the function instance support
	Runtime string `arg:"required" help:"Configure the language runtime environment for CloudFunction"`

	EntryPoint string `arg:"required" help:"The entry point for the code that will run in this CloudFunction"`

	FunctionSource string `arg:"required" help:"The full path of the zip file that contains the code source that needs to run within the CloudFunction"`
}

type CleanupCmd struct{}

type Args struct {
	// This subcommand is a special case, it doesn't run any tests. It just
	// applies the persistent resources which are used across tests. See
	// tf/persistent/README.md for details on what is in there.
	ApplyPersistent *ApplyPersistent `arg:"subcommand:apply-persistent" help:"Terraform apply the resources in tf/persistent and exit (does not run tests)."`

	Cleanup              *CleanupCmd              `arg:"subcommand:cleanup" help:"Clean up resources for a test run"`

	Local                *LocalCmd                `arg:"subcommand:local" help:"Deploy the test server locally with docker and execute tests"`
	Gke                  *GkeCmd                  `arg:"subcommand:gke" help:"Deploy the test server on GKE and execute tests"`
	Gce                  *GceCmd                  `arg:"subcommand:gce" help:"Deploy the test server on GCE and execute tests"`
	GceMig               *GceMigCmd               `arg:"subcommand:gce-mig" help:"Deploy the test server on a GCE Managed Instance Group and execute tests"`
	GceCollector         *GceCollectorCmd         `arg:"subcommand:gce-collector" help:"Deploy the collector on GCE and execute tests"`
	GceCollectorArm      *GceCollectorArmCmd      `arg:"subcommand:gce-collector-arm" help:"Deploy the collector on GCE and execute tests"`
	GkeCollector         *GkeCollectorCmd         `arg:"subcommand:gke-collector" help:"Deploy the collector on GKE and execute tests"`
	GkeOperatorCollector *GkeOperatorCollectorCmd `arg:"subcommand:gke-operator-collector" help:"Deploy the collector on GKE using the OpenTelemetry Operator and execute tests"`
	Gae                  *GaeCmd                  `arg:"subcommand:gae" help:"Deploy the test server on GAE and execute tests"`
	GaeStandard          *GaeStandardCmd          `arg:"subcommand:gae-standard" help:"Deploy the test server on GAE standard and execute tests"`
	CloudRun             *CloudRunCmd             `arg:"subcommand:cloud-run" help:"Deploy the test server on Cloud Run and execute tests"`
	CloudRunCollector    *CloudRunCollectorCmd    `arg:"subcommand:cloud-run-collector" help:"Deploy the collector on Cloud Run and execute tests"`
	CloudFunctionsGen2   *CloudFunctionsGen2Cmd   `arg:"subcommand:cloud-functions-gen2" help:"Deploy the test server on Cloud Function (2nd Gen) and execute tests"`

	CmdWithProjectId
	GoTestFlags         string        `help:"go test flags to pass through, e.g. --gotestflags='-test.v'"`
	HealthCheckTimeout  time.Duration `arg:"--health-check-timeout" help:"A duration (e.g. 5m) to wait for the test server health check. Default is 2m." default:"15m"`
	TraceBackoffInitial time.Duration `arg:"--trace-backoff-initial" help:"Initial exponential backoff duration for trace retries" default:"1s"`
	TraceBackoffTotal   time.Duration `arg:"--trace-backoff-total" help:"Total maximum duration for trace retries" default:"60s"`
	// This is used in a new terraform workspace's name and in the GCP resources
	// we create. Pass the GCB build ID in CI to get the build id formatted into
	// resources created for debugging. If not provided, we generate a hex
	// string.
	TestRunID   string `arg:"--test-run-id,env:TEST_RUN_ID" help:"Optional test run id to use to partition OpenTofu resources"`
	SkipCleanup bool   `arg:"--skip-cleanup" help:"Skip automatic cleanup after tests (default: false). If enabled, you must run the 'cleanup' subcommand manually or via trigger."`

	// Multi-universe / custom universe parameters (all default to standard googleapis.com values).
	UniverseDomain     string `arg:"--universe-domain,env:GOOGLE_CLOUD_UNIVERSE_DOMAIN" default:"googleapis.com" help:"Google Cloud universe domain (defaults to googleapis.com)."`
	Region             string `arg:"--region,env:REGION" default:"us-central1" help:"GCP region for test resources (e.g. u-us-east1 in a custom universe)."`
	Zone               string `arg:"--zone,env:ZONE" help:"GCP zone for zonal test resources (defaults to <region>-a when empty)."`
	TfStateBucket      string `arg:"--tfstate-bucket,env:TFSTATE_BUCKET" help:"Optional override for remote state GCS bucket name (defaults to sanitized <project-id>-e2e-tfstate)."`
	GkeClusterName     string `arg:"--gke-cluster-name,env:GKE_CLUSTER_NAME" help:"Optional override for the persistent GKE cluster name (defaults to e2etest-default)."`
	GkeClusterLocation string `arg:"--gke-cluster-location,env:GKE_CLUSTER_LOCATION" help:"Optional override for the GKE cluster location (defaults to --region)."`
	K8sNamespace       string `arg:"--k8s-namespace,env:K8S_NAMESPACE" help:"Optional Kubernetes namespace for GKE collector workloads (useful when targeting a Workload Identity KSA outside default)."`
	GceMachineType     string `arg:"--gce-machine-type,env:GCE_MACHINE_TYPE" help:"Optional override for the GCE VM machine type."`
	SourceImage        string `arg:"--source-image,env:SOURCE_IMAGE" help:"Optional GCE boot disk image URI override (e.g. projects/<domain>:cos-cloud/global/images/family/cos-stable)."`
	BootDiskType       string `arg:"--boot-disk-type,env:BOOT_DISK_TYPE" help:"Optional GCE boot disk type override (e.g. hyperdisk-balanced for c3/c4a machine types)."`
	ServiceAccount     string `arg:"--service-account,env:SERVICE_ACCOUNT" help:"Optional GCE service account email or Kubernetes ServiceAccount name."`
	DockerRegistry     string `arg:"--docker-registry,env:DOCKER_REGISTRY" help:"Optional Docker registry host for credential configuration (derived from --image when empty)."`

	// Collector smoke test signal gating.
	LogsMode             SignalMode `arg:"--logs-mode,env:E2E_LOGS_MODE" help:"Logging verification mode: required, warn, or skip (defaults to required)."`
	MetricsMode          SignalMode `arg:"--metrics-mode,env:E2E_METRICS_MODE" help:"Metrics verification mode: required, warn, or skip (defaults to required on googleapis.com, warn in custom universes)."`
	TracesMode           SignalMode `arg:"--traces-mode,env:E2E_TRACES_MODE" help:"Traces verification mode: required, warn, or skip (defaults to required on googleapis.com, skip in custom universes)."`
	RepresentativeMetric string     `arg:"--representative-metric,env:E2E_REPRESENTATIVE_METRIC" help:"Optional override for the Cloud Monitoring metric type checked by TestMetrics."`
}

// EffectiveUniverseDomain returns the trimmed, lowercased universe domain,
// defaulting to googleapis.com when empty.
func (a *Args) EffectiveUniverseDomain() string {
	ud := strings.ToLower(strings.TrimSpace(a.UniverseDomain))
	if ud == "" {
		return DefaultUniverseDomain
	}
	return ud
}

// IsCustomUniverse reports whether the configured universe domain targets a
// non-default Google Cloud universe.
func (a *Args) IsCustomUniverse() bool {
	return a.EffectiveUniverseDomain() != DefaultUniverseDomain
}

// EffectiveRegion returns the trimmed region, defaulting to us-central1.
func (a *Args) EffectiveRegion() string {
	r := strings.TrimSpace(a.Region)
	if r == "" {
		return DefaultRegion
	}
	return r
}

// EffectiveLogsMode returns the resolved signal mode for TestLogging.
func (a *Args) EffectiveLogsMode() (SignalMode, error) {
	return parseSignalMode(a.LogsMode, SignalModeRequired)
}

// EffectiveMetricsMode returns the resolved signal mode for TestMetrics.
// Defaults to required on googleapis.com and warn in custom universes unless
// explicitly overridden.
func (a *Args) EffectiveMetricsMode() (SignalMode, error) {
	defaultMode := SignalModeRequired
	if a.IsCustomUniverse() {
		defaultMode = SignalModeWarn
	}
	return parseSignalMode(a.MetricsMode, defaultMode)
}

// EffectiveTracesMode returns the resolved signal mode for TestTraces.
// Defaults to required on googleapis.com and skip in custom universes where
// Cloud Trace may not be enabled.
func (a *Args) EffectiveTracesMode() (SignalMode, error) {
	defaultMode := SignalModeRequired
	if a.IsCustomUniverse() {
		defaultMode = SignalModeSkip
	}
	return parseSignalMode(a.TracesMode, defaultMode)
}

// Validate checks that CLI/environment flag values are well-formed.
func (a *Args) Validate() error {
	if _, err := setuptf.NormalizeUniverseDomain(a.UniverseDomain); err != nil {
		return fmt.Errorf("--universe-domain: %w", err)
	}
	if strings.TrimSpace(a.TfStateBucket) != "" {
		if _, err := setuptf.TfStateBucketName(a.ProjectID, a.TfStateBucket); err != nil {
			return fmt.Errorf("--tfstate-bucket: %w", err)
		}
	}
	logsMode, err := a.EffectiveLogsMode()
	if err != nil {
		return fmt.Errorf("--logs-mode: %w", err)
	}
	metricsMode, err := a.EffectiveMetricsMode()
	if err != nil {
		return fmt.Errorf("--metrics-mode: %w", err)
	}
	tracesMode, err := a.EffectiveTracesMode()
	if err != nil {
		return fmt.Errorf("--traces-mode: %w", err)
	}
	if a.Cleanup == nil && a.ApplyPersistent == nil &&
		logsMode == SignalModeSkip && metricsMode == SignalModeSkip && tracesMode == SignalModeSkip {
		return fmt.Errorf("at least one telemetry signal (logs, metrics, or traces) must be enabled; all three are set to skip")
	}
	return nil
}

// TfOptions returns OpenTofu backend and universe options derived from Args.
func (a *Args) TfOptions() setuptf.Options {
	return setuptf.Options{
		TfStateBucket:  a.TfStateBucket,
		UniverseDomain: a.EffectiveUniverseDomain(),
	}
}

// CommonTfVars returns OpenTofu variables declared in tf/common/main-common.tf.
func (a *Args) CommonTfVars() map[string]string {
	vars := map[string]string{
		"region":          a.EffectiveRegion(),
		"universe_domain": a.EffectiveUniverseDomain(),
	}
	if z := strings.TrimSpace(a.Zone); z != "" {
		vars["zone"] = z
	}
	if name := strings.TrimSpace(a.GkeClusterName); name != "" {
		vars["gke_cluster_name"] = name
	}
	if loc := strings.TrimSpace(a.GkeClusterLocation); loc != "" {
		vars["gke_cluster_location"] = loc
	}
	return vars
}

type Cleanup func()
type SetupFunc func(
	context.Context,
	*Args,
	*log.Logger,
) (*testclient.Client, Cleanup, error)

type SetupCollectorFunc func(
	context.Context,
	*Args,
	*log.Logger,
) (Cleanup, error)

func NoopCleanup() {}

type ApplyPersistentFunc func(ctx context.Context, args *Args, logger *log.Logger) error

func InitTestMain(args *Args, applyPersistent ApplyPersistentFunc) (*log.Logger, context.Context, bool) {
	rand.New(rand.NewSource(time.Now().UnixNano()))
	p := arg.MustParse(args)
	if p.Subcommand() == nil {
		p.Fail("missing command")
	}
	if err := args.Validate(); err != nil {
		p.Fail(err.Error())
	}
	// Need a logger just for TestMain() before testing.T is available
	logger := log.New(os.Stdout, "TestMain: ", log.LstdFlags|log.Lshortfile)
	ctx := context.Background()

	// Handle cleanup subcommand
	if args.Cleanup != nil {
		err := setuptf.CleanupTfWithOptions(ctx, args.ProjectID, args.TestRunID, args.CommonTfVars(), args.TfOptions(), logger)
		if err != nil {
			logger.Panic(err)
		}
		return nil, nil, true
	}

	// Handle special case of just creating persistent resources
	if args.ApplyPersistent != nil {
		err := applyPersistent(ctx, args, logger)
		if err != nil {
			logger.Panic(err)
		}
		return nil, nil, true
	}

	// hacky but works
	os.Args = append([]string{os.Args[0]}, strings.Fields(args.GoTestFlags)...)
	flag.Parse()

	// handle any complex defaults
	if args.TestRunID == "" {
		hex, err := RandomHex(6)
		if err != nil {
			logger.Fatalf("error generating random hex string: %v\n", err)
		}
		args.TestRunID = hex
	}
	return logger, ctx, false
}
