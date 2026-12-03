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

package setuptf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
)

// fakeApply returns a command that stands in for terraform apply: it prints
// stderr to stderr and exits with exitCode.
func fakeApply(stderr string, exitCode int) *exec.Cmd {
	cmd := exec.Command("sh", "-c", `printf '%s\n' "$FAKE_STDERR" >&2; exit "$FAKE_EXIT_CODE"`)
	cmd.Env = append(os.Environ(), "FAKE_STDERR="+stderr, fmt.Sprintf("FAKE_EXIT_CODE=%d", exitCode))
	return cmd
}

func TestRunApply(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	for _, tc := range []struct {
		name         string
		stderr       string
		exitCode     int
		wantErr      bool
		wantStockout bool
	}{
		{
			name: "success",
		},
		{
			name:         "c4a stockout",
			stderr:       "Error: Error waiting for instance to create: The zone 'projects/my-project/zones/us-central1-a' does not have enough resources available to fulfill the request. 'NULL:0/NULL:0/NULL:0 (state:STOCKOUT, sub-state:STOCKOUT, resource type:compute)'. A c4a-standard-1 VM instance is currently unavailable in the us-central1-a zone.",
			exitCode:     1,
			wantErr:      true,
			wantStockout: true,
		},
		{
			name:         "zone resource pool exhausted",
			stderr:       "Error: Error creating instance: googleapi: Error 503: The zone 'projects/my-project/zones/us-east4-a' does not have enough resources available to fulfill the request. Try a different zone, or try again later., ZONE_RESOURCE_POOL_EXHAUSTED",
			exitCode:     1,
			wantErr:      true,
			wantStockout: true,
		},
		{
			name:         "vm type currently unavailable",
			stderr:       "Error: Error waiting for instance to create: A c4a-standard-1 VM instance is currently unavailable in the us-east1-b zone. Capacity changes frequently, so try your request in a different zone, with a different VM hardware configuration, or at a later time.",
			exitCode:     1,
			wantErr:      true,
			wantStockout: true,
		},
		{
			name:         "error code only",
			stderr:       "Error: Error creating instance: googleapi: Error 503: ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS",
			exitCode:     1,
			wantErr:      true,
			wantStockout: true,
		},
		{
			name:         "stockout state only",
			stderr:       "Error: Error waiting for instance to create: 'NULL:0/NULL:0/NULL:0 (state:STOCKOUT, sub-state:STOCKOUT, resource type:compute)'",
			exitCode:     1,
			wantErr:      true,
			wantStockout: true,
		},
		{
			name:         "cloud run instance region capacity exhausted",
			stderr:       `Error: Error creating Instance: googleapi: Error 400: Instance capacity in region us-central1 is currently exhausted. Please pick a different region. reason: "REGION_CAPACITY_EXHAUSTED"`,
			exitCode:     1,
			wantErr:      true,
			wantStockout: true,
		},
		{
			name:     "other failure",
			stderr:   "Error: Error creating instance: googleapi: Error 403: Required 'compute.instances.create' permission for 'projects/my-project/zones/us-central1-a/instances/e2etest-123', forbidden",
			exitCode: 1,
			wantErr:  true,
		},
		{
			name:     "quota exceeded is not a stockout",
			stderr:   "Error: Error creating instance: googleapi: Error 403: Quota 'C4A_CPUS' exceeded.  Limit: 8.0 in region us-east1., quotaExceeded",
			exitCode: 1,
			wantErr:  true,
		},
		{
			name:     "service unavailable is not a stockout",
			stderr:   "Error: Error creating instance: googleapi: Error 503: The service is currently unavailable., backendError",
			exitCode: 1,
			wantErr:  true,
		},
		{
			name:   "stockout text on success is ignored",
			stderr: "Warning: an earlier attempt said ZONE_RESOURCE_POOL_EXHAUSTED",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runApply(fakeApply(tc.stderr, tc.exitCode), logger)
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("runApply() error = %v, want error: %v", err, tc.wantErr)
			}
			if gotStockout := errors.Is(err, ErrStockout); gotStockout != tc.wantStockout {
				t.Errorf("errors.Is(err, ErrStockout) = %v, want %v (err: %v)", gotStockout, tc.wantStockout, err)
			}
		})
	}
}

func TestCleanupTfValidation(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	for _, tc := range []struct {
		name      string
		testRunID string
	}{
		{name: "empty testRunID", testRunID: ""},
		{name: "whitespace testRunID", testRunID: "   "},
		{name: "default workspace", testRunID: "default"},
		{name: "padded default workspace", testRunID: " default "},
		{name: "trailing newline", testRunID: "1ed8a373-891d-440c-825e-4d549d001e5f\n"},
		{name: "slash in testRunID", testRunID: "a/b"},
		{name: "unexpanded substitution", testRunID: "$(body.message.data.id)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CleanupTf(context.Background(), "opentelemetry-ops-e2e", tc.testRunID, logger); err == nil {
				t.Fatalf("CleanupTf(%q) = nil, want error", tc.testRunID)
			}
		})
	}
}

func TestCleanupTfGCSCheck(t *testing.T) {
	const (
		projectID = "opentelemetry-ops-e2e"
		testRunID = "1ed8a373-891d-440c-825e-4d549d001e5f"
		wantPath  = "/storage/v1/b/opentelemetry-ops-e2e-e2e-tfstate/o/terraform%2Fstate%2F1ed8a373-891d-440c-825e-4d549d001e5f.tfstate"
	)

	logger := log.New(io.Discard, "", 0)

	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		wantErr    bool
	}{
		{
			name:       "404 skips cleanup without error",
			statusCode: http.StatusNotFound,
			body:       `{"error":{"code":404,"message":"No such object"}}`,
			wantErr:    false,
		},
		{
			name:       "403 returns error",
			statusCode: http.StatusForbidden,
			body:       `{"error":{"code":403,"message":"Forbidden"}}`,
			wantErr:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.EscapedPath()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.statusCode)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			t.Setenv("STORAGE_EMULATOR_HOST", srv.URL)

			err := CleanupTf(context.Background(), projectID, testRunID, logger)
			if gotPath != wantPath {
				t.Errorf("GCS request path = %q, want %q", gotPath, wantPath)
			}
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("CleanupTf() error = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}

	t.Run("200 workspace exists returns true", func(t *testing.T) {
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.EscapedPath()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"bucket":"opentelemetry-ops-e2e-e2e-tfstate","name":"terraform/state/1ed8a373-891d-440c-825e-4d549d001e5f.tfstate"}`)
		}))
		defer srv.Close()

		t.Setenv("STORAGE_EMULATOR_HOST", srv.URL)

		exists, err := gcsWorkspaceExists(context.Background(), projectID, testRunID)
		if gotPath != wantPath {
			t.Errorf("GCS request path = %q, want %q", gotPath, wantPath)
		}
		if err != nil {
			t.Fatalf("gcsWorkspaceExists() unexpected error = %v", err)
		}
		if !exists {
			t.Errorf("gcsWorkspaceExists() = false, want true")
		}
	})
}
