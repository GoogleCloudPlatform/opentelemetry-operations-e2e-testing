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
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/logging"
	loggingpb "cloud.google.com/go/logging/apiv2/loggingpb"
	"cloud.google.com/go/logging/logadmin"
	monitoring "cloud.google.com/go/monitoring/apiv3/v2"
	monitoringpb "cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
	"github.com/GoogleCloudPlatform/opentelemetry-operations-e2e-testing/e2etesting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/cloudtrace/v1"
	"google.golang.org/api/option"
	monitoredrespb "google.golang.org/genproto/googleapis/api/monitoredres"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCollectorClientsResolveUniverseDomainEndpoints(t *testing.T) {
	t.Setenv("GOOGLE_API_USE_MTLS_ENDPOINT", "never")

	t.Run("logadmin dials logging.<universe_domain>:443", func(t *testing.T) {
		for _, tc := range []struct {
			universeDomain string
			wantTarget     string
		}{
			{universeDomain: "apis-example.goog", wantTarget: "logging.apis-example.goog:443"},
			{universeDomain: " APIS-EXAMPLE.GOOG ", wantTarget: "logging.apis-example.goog:443"},
			{universeDomain: "googleapis.com", wantTarget: "logging.googleapis.com:443"},
			{universeDomain: " GOOGLEAPIS.COM ", wantTarget: "logging.googleapis.com:443"},
		} {
			t.Run(tc.universeDomain, func(t *testing.T) {
				var mu sync.Mutex
				var dialed []string
				errStop := errors.New("intercepted dial")

				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()

				opts := append(
					collectorClientOptions(tc.universeDomain),
					option.WithoutAuthentication(),
					option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
					option.WithGRPCDialOption(grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
						mu.Lock()
						dialed = append(dialed, addr)
						mu.Unlock()
						cancel()
						return nil, errStop
					})),
				)

				client, err := logadmin.NewClient(ctx, "example-org:collector-e2e", opts...)
				require.NoError(t, err)
				defer client.Close()

				// Trigger an actual RPC dial attempt (fast-fails via errStop).
				_, _ = client.Entries(ctx, logadmin.Filter(`resource.type="gce_instance"`)).Next()

				mu.Lock()
				defer mu.Unlock()
				require.NotEmpty(t, dialed, "expected logadmin client to attempt a dial")
				assert.Equal(t, tc.wantTarget, dialed[0])
			})
		}
	})

	t.Run("monitoring dials monitoring.<universe_domain>:443", func(t *testing.T) {
		for _, tc := range []struct {
			universeDomain string
			wantTarget     string
		}{
			{universeDomain: "apis-example.goog", wantTarget: "monitoring.apis-example.goog:443"},
			{universeDomain: "googleapis.com", wantTarget: "monitoring.googleapis.com:443"},
		} {
			t.Run(tc.universeDomain, func(t *testing.T) {
				var mu sync.Mutex
				var dialed []string
				errStop := errors.New("intercepted dial")

				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()

				opts := append(
					collectorClientOptions(tc.universeDomain),
					option.WithoutAuthentication(),
					option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
					option.WithGRPCDialOption(grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
						mu.Lock()
						dialed = append(dialed, addr)
						mu.Unlock()
						cancel()
						return nil, errStop
					})),
				)

				client, err := monitoring.NewMetricClient(ctx, opts...)
				require.NoError(t, err)
				defer client.Close()

				_, _ = client.ListTimeSeries(ctx, &monitoringpb.ListTimeSeriesRequest{
					Name: "projects/example-org:collector-e2e",
				}).Next()

				mu.Lock()
				defer mu.Unlock()
				require.NotEmpty(t, dialed, "expected monitoring client to attempt a dial")
				assert.Equal(t, tc.wantTarget, dialed[0])
			})
		}
	})

	t.Run("cloudtrace targets https://cloudtrace.<universe_domain>/", func(t *testing.T) {
		for _, tc := range []struct {
			universeDomain string
			wantHost       string
		}{
			{universeDomain: "apis-example.goog", wantHost: "cloudtrace.apis-example.goog"},
			{universeDomain: "googleapis.com", wantHost: "cloudtrace.googleapis.com"},
		} {
			t.Run(tc.universeDomain, func(t *testing.T) {
				var seenHost string
				errStop := errors.New("intercepted http")
				httpClient := &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						seenHost = req.URL.Host
						return nil, errStop
					}),
				}

				opts := append(
					collectorClientOptions(tc.universeDomain),
					option.WithHTTPClient(httpClient),
				)
				svc, err := cloudtrace.NewService(context.Background(), opts...)
				require.NoError(t, err)

				_, err = svc.Projects.Traces.List("example-org:collector-e2e").Do()
				require.Error(t, err)
				assert.Equal(t, tc.wantHost, seenHost)
			})
		}
	})
}

func TestBuildCollectorTfVars(t *testing.T) {
	t.Run("custom universe GCE defaults keep all signals enabled and only forward GCE service account", func(t *testing.T) {
		a := &e2etesting.Args{
			UniverseDomain:    "apis-example.goog",
			Region:            "u-us-east1",
			Zone:              "u-us-east1-b",
			GceMachineType:    "c3-standard-4",
			SourceImage:       "projects/example-org:cos-cloud/global/images/family/cos-stable",
			BootDiskType:      "hyperdisk-balanced",
			GceServiceAccount: "collector-sa@collector-e2e.example-org.iam.gserviceaccount.com",
			K8sServiceAccount: "collector-ksa",
			DockerRegistry:    "docker.pkg-example.goog",
		}
		vars, err := buildCollectorTfVars(a, "docker.pkg-example.goog/example-org/cloud-ops-agents-artifacts/opentelemetry-collector/otelcol-google:0.166.0", targetGCE)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{
			"region":                "u-us-east1",
			"zone":                  "u-us-east1-b",
			"universe_domain":       "apis-example.goog",
			"image":                 "docker.pkg-example.goog/example-org/cloud-ops-agents-artifacts/opentelemetry-collector/otelcol-google:0.166.0",
			"enable_logs":           "true",
			"enable_metrics":        "true",
			"enable_traces":         "true",
			"machine_type":          "c3-standard-4",
			"source_image":          "projects/example-org:cos-cloud/global/images/family/cos-stable",
			"boot_disk_type":        "hyperdisk-balanced",
			"service_account_email": "collector-sa@collector-e2e.example-org.iam.gserviceaccount.com",
			"docker_registry":       "docker.pkg-example.goog",
		}, vars)
		assert.NotContains(t, vars, "k8s_service_account_name")
		assert.NotContains(t, vars, "enable_location_workaround")
	})

	t.Run("custom universe GCE forwards opt-in enable_location_workaround and explicit signal skips", func(t *testing.T) {
		a := &e2etesting.Args{
			UniverseDomain:           "apis-example.goog",
			Region:                   "u-us-east1",
			MetricsMode:              e2etesting.SignalModeWarn,
			TracesMode:               e2etesting.SignalModeSkip,
			EnableLocationWorkaround: true,
		}
		vars, err := buildCollectorTfVars(a, "docker.pkg-example.goog/img:0.166.0", targetGCE)
		require.NoError(t, err)
		assert.Equal(t, "true", vars["enable_logs"])
		assert.Equal(t, "true", vars["enable_metrics"])
		assert.Equal(t, "false", vars["enable_traces"])
		assert.Equal(t, "true", vars["enable_location_workaround"])
	})

	t.Run("custom universe GKE logs-only uses k8s_service_account_name and k8s_namespace and omits GCE-only vars", func(t *testing.T) {
		a := &e2etesting.Args{
			UniverseDomain:    "apis-example.goog",
			Region:            "u-us-east1",
			MetricsMode:       e2etesting.SignalModeSkip,
			TracesMode:        e2etesting.SignalModeSkip,
			GceMachineType:    "c3-standard-4",
			SourceImage:       "projects/example-org:cos-cloud/global/images/family/cos-stable",
			BootDiskType:      "hyperdisk-balanced",
			GceServiceAccount: "collector-sa@collector-e2e.example-org.iam.gserviceaccount.com",
			K8sServiceAccount: "collector-ksa",
			K8sNamespace:      "collector-e2e",
			DockerRegistry:    "docker.pkg-example.goog",
		}
		vars, err := buildCollectorTfVars(a, "docker.pkg-example.goog/img:0.166.0", targetGKE)
		require.NoError(t, err)
		assert.Equal(t, "false", vars["enable_metrics"])
		assert.Equal(t, "false", vars["enable_traces"])
		assert.Equal(t, "true", vars["enable_logs"])
		assert.Equal(t, "collector-ksa", vars["k8s_service_account_name"])
		assert.Equal(t, "collector-e2e", vars["k8s_namespace"])
		assert.NotContains(t, vars, "machine_type")
		assert.NotContains(t, vars, "source_image")
		assert.NotContains(t, vars, "boot_disk_type")
		assert.NotContains(t, vars, "service_account_email")
		assert.NotContains(t, vars, "docker_registry")
		assert.NotContains(t, vars, "enable_location_workaround")
	})

	t.Run("custom universe GCE ARM forwards docker_registry", func(t *testing.T) {
		a := &e2etesting.Args{
			UniverseDomain: "apis-example.goog",
			Region:         "u-us-east1",
			DockerRegistry: "docker.pkg-example.goog",
		}
		vars, err := buildCollectorTfVars(a, "docker.pkg-example.goog/img:0.166.0", targetGCEArm)
		require.NoError(t, err)
		assert.Equal(t, "docker.pkg-example.goog", vars["docker_registry"])
	})

	t.Run("default universe keeps all three signals enabled", func(t *testing.T) {
		a := &e2etesting.Args{}
		vars, err := buildCollectorTfVars(a, "us-docker.pkg.dev/proj/repo/img:latest", targetCloudRun)
		require.NoError(t, err)
		assert.Equal(t, "googleapis.com", vars["universe_domain"])
		assert.Equal(t, "us-central1", vars["region"])
		assert.Equal(t, "true", vars["enable_logs"])
		assert.Equal(t, "true", vars["enable_metrics"])
		assert.Equal(t, "true", vars["enable_traces"])
	})
}

func TestGceCollectorArmZonesForArgs(t *testing.T) {
	assert.Equal(t, gceCollectorArmZones, gceCollectorArmZonesForArgs(&e2etesting.Args{}))
	assert.Equal(t, gceCollectorArmZones, gceCollectorArmZonesForArgs(&e2etesting.Args{Region: e2etesting.DefaultRegion}))
	assert.Equal(t, []string{"europe-west1-a"}, gceCollectorArmZonesForArgs(&e2etesting.Args{Region: "europe-west1"}))
	assert.Equal(t, []string{"us-central1-c"}, gceCollectorArmZonesForArgs(&e2etesting.Args{Zone: "us-central1-c"}))
	assert.Equal(t, []string{"u-us-east1-a"}, gceCollectorArmZonesForArgs(&e2etesting.Args{
		UniverseDomain: "apis-example.goog",
		Region:         "u-us-east1",
	}))
	assert.Equal(t, []string{"u-us-east1-b"}, gceCollectorArmZonesForArgs(&e2etesting.Args{
		UniverseDomain: "apis-example.goog",
		Region:         "u-us-east1",
		Zone:           "u-us-east1-b",
	}))
}

func TestValidateCustomUniverseResourceLocation(t *testing.T) {
	tests := []struct {
		name    string
		resType string
		res     *monitoredrespb.MonitoredResource
		wantErr bool
	}{
		{
			name:    "valid GCE custom-universe zone",
			resType: "gce_instance",
			res:     &monitoredrespb.MonitoredResource{Type: "gce_instance", Labels: map[string]string{"zone": "u-us-east1-b"}},
		},
		{
			name:    "valid GCE multi-word custom-universe zone",
			resType: "gce_instance",
			res:     &monitoredrespb.MonitoredResource{Type: "gce_instance", Labels: map[string]string{"zone": "u-germany-northeast1-a"}},
		},
		{
			name:    "truncated GCE zone rejected",
			resType: "gce_instance",
			res:     &monitoredrespb.MonitoredResource{Type: "gce_instance", Labels: map[string]string{"zone": "u-us"}},
			wantErr: true,
		},
		{
			name:    "2-hyphen region in GCE zone rejected",
			resType: "gce_instance",
			res:     &monitoredrespb.MonitoredResource{Type: "gce_instance", Labels: map[string]string{"zone": "u-us-east1"}},
			wantErr: true,
		},
		{
			name:    "valid regional GKE custom-universe location",
			resType: "k8s_container",
			res:     &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "u-us-east1"}},
		},
		{
			name:    "valid zonal GKE custom-universe location",
			resType: "k8s_container",
			res:     &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "u-us-east1-b"}},
		},
		{
			name:    "valid suffixed GKE custom-universe location",
			resType: "k8s_container",
			res:     &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "u-france-east1q"}},
		},
		{
			name:    "global GKE location rejected",
			resType: "k8s_container",
			res:     &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "global"}},
			wantErr: true,
		},
		{
			name:    "truncated GKE location rejected",
			resType: "k8s_container",
			res:     &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "u-us"}},
			wantErr: true,
		},
		{
			name:    "nil MonitoredResource rejected",
			resType: "gce_instance",
			res:     nil,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCustomUniverseResourceLocation(tc.resType, tc.res)
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestEffectiveRepresentativeMetric(t *testing.T) {
	assert.Equal(t, defaultRepresentativeMetric, effectiveRepresentativeMetric(&e2etesting.Args{}))
	assert.Equal(t, "prometheus.googleapis.com/up/gauge", effectiveRepresentativeMetric(&e2etesting.Args{
		RepresentativeMetric: "  prometheus.googleapis.com/up/gauge  ",
	}))
}

func TestBuildFiltersQuoteHyphenatedRunIDs(t *testing.T) {
	runID := "12345678-abcd-ef01-2345-6789abcdef01"

	mf := buildMetricsFilter(defaultRepresentativeMetric, "gce_instance", "otelcol_google_e2e", runID)
	assert.Equal(
		t,
		`metric.type = "workload.googleapis.com/otelcol_exporter_sent_metric_points" AND resource.type = "gce_instance" AND metric.labels.otelcol_google_e2e = "12345678-abcd-ef01-2345-6789abcdef01"`,
		mf,
	)

	since := time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC)
	lf := buildLoggingFilter("k8s_container", "otelcol_google_e2e", runID, since)
	assert.Equal(
		t,
		`resource.type="k8s_container" AND labels.otelcol_google_e2e="12345678-abcd-ef01-2345-6789abcdef01" AND timestamp > "2026-12-02T18:00:00Z"`,
		lf,
	)
}

type fakeSignalReporter struct {
	fatalMsg string
	skipMsg  string
}

func (f *fakeSignalReporter) Helper() {}
func (f *fakeSignalReporter) Fatalf(format string, args ...any) {
	f.fatalMsg = fmt.Sprintf(format, args...)
}
func (f *fakeSignalReporter) Skipf(format string, args ...any) {
	f.skipMsg = fmt.Sprintf(format, args...)
}

func TestVerifySignalGatingAndRetries(t *testing.T) {
	ctx := context.Background()

	t.Run("metrics retries NOT_FOUND in required mode and passes on attempt 2", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		attempts := 0
		got := verifyMetrics(ctx, rep, e2etesting.SignalModeRequired, true, "gce_instance", defaultRepresentativeMetric, 0, func(context.Context) ([]*monitoringpb.TimeSeries, error) {
			attempts++
			if attempts == 1 {
				return nil, status.Error(codes.NotFound, "metric descriptor not ready")
			}
			return []*monitoringpb.TimeSeries{{
				Resource: &monitoredrespb.MonitoredResource{Type: "gce_instance", Labels: map[string]string{"zone": "u-us-east1-b"}},
			}}, nil
		})
		require.NotNil(t, got)
		assert.Equal(t, 2, attempts)
		assert.Empty(t, rep.fatalMsg)
		assert.Empty(t, rep.skipMsg)
	})

	t.Run("metrics warn mode skips non-fatally when backend returns no points", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		attempts := 0
		got := verifyMetrics(ctx, rep, e2etesting.SignalModeWarn, true, "gce_instance", defaultRepresentativeMetric, 0, func(context.Context) ([]*monitoringpb.TimeSeries, error) {
			attempts++
			return nil, nil
		})
		assert.Nil(t, got)
		assert.Equal(t, queryMaxAttempts, attempts)
		assert.Empty(t, rep.fatalMsg)
		assert.Contains(t, rep.skipMsg, "Non-fatal in warn mode")
	})

	t.Run("metrics required mode rejects truncated custom-universe location", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		got := verifyMetrics(ctx, rep, e2etesting.SignalModeRequired, true, "k8s_container", defaultRepresentativeMetric, 0, func(context.Context) ([]*monitoringpb.TimeSeries, error) {
			return []*monitoringpb.TimeSeries{{
				Resource: &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "u-us"}},
			}}, nil
		})
		assert.Nil(t, got)
		assert.Contains(t, rep.fatalMsg, "malformed/truncated custom-universe location")
		assert.Empty(t, rep.skipMsg)
	})

	t.Run("metrics warn mode fails fatally when returned series has truncated custom-universe location", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		got := verifyMetrics(ctx, rep, e2etesting.SignalModeWarn, true, "k8s_container", defaultRepresentativeMetric, 0, func(context.Context) ([]*monitoringpb.TimeSeries, error) {
			return []*monitoringpb.TimeSeries{{
				Resource: &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "u-us"}},
			}}, nil
		})
		assert.Nil(t, got)
		assert.Contains(t, rep.fatalMsg, "malformed/truncated custom-universe location")
		assert.Empty(t, rep.skipMsg)
	})

	t.Run("logging required mode validates intact custom-universe k8s_container location", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		got := verifyLogging(ctx, rep, e2etesting.SignalModeRequired, true, "k8s_container", "filter", 0, func(context.Context) (*logging.Entry, error) {
			return &logging.Entry{
				Resource: &monitoredrespb.MonitoredResource{Type: "k8s_container", Labels: map[string]string{"location": "u-us-east1"}},
			}, nil
		})
		require.NotNil(t, got)
		assert.Empty(t, rep.fatalMsg)
		assert.Empty(t, rep.skipMsg)
	})

	t.Run("logging required mode fails on truncated custom-universe gce_instance zone", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		got := verifyLogging(ctx, rep, e2etesting.SignalModeRequired, true, "gce_instance", "filter", 0, func(context.Context) (*logging.Entry, error) {
			return &logging.Entry{
				Resource: &monitoredrespb.MonitoredResource{Type: "gce_instance", Labels: map[string]string{"zone": "u-us"}},
			}, nil
		})
		assert.Nil(t, got)
		assert.Contains(t, rep.fatalMsg, "malformed/truncated custom-universe zone")
		assert.Empty(t, rep.skipMsg)
	})

	t.Run("logging warn mode fails fatally when returned entry has truncated custom-universe zone", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		got := verifyLogging(ctx, rep, e2etesting.SignalModeWarn, true, "gce_instance", "filter", 0, func(context.Context) (*logging.Entry, error) {
			return &logging.Entry{
				Resource: &monitoredrespb.MonitoredResource{Type: "gce_instance", Labels: map[string]string{"zone": "u-us"}},
			}, nil
		})
		assert.Nil(t, got)
		assert.Contains(t, rep.fatalMsg, "malformed/truncated custom-universe zone")
		assert.Empty(t, rep.skipMsg)
	})

	t.Run("traces skip mode skips without calling backend", func(t *testing.T) {
		rep := &fakeSignalReporter{}
		called := false
		count := verifyTraces(rep, e2etesting.SignalModeSkip, "otelcol_google_e2e:run1", func() (int, error) {
			called = true
			return 1, nil
		})
		assert.Equal(t, 0, count)
		assert.False(t, called)
		assert.Contains(t, rep.skipMsg, "Skipping TestTraces")
	})
}

type captureLogServer struct {
	loggingpb.UnimplementedLoggingServiceV2Server
	mu      sync.Mutex
	gotReq  *loggingpb.ListLogEntriesRequest
	gotAuth string
}

func (s *captureLogServer) ListLogEntries(ctx context.Context, req *loggingpb.ListLogEntriesRequest) (*loggingpb.ListLogEntriesResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gotReq = req
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		s.gotAuth = strings.Join(md.Get("authorization"), ",")
	}
	return &loggingpb.ListLogEntriesResponse{}, nil
}

type captureMonServer struct {
	monitoringpb.UnimplementedMetricServiceServer
	mu      sync.Mutex
	gotReq  *monitoringpb.ListTimeSeriesRequest
	gotAuth string
}

func (s *captureMonServer) ListTimeSeries(ctx context.Context, req *monitoringpb.ListTimeSeriesRequest) (*monitoringpb.ListTimeSeriesResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gotReq = req
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		s.gotAuth = strings.Join(md.Get("authorization"), ",")
	}
	return &monitoringpb.ListTimeSeriesResponse{}, nil
}

func testServiceAccountJSON(t *testing.T, universeDomain string) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	payload, err := json.Marshal(map[string]string{
		"type":            "service_account",
		"project_id":      "example-org:collector-e2e",
		"private_key_id":  "test-kid",
		"private_key":     string(keyPEM),
		"client_email":    "collector-sa@collector-e2e.example-org.iam.gserviceaccount.com",
		"client_id":       "1234567890",
		"token_uri":       "https://oauth2." + universeDomain + "/token",
		"universe_domain": universeDomain,
	})
	require.NoError(t, err)
	return payload
}

func TestCollectorClientsWithCustomUniverseCredentialsAndValidation(t *testing.T) {
	t.Setenv("GOOGLE_API_USE_MTLS_ENDPOINT", "never")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	logSrv := &captureLogServer{}
	monSrv := &captureMonServer{}
	gs := grpc.NewServer()
	loggingpb.RegisterLoggingServiceV2Server(gs, logSrv)
	monitoringpb.RegisterMetricServiceServer(gs, monSrv)
	go gs.Serve(ln)
	defer gs.Stop()

	customSA := testServiceAccountJSON(t, "apis-example.goog")
	defaultSA := testServiceAccountJSON(t, "googleapis.com")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("logadmin authenticates with custom-universe SA and preserves colon project in ResourceNames", func(t *testing.T) {
		var dialed string
		opts := append(
			collectorClientOptions("apis-example.goog"),
			option.WithCredentialsJSON(customSA),
			option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
			option.WithGRPCDialOption(grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
				dialed = addr
				return net.Dial("tcp", ln.Addr().String())
			})),
		)
		client, err := logadmin.NewClient(ctx, "example-org:collector-e2e", opts...)
		require.NoError(t, err)
		defer client.Close()

		_, _ = client.Entries(ctx, logadmin.Filter(`resource.type="gce_instance"`)).Next()
		assert.Equal(t, "logging.apis-example.goog:443", dialed)
		logSrv.mu.Lock()
		defer logSrv.mu.Unlock()
		require.NotNil(t, logSrv.gotReq)
		assert.Equal(t, []string{"projects/example-org:collector-e2e"}, logSrv.gotReq.GetResourceNames())
		assert.True(t, strings.HasPrefix(logSrv.gotAuth, "Bearer "), "expected Bearer JWT header on custom-universe logadmin RPC")
	})

	t.Run("logadmin rejects mismatched default-universe credentials when targeting custom universe", func(t *testing.T) {
		opts := append(
			collectorClientOptions("apis-example.goog"),
			option.WithCredentialsJSON(defaultSA),
			option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
			option.WithGRPCDialOption(grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
				return net.Dial("tcp", ln.Addr().String())
			})),
		)
		client, err := logadmin.NewClient(ctx, "example-org:collector-e2e", opts...)
		if err == nil {
			defer client.Close()
			_, err = client.Entries(ctx, logadmin.Filter(`resource.type="gce_instance"`)).Next()
		}
		require.Error(t, err)
		assert.Contains(t, err.Error(), "universe domain")
	})

	t.Run("monitoring authenticates with custom-universe SA and preserves colon project in Name", func(t *testing.T) {
		var dialed string
		opts := append(
			collectorClientOptions("apis-example.goog"),
			option.WithCredentialsJSON(customSA),
			option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
			option.WithGRPCDialOption(grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
				dialed = addr
				return net.Dial("tcp", ln.Addr().String())
			})),
		)
		client, err := monitoring.NewMetricClient(ctx, opts...)
		require.NoError(t, err)
		defer client.Close()

		_, _ = client.ListTimeSeries(ctx, &monitoringpb.ListTimeSeriesRequest{
			Name:   "projects/example-org:collector-e2e",
			Filter: buildMetricsFilter(defaultRepresentativeMetric, "gce_instance", "otelcol_google_e2e", "run-1"),
		}).Next()
		assert.Equal(t, "monitoring.apis-example.goog:443", dialed)
		monSrv.mu.Lock()
		defer monSrv.mu.Unlock()
		require.NotNil(t, monSrv.gotReq)
		assert.Equal(t, "projects/example-org:collector-e2e", monSrv.gotReq.GetName())
		assert.True(t, strings.HasPrefix(monSrv.gotAuth, "Bearer "), "expected Bearer JWT header on custom-universe monitoring RPC")
	})

	t.Run("logadmin and monitoring authenticate with custom-universe external_account WIF ADC", func(t *testing.T) {
		var mu sync.Mutex
		var stsHits, iamHits int
		authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.URL.Path == "/v1/token":
				stsHits++
				_, _ = w.Write([]byte(`{"access_token":"sts-token-1","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":3600}`))
			case strings.HasSuffix(r.URL.Path, ":generateAccessToken"):
				iamHits++
				_, _ = w.Write([]byte(`{"accessToken":"wif-impersonated-token","expireTime":"2099-01-01T00:00:00Z"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer authSrv.Close()

		jwtPath := filepath.Join(t.TempDir(), "subject_token.jwt")
		require.NoError(t, os.WriteFile(jwtPath, []byte("header.payload.signature"), 0o600))
		wifADC, err := json.Marshal(map[string]any{
			"universe_domain":                   "apis-example.goog",
			"type":                              "external_account",
			"audience":                          "//iam.googleapis.com/projects/123456789/locations/global/workloadIdentityPools/pool/providers/provider",
			"subject_token_type":                "urn:ietf:params:oauth:token-type:jwt",
			"token_url":                         authSrv.URL + "/v1/token",
			"service_account_impersonation_url": authSrv.URL + "/v1/projects/-/serviceAccounts/runner@example-sa.example-org.iam.gserviceaccount.com:generateAccessToken",
			"credential_source": map[string]any{
				"file":   jwtPath,
				"format": map[string]string{"type": "text"},
			},
		})
		require.NoError(t, err)

		var logDialed, monDialed string
		logClient, err := logadmin.NewClient(ctx, "example-org:collector-e2e", append(
			collectorClientOptions("apis-example.goog"),
			option.WithCredentialsJSON(wifADC),
			option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
			option.WithGRPCDialOption(grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
				logDialed = addr
				return net.Dial("tcp", ln.Addr().String())
			})),
		)...)
		require.NoError(t, err)
		defer logClient.Close()
		_, _ = logClient.Entries(ctx, logadmin.Filter(`resource.type="gce_instance"`)).Next()
		assert.Equal(t, "logging.apis-example.goog:443", logDialed)

		monClient, err := monitoring.NewMetricClient(ctx, append(
			collectorClientOptions("apis-example.goog"),
			option.WithCredentialsJSON(wifADC),
			option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
			option.WithGRPCDialOption(grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
				monDialed = addr
				return net.Dial("tcp", ln.Addr().String())
			})),
		)...)
		require.NoError(t, err)
		defer monClient.Close()
		_, _ = monClient.ListTimeSeries(ctx, &monitoringpb.ListTimeSeriesRequest{
			Name:   "projects/example-org:collector-e2e",
			Filter: buildMetricsFilter(defaultRepresentativeMetric, "gce_instance", "otelcol_google_e2e", "run-wif"),
		}).Next()
		assert.Equal(t, "monitoring.apis-example.goog:443", monDialed)

		mu.Lock()
		assert.GreaterOrEqual(t, stsHits, 1, "expected WIF STS token exchange")
		assert.GreaterOrEqual(t, iamHits, 1, "expected WIF SA impersonation call")
		mu.Unlock()

		logSrv.mu.Lock()
		assert.Equal(t, "Bearer wif-impersonated-token", logSrv.gotAuth)
		logSrv.mu.Unlock()
		monSrv.mu.Lock()
		assert.Equal(t, "Bearer wif-impersonated-token", monSrv.gotAuth)
		monSrv.mu.Unlock()
	})
}
