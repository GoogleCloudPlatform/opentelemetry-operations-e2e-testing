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

package e2etestrunner

import (
	"bytes"
	"context"
	"errors"
	"log"
	"testing"

	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting/setuptf"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeTfVars(t *testing.T) {
	base := map[string]string{
		"region":          "u-us-east1",
		"universe_domain": "apis-example.goog",
	}
	extra := map[string]string{
		"image": "docker.pkg-example.goog/img:latest",
	}

	got := mergeTfVars(base, extra)
	assert.Equal(t, map[string]string{
		"region":          "u-us-east1",
		"universe_domain": "apis-example.goog",
		"image":           "docker.pkg-example.goog/img:latest",
	}, got)
	assert.NotContains(t, base, "image", "mergeTfVars must not mutate base map")
}

func TestSetupRunnerTfForwardsCommonVarsAndOptions(t *testing.T) {
	origSetup := setupTfWithOptions
	origCleanup := cleanupTfWithOptions
	t.Cleanup(func() {
		setupTfWithOptions = origSetup
		cleanupTfWithOptions = origCleanup
	})

	var (
		gotSetupDir   string
		gotSetupVars  map[string]string
		gotSetupOpts  setuptf.Options
		gotCleanVars  map[string]string
		gotCleanOpts  setuptf.Options
		cleanupCalled bool
	)

	wantPubsub := &setuptf.PubsubInfo{
		RequestTopic:  setuptf.TopicInfo{TopicName: "req-topic", SubscriptionName: "req-sub"},
		ResponseTopic: setuptf.TopicInfo{TopicName: "resp-topic", SubscriptionName: "resp-sub"},
	}

	setupTfWithOptions = func(_ context.Context, _, _, tfDir string, tfVars map[string]string, opts setuptf.Options, _ *log.Logger) (*setuptf.PubsubInfo, error) {
		gotSetupDir = tfDir
		gotSetupVars = tfVars
		gotSetupOpts = opts
		return wantPubsub, nil
	}
	cleanupTfWithOptions = func(_ context.Context, _, _ string, tfVars map[string]string, opts setuptf.Options, _ *log.Logger) error {
		cleanupCalled = true
		gotCleanVars = tfVars
		gotCleanOpts = opts
		return errors.New("simulated cleanup error")
	}

	args := &e2etesting.Args{
		CmdWithProjectId:   e2etesting.CmdWithProjectId{ProjectID: "example-org:e2e"},
		TestRunID:          "run-123",
		UniverseDomain:     "apis-example.goog",
		Region:             "u-us-east1",
		Zone:               "u-us-east1-b",
		TfStateBucket:      "custom-state-bucket",
		GkeClusterName:     "custom-cluster",
		GkeClusterLocation: "u-us-east1",
	}

	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	pubsubInfo, cleanup, err := setupRunnerTf(
		context.Background(),
		args,
		gceTfDir,
		map[string]string{"image": "docker.pkg-example.goog/app:v1"},
		logger,
	)
	require.NoError(t, err)
	assert.Equal(t, wantPubsub, pubsubInfo)
	assert.Equal(t, gceTfDir, gotSetupDir)
	assert.Equal(t, setuptf.Options{
		TfStateBucket:  "custom-state-bucket",
		UniverseDomain: "apis-example.goog",
	}, gotSetupOpts)
	assert.Equal(t, map[string]string{
		"region":               "u-us-east1",
		"zone":                 "u-us-east1-b",
		"universe_domain":      "apis-example.goog",
		"gke_cluster_name":     "custom-cluster",
		"gke_cluster_location": "u-us-east1",
		"image":                "docker.pkg-example.goog/app:v1",
	}, gotSetupVars)

	cleanup()
	assert.True(t, cleanupCalled)
	assert.Equal(t, gotSetupOpts, gotCleanOpts)
	assert.Equal(t, map[string]string{
		"region":               "u-us-east1",
		"zone":                 "u-us-east1-b",
		"universe_domain":      "apis-example.goog",
		"gke_cluster_name":     "custom-cluster",
		"gke_cluster_location": "u-us-east1",
	}, gotCleanVars)
	assert.Contains(t, logBuf.String(), "cleanup failed for workspace run-123")
}
