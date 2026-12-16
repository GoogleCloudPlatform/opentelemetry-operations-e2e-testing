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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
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

		exists, err := gcsWorkspaceExists(context.Background(), projectID, testRunID, Options{})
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

	t.Run("colon-scoped project uses sanitized bucket name", func(t *testing.T) {
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.EscapedPath()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":404,"message":"No such object"}}`)
		}))
		defer srv.Close()

		t.Setenv("STORAGE_EMULATOR_HOST", srv.URL)

		err := CleanupTfWithOptions(
			context.Background(),
			"example-org:collector-e2e",
			testRunID,
			map[string]string{"universe_domain": "apis-example.goog"},
			Options{UniverseDomain: "apis-example.goog"},
			logger,
		)
		require.NoError(t, err)
		assert.Equal(t, "/storage/v1/b/example-org-collector-e2e-e2e-tfstate/o/terraform%2Fstate%2F1ed8a373-891d-440c-825e-4d549d001e5f.tfstate", gotPath)
	})
}

func TestTfStateBucketName(t *testing.T) {
	tests := []struct {
		name      string
		projectID string
		override  string
		want      string
		wantErr   bool
	}{
		{
			name:      "standard project preserves legacy bucket name",
			projectID: "opentelemetry-ops-e2e",
			want:      "opentelemetry-ops-e2e-e2e-tfstate",
		},
		{
			name:      "domain-scoped project sanitizes colon to hyphen",
			projectID: "example-org:collector-e2e",
			want:      "example-org-collector-e2e-e2e-tfstate",
		},
		{
			name:      "project with dots and uppercase",
			projectID: "Partner.Domain:My_Project",
			want:      "partner-domain-my-project-e2e-tfstate",
		},
		{
			name:      "explicit valid override takes precedence",
			projectID: "example-org:collector-e2e",
			override:  "my-custom-tfstate-bucket",
			want:      "my-custom-tfstate-bucket",
		},
		{
			name:      "explicit override with colon rejected",
			projectID: "example-org:collector-e2e",
			override:  "example-org:bad-bucket",
			wantErr:   true,
		},
		{
			name:      "explicit override with uppercase rejected",
			projectID: "my-proj",
			override:  "BadBucket",
			wantErr:   true,
		},
		{
			name:      "explicit override with consecutive dots rejected",
			projectID: "my-proj",
			override:  "bad..bucket",
			wantErr:   true,
		},
		{
			name:      "empty project ID rejected",
			projectID: "",
			wantErr:   true,
		},
		{
			name:      "symbol-only project ID rejected",
			projectID: ":::",
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := TfStateBucketName(tc.projectID, tc.override)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.True(t, validGCSBucketRe.MatchString(got), "bucket %q must match GCS naming rules", got)
			assert.LessOrEqual(t, len(got), maxGCSBucketNameLen)
		})
	}
}

func TestTfStateBucketNameLongTruncationAndUniqueness(t *testing.T) {
	p1 := "very-long-partner-universe-domain.example.com:project-alpha-0001"
	p2 := "very-long-partner-universe-domain.example.com:project-alpha-0002"

	b1, err := TfStateBucketName(p1, "")
	require.NoError(t, err)
	b2, err := TfStateBucketName(p2, "")
	require.NoError(t, err)

	assert.LessOrEqual(t, len(b1), maxGCSBucketNameLen)
	assert.LessOrEqual(t, len(b2), maxGCSBucketNameLen)
	assert.True(t, validGCSBucketRe.MatchString(b1), "bucket %q must match GCS rules", b1)
	assert.True(t, validGCSBucketRe.MatchString(b2), "bucket %q must match GCS rules", b2)
	assert.True(t, strings.HasSuffix(b1, tfStateBucketSuffix))
	assert.NotEqual(t, b1, b2, "distinct long project IDs must not collide")

	b1Again, err := TfStateBucketName(p1, "")
	require.NoError(t, err)
	assert.Equal(t, b1, b1Again)
}

func TestInitCommandDefaultAndCustomUniverse(t *testing.T) {
	ctx := context.Background()

	t.Run("default universe", func(t *testing.T) {
		t.Setenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN", "")
		t.Setenv("GOOGLE_BACKEND_UNIVERSE_DOMAIN", "")
		t.Setenv("GOOGLE_STORAGE_CUSTOM_ENDPOINT", "")
		t.Setenv("GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT", "")
		cmd, err := initCommand(ctx, "opentelemetry-ops-e2e", Options{UniverseDomain: "googleapis.com"})
		require.NoError(t, err)
		assert.Equal(t, []string{
			"tofu", "init", "-input=false", "-reconfigure",
			"-backend-config=bucket=opentelemetry-ops-e2e-e2e-tfstate",
		}, cmd.Args)
		assert.Nil(t, cmd.Env)
	})

	t.Run("default universe strips stale custom universe and storage endpoint env vars", func(t *testing.T) {
		t.Setenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN", "apis-example.goog")
		t.Setenv("GOOGLE_BACKEND_UNIVERSE_DOMAIN", "apis-example.goog")
		t.Setenv("GOOGLE_STORAGE_CUSTOM_ENDPOINT", "https://storage.apis-example.goog/storage/v1/")
		t.Setenv("GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT", "https://storage.apis-example.goog/storage/v1/")
		cmd, err := initCommand(ctx, "opentelemetry-ops-e2e", Options{UniverseDomain: "GOOGLEAPIS.COM"})
		require.NoError(t, err)
		assert.Equal(t, []string{
			"tofu", "init", "-input=false", "-reconfigure",
			"-backend-config=bucket=opentelemetry-ops-e2e-e2e-tfstate",
		}, cmd.Args)
		require.NotNil(t, cmd.Env)
		for _, kv := range cmd.Env {
			assert.False(t, strings.HasPrefix(kv, "GOOGLE_CLOUD_UNIVERSE_DOMAIN="), "stale GOOGLE_CLOUD_UNIVERSE_DOMAIN must be stripped")
			assert.False(t, strings.HasPrefix(kv, "GOOGLE_BACKEND_UNIVERSE_DOMAIN="), "stale GOOGLE_BACKEND_UNIVERSE_DOMAIN must be stripped")
			assert.False(t, strings.HasPrefix(kv, "GOOGLE_STORAGE_CUSTOM_ENDPOINT="), "stale GOOGLE_STORAGE_CUSTOM_ENDPOINT must be stripped")
			assert.False(t, strings.HasPrefix(kv, "GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT="), "stale GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT must be stripped")
		}
	})

	t.Run("invalid universe domain rejected", func(t *testing.T) {
		overlongLabel := strings.Repeat("a", 64) + ".goog"
		overlongDomain := strings.Repeat("a.", 127) + "goog"
		for _, bad := range []string{
			"https://apis-example.goog",
			"apis-example.goog/v1",
			"apis-example.goog:443",
			"bad domain",
			"nodot",
			"127.0.0.1",
			"apis-example.123",
			overlongLabel,
			overlongDomain,
		} {
			_, err := initCommand(ctx, "opentelemetry-ops-e2e", Options{UniverseDomain: bad})
			require.Error(t, err, "expected error for universe domain %q", bad)
		}
	})

	t.Run("custom universe sets sanitized bucket, universe_domain, custom storage endpoint, and env", func(t *testing.T) {
		t.Setenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN", "googleapis.com")
		cmd, err := initCommand(ctx, "example-org:collector-e2e", Options{
			UniverseDomain: "apis-example.goog",
		})
		require.NoError(t, err)
		assert.Equal(t, []string{
			"tofu", "init", "-input=false", "-reconfigure",
			"-backend-config=bucket=example-org-collector-e2e-e2e-tfstate",
			"-backend-config=universe_domain=apis-example.goog",
			"-backend-config=storage_custom_endpoint=https://storage.apis-example.goog/storage/v1/",
		}, cmd.Args)

		udCount := 0
		foundCustom := false
		for _, kv := range cmd.Env {
			if strings.HasPrefix(kv, "GOOGLE_CLOUD_UNIVERSE_DOMAIN=") {
				udCount++
				if kv == "GOOGLE_CLOUD_UNIVERSE_DOMAIN=apis-example.goog" {
					foundCustom = true
				}
			}
		}
		assert.Equal(t, 1, udCount, "GOOGLE_CLOUD_UNIVERSE_DOMAIN should appear exactly once")
		assert.True(t, foundCustom)
	})
}

func TestTfVarMapToArgsDeterministic(t *testing.T) {
	got := tfVarMapToArgs("example-org:collector-e2e", map[string]string{
		"project_id":      "ignored-duplicate",
		"zone":            "u-us-east1-b",
		"region":          "u-us-east1",
		"universe_domain": "apis-example.goog",
	})
	assert.Equal(t, []string{
		"-var=project_id=example-org:collector-e2e",
		"-var=region=u-us-east1",
		"-var=universe_domain=apis-example.goog",
		"-var=zone=u-us-east1-b",
	}, got)
}

func TestWorkspaceHasKubernetesResources(t *testing.T) {
	assert.False(t, workspaceHasKubernetesResources(""))
	assert.False(t, workspaceHasKubernetesResources("google_compute_instance.default\n"))
	assert.False(t, workspaceHasKubernetesResources("google_cloud_run_service.default\nmodule.pubsub.google_pubsub_topic.request\n"))
	assert.True(t, workspaceHasKubernetesResources("kubernetes_pod.collector\n"))
	assert.True(t, workspaceHasKubernetesResources("kubernetes_namespace_v1.namespace[0]\nkubernetes_manifest.collector\n"))
	assert.True(t, workspaceHasKubernetesResources("module.workloads.kubernetes_deployment.collector\n"))
}

func TestSetupCleanupAndApplyPersistentWithFakeTofu(t *testing.T) {
	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "tofu_invocations.log")
	stateListFile := filepath.Join(tmpDir, "fake_state_list.txt")
	binDir := filepath.Join(tmpDir, "bin")
	require.NoError(t, os.MkdirAll(binDir, 0o755))

	fakeTofu := filepath.Join(binDir, "tofu")
	script := `#!/bin/sh
echo "DIR=$(pwd) UD=${GOOGLE_CLOUD_UNIVERSE_DOMAIN:-} ARGS=$*" >> "` + logFile + `"
if [ "$1" = "output" ] && [ "$2" = "-json" ]; then
  echo '{}'
elif [ "$1" = "state" ] && [ "$2" = "list" ]; then
  if [ -f "` + stateListFile + `" ]; then
    cat "` + stateListFile + `"
  fi
fi
exit 0
`
	require.NoError(t, os.WriteFile(fakeTofu, []byte(script), 0o755))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tfDir := filepath.Join(tmpDir, "tf", "gce-collector")
	destroyDir := filepath.Join(tmpDir, "tf", "destroy")
	require.NoError(t, os.MkdirAll(tfDir, 0o755))
	require.NoError(t, os.MkdirAll(destroyDir, 0o755))

	var buf bytes.Buffer
	logger := log.New(&buf, "", 0)

	_, err := SetupTfWithOptions(
		context.Background(),
		"example-org:collector-e2e",
		"run123",
		tfDir,
		map[string]string{
			"image":           "docker.pkg-example.goog/example-org/cloud-ops-agents-artifacts/opentelemetry-collector/otelcol-google:0.166.0",
			"region":          "u-us-east1",
			"universe_domain": "apis-example.goog",
		},
		Options{UniverseDomain: "apis-example.goog"},
		logger,
	)
	require.NoError(t, err)

	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 4, "expected init, workspace new, apply, output")

	// init must NOT contain -var flags and MUST set sanitized bucket, universe_domain, custom storage endpoint, and env
	assert.Contains(t, lines[0], "UD=apis-example.goog")
	assert.Contains(t, lines[0], "-backend-config=bucket=example-org-collector-e2e-e2e-tfstate")
	assert.Contains(t, lines[0], "-backend-config=universe_domain=apis-example.goog")
	assert.Contains(t, lines[0], "-backend-config=storage_custom_endpoint=https://storage.apis-example.goog/storage/v1/")
	assert.NotContains(t, lines[0], "-var=")
	assert.Contains(t, lines[1], "ARGS=workspace new run123")
	assert.Contains(t, lines[2], "ARGS=apply -input=false -auto-approve -var=project_id=example-org:collector-e2e")
	assert.Contains(t, lines[2], "-var=universe_domain=apis-example.goog")
	assert.Contains(t, lines[3], "ARGS=output -json")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"bucket":"example-org-collector-e2e-e2e-tfstate","name":"terraform/state/run123.tfstate"}`)
	}))
	defer srv.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", srv.URL)

	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tmpDir))
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// Case 1: GKE workspace (state contains kubernetes_pod.collector) keeps kubernetes provider enabled.
	require.NoError(t, os.WriteFile(logFile, nil, 0o644))
	require.NoError(t, os.WriteFile(stateListFile, []byte("kubernetes_pod.collector\n"), 0o644))
	err = CleanupTfWithOptions(
		context.Background(),
		"example-org:collector-e2e",
		"run123",
		map[string]string{
			"region":               "u-us-east1",
			"universe_domain":      "apis-example.goog",
			"gke_cluster_name":     "collector-autopilot",
			"gke_cluster_location": "u-us-east1",
		},
		Options{UniverseDomain: "apis-example.goog"},
		logger,
	)
	require.NoError(t, err)

	raw, err = os.ReadFile(logFile)
	require.NoError(t, err)
	cLines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, cLines, 6, "expected init, workspace select, state list, destroy, workspace select default, workspace delete")
	for i, line := range cLines {
		assert.Contains(t, line, "UD=apis-example.goog", "cleanup step %d must carry universe env", i)
	}
	assert.Contains(t, cLines[0], "-backend-config=universe_domain=apis-example.goog")
	assert.Contains(t, cLines[1], "ARGS=workspace select run123")
	assert.Contains(t, cLines[2], "ARGS=state list")
	assert.Contains(t, cLines[3], "ARGS=destroy -input=false -auto-approve -var=project_id=example-org:collector-e2e")
	assert.Contains(t, cLines[3], "-var=gke_cluster_name=collector-autopilot")
	assert.Contains(t, cLines[3], "-var=universe_domain=apis-example.goog")
	assert.NotContains(t, cLines[3], "enable_kubernetes_provider=false")
	assert.Contains(t, cLines[4], "ARGS=workspace select default")
	assert.Contains(t, cLines[5], "ARGS=workspace delete run123")

	// Case 2: GCE-only workspace (no kubernetes_* resources) disables kubernetes provider lookup
	// during destroy AND legacy CleanupTf auto-propagates GOOGLE_CLOUD_UNIVERSE_DOMAIN into -var=universe_domain.
	require.NoError(t, os.WriteFile(logFile, nil, 0o644))
	require.NoError(t, os.WriteFile(stateListFile, []byte("google_compute_instance.default\n"), 0o644))
	t.Setenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN", "apis-example.goog")
	err = CleanupTf(context.Background(), "example-org:collector-e2e", "run123", logger)
	require.NoError(t, err)

	raw, err = os.ReadFile(logFile)
	require.NoError(t, err)
	gceLines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, gceLines, 6)
	assert.Contains(t, gceLines[3], "-var=enable_kubernetes_provider=false")
	assert.Contains(t, gceLines[3], "-var=universe_domain=apis-example.goog")

	// Verify applyPersistent uses persistentDir (not hardcoded tf/persistent) on all steps.
	require.NoError(t, os.WriteFile(logFile, nil, 0o644))
	persistentDir := filepath.Join(tmpDir, "tf", "persistent-collector")
	require.NoError(t, os.MkdirAll(persistentDir, 0o755))

	err = applyPersistent(
		context.Background(),
		"example-org:collector-e2e",
		true,
		map[string]string{"region": "u-us-east1", "universe_domain": "apis-example.goog"},
		Options{UniverseDomain: "apis-example.goog"},
		logger,
		persistentDir,
	)
	require.NoError(t, err)

	raw, err = os.ReadFile(logFile)
	require.NoError(t, err)
	pLines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, pLines, 3)
	for i, line := range pLines {
		assert.Contains(t, line, "DIR="+persistentDir, "step %d must run in persistentDir", i)
		assert.Contains(t, line, "UD=apis-example.goog")
	}
	assert.Contains(t, pLines[2], "-var=region=u-us-east1")
	assert.Contains(t, pLines[2], "-var=universe_domain=apis-example.goog")
	assert.Contains(t, pLines[2], "-auto-approve")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestStorageClientRoutesUniverseDomainHost(t *testing.T) {
	t.Setenv("STORAGE_EMULATOR_HOST", "")
	t.Setenv("GOOGLE_API_USE_MTLS_ENDPOINT", "never")

	for _, tc := range []struct {
		universeDomain string
		wantHost       string
	}{
		{universeDomain: "apis-example.goog", wantHost: "storage.apis-example.goog"},
		{universeDomain: "googleapis.com", wantHost: "storage.googleapis.com"},
	} {
		t.Run(tc.universeDomain, func(t *testing.T) {
			var seenHost string
			errStop := errors.New("intercepted http")
			hc := &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					seenHost = req.URL.Host
					return nil, errStop
				}),
			}

			client, err := newStorageClient(
				context.Background(),
				tc.universeDomain,
				option.WithHTTPClient(hc),
			)
			require.NoError(t, err)
			defer client.Close()

			_, err = client.Bucket("example-org-collector-e2e-e2e-tfstate").Object("terraform/state/run1.tfstate").Attrs(context.Background())
			require.Error(t, err)
			assert.Equal(t, tc.wantHost, seenHost)
		})
	}
}
