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
	"context"
	"log"

	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting/setuptf"
)

var (
	setupTfWithOptions   = setuptf.SetupTfWithOptions
	cleanupTfWithOptions = setuptf.CleanupTfWithOptions
)

func mergeTfVars(base, extra map[string]string) map[string]string {
	merged := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return merged
}

func setupRunnerTf(
	ctx context.Context,
	args *e2etesting.Args,
	tfDir string,
	extraVars map[string]string,
	logger *log.Logger,
) (*setuptf.PubsubInfo, e2etesting.Cleanup, error) {
	tfOpts := args.TfOptions()
	commonVars := args.CommonTfVars()
	cleanup := func() {
		if err := cleanupTfWithOptions(ctx, args.ProjectID, args.TestRunID, commonVars, tfOpts, logger); err != nil {
			logger.Printf("cleanup failed for workspace %s: %v", args.TestRunID, err)
		}
	}
	pubsubInfo, err := setupTfWithOptions(
		ctx,
		args.ProjectID,
		args.TestRunID,
		tfDir,
		mergeTfVars(commonVars, extraVars),
		tfOpts,
		logger,
	)
	return pubsubInfo, cleanup, err
}
