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

package e2etesting

import (
	"testing"

	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting/setuptf"
	"github.com/alexflint/go-arg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArgsDefaultsDefaultUniverse(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN", "")
	t.Setenv("REGION", "")
	t.Setenv("ZONE", "")

	var a Args
	p, err := arg.NewParser(arg.Config{}, &a)
	require.NoError(t, err)
	require.NoError(t, p.Parse([]string{
		"--project-id=opentelemetry-ops-e2e",
		"gce-collector",
		"--image=us-docker.pkg.dev/cloud-ops-agents-artifacts/google-cloud-opentelemetry-collector/otelcol-google:0.166.0",
	}))

	require.NoError(t, a.Validate())
	assert.Equal(t, DefaultUniverseDomain, a.EffectiveUniverseDomain())
	assert.False(t, a.IsCustomUniverse())
	assert.Equal(t, DefaultRegion, a.EffectiveRegion())
	assert.False(t, a.EnableLocationWorkaround)

	logsMode, err := a.EffectiveLogsMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeRequired, logsMode)

	metricsMode, err := a.EffectiveMetricsMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeRequired, metricsMode)

	tracesMode, err := a.EffectiveTracesMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeRequired, tracesMode)

	assert.Equal(t, map[string]string{
		"region":          "us-central1",
		"universe_domain": "googleapis.com",
	}, a.CommonTfVars())
	assert.Equal(t, setuptf.Options{
		UniverseDomain: "googleapis.com",
	}, a.TfOptions())
}

func TestArgsCustomUniverseDefaultsAndEnv(t *testing.T) {
	t.Setenv("PROJECT_ID", "example-org:collector-e2e")
	t.Setenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN", "apis-example.goog")
	t.Setenv("REGION", "u-us-east1")
	t.Setenv("ZONE", "u-us-east1-b")
	t.Setenv("TFSTATE_BUCKET", "custom-universe-tfstate-bucket")
	t.Setenv("GKE_CLUSTER_NAME", "collector-autopilot")
	t.Setenv("GKE_CLUSTER_LOCATION", "u-us-east1")
	t.Setenv("K8S_NAMESPACE", "collector-e2e")
	t.Setenv("GCE_SERVICE_ACCOUNT", "collector-sa@collector-e2e.example-org.iam.gserviceaccount.com")
	t.Setenv("K8S_SERVICE_ACCOUNT", "collector-ksa")
	t.Setenv("ENABLE_LOCATION_WORKAROUND", "true")
	t.Setenv("SOURCE_IMAGE", "projects/example-org:cos-cloud/global/images/family/cos-stable")
	t.Setenv("BOOT_DISK_TYPE", "hyperdisk-balanced")

	var a Args
	p, err := arg.NewParser(arg.Config{}, &a)
	require.NoError(t, err)
	require.NoError(t, p.Parse([]string{
		"gke-collector",
		"--image=docker.pkg-example.goog/example-org/cloud-ops-agents-artifacts/opentelemetry-collector/otelcol-google:0.166.0",
	}))

	require.NoError(t, a.Validate())
	assert.Equal(t, "example-org:collector-e2e", a.ProjectID)
	assert.Equal(t, "apis-example.goog", a.EffectiveUniverseDomain())
	assert.True(t, a.IsCustomUniverse())
	assert.Equal(t, "custom-universe-tfstate-bucket", a.TfStateBucket)
	assert.Equal(t, "collector-e2e", a.K8sNamespace)
	assert.Equal(t, "collector-sa@collector-e2e.example-org.iam.gserviceaccount.com", a.GceServiceAccount)
	assert.Equal(t, "collector-ksa", a.K8sServiceAccount)
	assert.True(t, a.EnableLocationWorkaround)
	assert.Equal(t, "projects/example-org:cos-cloud/global/images/family/cos-stable", a.SourceImage)
	assert.Equal(t, "hyperdisk-balanced", a.BootDiskType)

	logsMode, err := a.EffectiveLogsMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeRequired, logsMode)

	metricsMode, err := a.EffectiveMetricsMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeRequired, metricsMode)

	tracesMode, err := a.EffectiveTracesMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeRequired, tracesMode)

	assert.Equal(t, map[string]string{
		"region":               "u-us-east1",
		"zone":                 "u-us-east1-b",
		"universe_domain":      "apis-example.goog",
		"gke_cluster_name":     "collector-autopilot",
		"gke_cluster_location": "u-us-east1",
	}, a.CommonTfVars())
	assert.Equal(t, setuptf.Options{
		TfStateBucket:  "custom-universe-tfstate-bucket",
		UniverseDomain: "apis-example.goog",
	}, a.TfOptions())
}

func TestArgsSignalModeOverridesAndValidation(t *testing.T) {
	a := Args{
		UniverseDomain: "apis-example.goog",
		LogsMode:       "  WARN ",
		MetricsMode:    "skip",
		TracesMode:     "Required",
	}
	require.NoError(t, a.Validate())

	logsMode, err := a.EffectiveLogsMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeWarn, logsMode)

	metricsMode, err := a.EffectiveMetricsMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeSkip, metricsMode)

	tracesMode, err := a.EffectiveTracesMode()
	require.NoError(t, err)
	assert.Equal(t, SignalModeRequired, tracesMode)

	// Case-insensitive default universe normalization.
	upperDefault := Args{UniverseDomain: " GOOGLEAPIS.COM "}
	require.NoError(t, upperDefault.Validate())
	assert.Equal(t, DefaultUniverseDomain, upperDefault.EffectiveUniverseDomain())
	assert.False(t, upperDefault.IsCustomUniverse())

	// Cleanup and apply-persistent subcommands do not require enabled telemetry signals.
	cleanupOnly := Args{
		Cleanup:     &CleanupCmd{},
		LogsMode:    SignalModeSkip,
		MetricsMode: SignalModeSkip,
		TracesMode:  SignalModeSkip,
	}
	require.NoError(t, cleanupOnly.Validate())

	// Traces defaults to required on custom universes too, so skipping logs and metrics alone still leaves traces enabled.
	tracesOnly := Args{
		UniverseDomain: "apis-example.goog",
		LogsMode:       SignalModeSkip,
		MetricsMode:    SignalModeSkip,
	}
	require.NoError(t, tracesOnly.Validate())

	invalid := []Args{
		{UniverseDomain: "https://apis-example.goog"},
		{UniverseDomain: "apis-example.goog:443"},
		{UniverseDomain: "apis-example.goog/v1"},
		{UniverseDomain: "bad domain"},
		{UniverseDomain: "127.0.0.1"},
		{UniverseDomain: "apis-example.123"},
		{TfStateBucket: "example-org:bad-bucket"},
		{LogsMode: "bogus"},
		{MetricsMode: "always"},
		{TracesMode: "off"},
		// All three signals skipped would render an empty service.pipelines rejected by the collector.
		{LogsMode: SignalModeSkip, MetricsMode: SignalModeSkip, TracesMode: SignalModeSkip},
		{UniverseDomain: "apis-example.goog", LogsMode: SignalModeSkip, MetricsMode: SignalModeSkip, TracesMode: SignalModeSkip},
	}
	for _, tc := range invalid {
		assert.Error(t, tc.Validate())
	}
}
