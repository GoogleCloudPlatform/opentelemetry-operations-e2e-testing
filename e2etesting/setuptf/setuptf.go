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

package setuptf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/option"
)

const (
	tfPersistentDir          = "tf/persistent"
	tfPersistentCollectorDir = "tf/persistent-collector"
	defaultUniverseDomain    = "googleapis.com"
	tfStateBucketSuffix      = "-e2e-tfstate"
	maxGCSBucketNameLen      = 63
	// Must stay in sync with backend "gcs" prefix in tf/common/main-common.tf.
	tfStatePrefix                            = "terraform/state"
	gcsCheckTimeout                          = 30 * time.Second
	Push                    SubscriptionMode = "push"
	Pull                    SubscriptionMode = "pull"
)

var (
	validGCSBucketRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,61}[a-z0-9]$`)
	validUniverseDomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$`)
)

// Options configures OpenTofu backend and universe settings for multi-universe runs.
type Options struct {
	// TfStateBucket optionally overrides the derived GCS remote state bucket name.
	TfStateBucket string
	// UniverseDomain optionally sets the target Google Cloud universe domain
	// (e.g. "apis-example.goog"). Empty or "googleapis.com" targets the default universe.
	UniverseDomain string
}

// TfStateBucketName resolves a valid GCS bucket name for OpenTofu remote state.
// If override is non-empty, it is validated and returned directly.
// Otherwise, projectID is sanitized so domain-scoped project IDs containing ':'
// (such as "example-org:my-project") produce valid GCS bucket names while
// preserving "<projectID>-e2e-tfstate" unchanged for standard project IDs.
func TfStateBucketName(projectID, override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		if !validGCSBucketRe.MatchString(trimmed) || strings.Contains(trimmed, "..") {
			return "", fmt.Errorf("invalid tfstate bucket override %q: must be 3-63 chars matching %s without consecutive dots", trimmed, validGCSBucketRe.String())
		}
		return trimmed, nil
	}

	raw := strings.TrimSpace(projectID)
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToLower(raw) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	sanitized := strings.Trim(b.String(), "-")
	if sanitized == "" {
		return "", fmt.Errorf("cannot derive tfstate bucket name from project ID %q", projectID)
	}

	if len(sanitized)+len(tfStateBucketSuffix) <= maxGCSBucketNameLen {
		return sanitized + tfStateBucketSuffix, nil
	}

	sum := sha256.Sum256([]byte(raw))
	hashSuffix := fmt.Sprintf("%x", sum)[:8]
	maxPrefixLen := maxGCSBucketNameLen - len(tfStateBucketSuffix) - len(hashSuffix) - 1
	prefix := strings.TrimRight(sanitized[:maxPrefixLen], "-")
	if prefix == "" {
		return hashSuffix + tfStateBucketSuffix, nil
	}
	return fmt.Sprintf("%s-%s%s", prefix, hashSuffix, tfStateBucketSuffix), nil
}

// NormalizeUniverseDomain trims, lowercases, and validates a Google Cloud
// universe domain string. Empty input defaults to "googleapis.com".
func NormalizeUniverseDomain(raw string) (string, error) {
	ud := strings.ToLower(strings.TrimSpace(raw))
	if ud == "" {
		return defaultUniverseDomain, nil
	}
	if len(ud) > 253 || !validUniverseDomainRe.MatchString(ud) {
		return "", fmt.Errorf("invalid universe domain %q: expected a bare DNS domain such as googleapis.com", raw)
	}
	labels := strings.Split(ud, ".")
	for _, label := range labels {
		if len(label) > 63 {
			return "", fmt.Errorf("invalid universe domain %q: DNS label %q exceeds 63 characters", raw, label)
		}
	}
	// Per RFC 3696 section 2, top-level domain labels must not be all-numeric
	// (which also rejects IPv4 address literals such as 127.0.0.1).
	tld := labels[len(labels)-1]
	allDigits := true
	for i := 0; i < len(tld); i++ {
		if tld[i] < '0' || tld[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return "", fmt.Errorf("invalid universe domain %q: top-level domain must not be all-numeric", raw)
	}
	return ud, nil
}

func resolveUniverseDomain(opts Options, tfVars map[string]string) string {
	if ud := strings.ToLower(strings.TrimSpace(opts.UniverseDomain)); ud != "" {
		return ud
	}
	if tfVars != nil {
		if ud := strings.ToLower(strings.TrimSpace(tfVars["universe_domain"])); ud != "" {
			return ud
		}
	}
	if ud := strings.ToLower(strings.TrimSpace(os.Getenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN"))); ud != "" {
		return ud
	}
	return defaultUniverseDomain
}

func isCustomUniverse(universeDomain string) bool {
	ud := strings.ToLower(strings.TrimSpace(universeDomain))
	return ud != "" && ud != defaultUniverseDomain
}

func withUniverseTfVar(tfVars map[string]string, universeDomain string) map[string]string {
	ud := strings.ToLower(strings.TrimSpace(universeDomain))
	if !isCustomUniverse(ud) {
		return tfVars
	}
	if tfVars != nil && strings.TrimSpace(tfVars["universe_domain"]) != "" {
		return tfVars
	}
	copied := make(map[string]string, len(tfVars)+1)
	for k, v := range tfVars {
		copied[k] = v
	}
	copied["universe_domain"] = ud
	return copied
}

func applyUniverseEnv(cmd *exec.Cmd, universeDomain string) {
	custom := isCustomUniverse(universeDomain)
	if !custom && cmd.Env == nil &&
		os.Getenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN") == "" &&
		os.Getenv("GOOGLE_BACKEND_UNIVERSE_DOMAIN") == "" &&
		os.Getenv("GOOGLE_STORAGE_CUSTOM_ENDPOINT") == "" &&
		os.Getenv("GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT") == "" {
		return
	}
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	filtered := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(kv, "GOOGLE_CLOUD_UNIVERSE_DOMAIN=") ||
			strings.HasPrefix(kv, "GOOGLE_BACKEND_UNIVERSE_DOMAIN=") ||
			strings.HasPrefix(kv, "GOOGLE_STORAGE_CUSTOM_ENDPOINT=") ||
			strings.HasPrefix(kv, "GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT=") {
			continue
		}
		filtered = append(filtered, kv)
	}
	if custom {
		filtered = append(filtered, "GOOGLE_CLOUD_UNIVERSE_DOMAIN="+strings.ToLower(strings.TrimSpace(universeDomain)))
	}
	cmd.Env = filtered
}

type SubscriptionMode string

type tfOutput struct {
	PubsubInfoWrapper struct {
		Value PubsubInfo `json:"value"`
	} `json:"pubsub_info"`
}

type TopicInfo struct {
	TopicName        string `json:"topic_name"`
	SubscriptionName string `json:"subscription_name"`
}

type PubsubInfo struct {
	RequestTopic  TopicInfo `json:"request_topic"`
	ResponseTopic TopicInfo `json:"response_topic"`
}

func runWithOutput(cmd *exec.Cmd, logger *log.Logger) error {
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	logger.Printf("Running command: %v\n", cmd)
	if err := cmd.Run(); err != nil {
		logger.Println(err)
		return err
	}
	return nil
}

// ErrStockout means terraform apply failed because GCE had no capacity left
// for the requested resources in the requested zone. Another zone may work.
var ErrStockout = errors.New("GCE has no capacity for this request in this zone")

// stockoutRe matches the errors GCE returns when a zone is out of capacity.
// GCE words these errors in several ways, see
// https://cloud.google.com/compute/docs/troubleshooting/troubleshooting-resource-availability
var stockoutRe = regexp.MustCompile(`ZONE_RESOURCE_POOL_EXHAUSTED|STOCKOUT|does not have enough resources available|VM instance is currently unavailable`)

// runApply runs a terraform apply command like runWithOutput, but also keeps a
// copy of stderr, where terraform prints errors. If the apply failed because
// of a GCE stockout, the returned error wraps ErrStockout.
func runApply(cmd *exec.Cmd, logger *log.Logger) error {
	var stderr bytes.Buffer
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(&stderr, os.Stderr)
	logger.Printf("Running command: %v\n", cmd)
	if err := cmd.Run(); err != nil {
		logger.Println(err)
		if stockoutRe.Match(stderr.Bytes()) {
			return fmt.Errorf("%w: %w", ErrStockout, err)
		}
		return err
	}
	return nil
}

func initCommand(ctx context.Context, projectID string, opts Options) (*exec.Cmd, error) {
	bucket, err := TfStateBucketName(projectID, opts.TfStateBucket)
	if err != nil {
		return nil, err
	}
	ud, err := NormalizeUniverseDomain(opts.UniverseDomain)
	if err != nil {
		return nil, err
	}
	cmdArgs := []string{
		"init",
		"-input=false",
		"-reconfigure",
		fmt.Sprintf("-backend-config=bucket=%s", bucket),
	}
	if isCustomUniverse(ud) {
		cmdArgs = append(
			cmdArgs,
			fmt.Sprintf("-backend-config=universe_domain=%s", ud),
			fmt.Sprintf("-backend-config=storage_custom_endpoint=https://storage.%s/storage/v1/", ud),
		)
	}
	cmd := exec.CommandContext(ctx, "tofu", cmdArgs...)
	applyUniverseEnv(cmd, ud)
	return cmd, nil
}

// Runs the sequence of OpenTofu commands most environments need, returns the
// parsed PubsubInfo from `tofu output -json`.
//
// 1. Run tofu init
// 2. Create a new workspace for the test run ID
// 3. Run tofu apply
// 4. Get output results from tofu output
//
// If tofu apply fails because of a GCE stockout, the returned error wraps
// ErrStockout, so callers can retry in another zone.
func SetupTf(
	ctx context.Context,
	projectID string,
	testRunID string,
	tfDir string, // the Dir to set when running tofu commands in e.g. tf/gke
	tfVars map[string]string, // key-values for input vars to send to tofu
	logger *log.Logger,
) (*PubsubInfo, error) {
	return SetupTfWithOptions(ctx, projectID, testRunID, tfDir, tfVars, Options{}, logger)
}

// SetupTfWithOptions runs the OpenTofu lifecycle with explicit backend and
// universe options (for custom universes or explicit remote state buckets).
func SetupTfWithOptions(
	ctx context.Context,
	projectID string,
	testRunID string,
	tfDir string,
	tfVars map[string]string,
	opts Options,
	logger *log.Logger,
) (*PubsubInfo, error) {
	ud, err := NormalizeUniverseDomain(resolveUniverseDomain(opts, tfVars))
	if err != nil {
		return nil, err
	}
	opts.UniverseDomain = ud
	tfVars = withUniverseTfVar(tfVars, ud)
	tfVarArgs := tfVarMapToArgs(projectID, tfVars)
	cmd, err := initCommand(ctx, projectID, opts)
	if err != nil {
		return nil, err
	}
	cmd.Dir = tfDir
	if err := runWithOutput(cmd, logger); err != nil {
		return nil, err
	}

	logger.Printf("Running %s with image: %s\n", tfDir, tfVars["image"])

	// Create new workspace
	cmd = exec.CommandContext(ctx, "tofu", "workspace", "new", testRunID)
	cmd.Dir = tfDir
	applyUniverseEnv(cmd, opts.UniverseDomain)
	if err := runWithOutput(cmd, logger); err != nil {
		// try to switch to workspace if it already exists
		cmd = exec.CommandContext(ctx, "tofu", "workspace", "select", testRunID)
		cmd.Dir = tfDir
		applyUniverseEnv(cmd, opts.UniverseDomain)

		if err := runWithOutput(cmd, logger); err != nil {
			return nil, err
		}
	}

	// Run tofu apply
	cmd = exec.CommandContext(
		ctx,
		"tofu",
		"apply",
		"-input=false",
		"-auto-approve",
	)
	cmd.Args = append(cmd.Args, tfVarArgs...)
	cmd.Dir = tfDir
	applyUniverseEnv(cmd, opts.UniverseDomain)
	if err := runApply(cmd, logger); err != nil {
		return nil, err
	}

	// Run tofu output
	cmd = exec.CommandContext(ctx, "tofu", "output", "-json")
	cmd.Dir = tfDir
	applyUniverseEnv(cmd, opts.UniverseDomain)
	out, err := cmd.Output()
	if err != nil {
		logger.Println(err)
		return nil, err
	}

	tfOutput := &tfOutput{}
	if err := json.Unmarshal(out, tfOutput); err != nil {
		return nil, err
	}
	return &tfOutput.PubsubInfoWrapper.Value, nil
}

func ApplyPersistent(
	ctx context.Context,
	projectID string,
	autoApprove bool,
	logger *log.Logger,
) error {
	return applyPersistent(ctx, projectID, autoApprove, nil, Options{}, logger, tfPersistentDir)
}

func ApplyPersistentWithOptions(
	ctx context.Context,
	projectID string,
	autoApprove bool,
	tfVars map[string]string,
	opts Options,
	logger *log.Logger,
) error {
	return applyPersistent(ctx, projectID, autoApprove, tfVars, opts, logger, tfPersistentDir)
}

func ApplyPersistentCollector(
	ctx context.Context,
	projectID string,
	autoApprove bool,
	logger *log.Logger,
) error {
	return applyPersistent(ctx, projectID, autoApprove, nil, Options{}, logger, tfPersistentCollectorDir)
}

func ApplyPersistentCollectorWithOptions(
	ctx context.Context,
	projectID string,
	autoApprove bool,
	tfVars map[string]string,
	opts Options,
	logger *log.Logger,
) error {
	return applyPersistent(ctx, projectID, autoApprove, tfVars, opts, logger, tfPersistentCollectorDir)
}

// Create persistent resources (in tf/persistent or tf/persistent-collector)
// that are used across tests. No cleanup is required.
func applyPersistent(
	ctx context.Context,
	projectID string,
	autoApprove bool,
	tfVars map[string]string,
	opts Options,
	logger *log.Logger,
	persistentDir string,
) error {
	ud, err := NormalizeUniverseDomain(resolveUniverseDomain(opts, tfVars))
	if err != nil {
		return err
	}
	opts.UniverseDomain = ud
	tfVars = withUniverseTfVar(tfVars, ud)
	logger.Println("Applying any changes to persistent resources")
	// Run tofu init
	cmd, err := initCommand(ctx, projectID, opts)
	if err != nil {
		return err
	}
	cmd.Dir = persistentDir
	if err := runWithOutput(cmd, logger); err != nil {
		return err
	}

	// Select default workspace
	cmd = exec.CommandContext(ctx, "tofu", "workspace", "select", "default")
	cmd.Dir = persistentDir
	applyUniverseEnv(cmd, opts.UniverseDomain)
	if err := runWithOutput(cmd, logger); err != nil {
		return err
	}

	// Run tofu apply
	cmd = exec.CommandContext(
		ctx,
		"tofu",
		"apply",
		"-input=false",
		// lock may not be acquired immediately in CI if there are multiple
		// jobs, but should only be a short wait
		"-lock-timeout=10m",
	)
	cmd.Args = append(cmd.Args, tfVarMapToArgs(projectID, tfVars)...)
	if autoApprove {
		cmd.Args = append(cmd.Args, "-auto-approve")
	} else {
		cmd.Stdin = os.Stdin
	}
	cmd.Dir = persistentDir
	applyUniverseEnv(cmd, opts.UniverseDomain)
	if err := runWithOutput(cmd, logger); err != nil {
		return err
	}

	return nil
}

func deleteWorkspace(
	ctx context.Context,
	testRunID string,
	tfDir string, // the Dir to set when running tofu commands in e.g. tf/gke
	universeDomain string,
	logger *log.Logger,
) {
	// first, switch to default workspace
	cmd := exec.CommandContext(ctx, "tofu", "workspace", "select", "default")
	cmd.Dir = tfDir
	applyUniverseEnv(cmd, universeDomain)
	if err := runWithOutput(cmd, logger); err != nil {
		logger.Panic(err)
	}

	// issue delete
	cmd = exec.CommandContext(ctx, "tofu", "workspace", "delete", testRunID)
	cmd.Dir = tfDir
	applyUniverseEnv(cmd, universeDomain)
	if err := runWithOutput(cmd, logger); err != nil {
		logger.Panic(err)
	}
}

func tfVarMapToArgs(
	projectID string,
	tfVars map[string]string,
) []string {
	tfVarArgs := []string{fmt.Sprintf("-var=project_id=%v", projectID)}
	keys := make([]string, 0, len(tfVars))
	for k := range tfVars {
		if k == "project_id" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		tfVarArgs = append(tfVarArgs, fmt.Sprintf("-var=%v=%v", k, tfVars[k]))
	}
	return tfVarArgs
}

func storageClientOptions(universeDomain string) []option.ClientOption {
	ud := strings.ToLower(strings.TrimSpace(universeDomain))
	if ud == "" {
		ud = defaultUniverseDomain
	}
	return []option.ClientOption{
		option.WithUniverseDomain(ud),
	}
}

func workspaceHasKubernetesResources(stateListOutput string) bool {
	for _, line := range strings.Split(stateListOutput, "\n") {
		addr := strings.TrimSpace(line)
		if addr == "" {
			continue
		}
		for _, part := range strings.Split(addr, ".") {
			if strings.HasPrefix(part, "kubernetes_") {
				return true
			}
		}
	}
	return false
}

func newStorageClient(ctx context.Context, universeDomain string, extraOpts ...option.ClientOption) (*storage.Client, error) {
	opts := append(storageClientOptions(universeDomain), extraOpts...)
	return storage.NewClient(ctx, opts...)
}

// gcsWorkspaceExists checks whether the OpenTofu workspace still exists by
// reading the GCS backend state object. Note that GCS maps any HTTP 404
// (including a nonexistent bucket) to storage.ErrObjectNotExist.
func gcsWorkspaceExists(ctx context.Context, projectID, testRunID string, opts Options) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, gcsCheckTimeout)
	defer cancel()

	bucket, err := TfStateBucketName(projectID, opts.TfStateBucket)
	if err != nil {
		return false, err
	}

	ud, err := NormalizeUniverseDomain(resolveUniverseDomain(opts, nil))
	if err != nil {
		return false, err
	}
	client, err := newStorageClient(ctx, ud)
	if err != nil {
		return false, fmt.Errorf("creating storage client: %w", err)
	}
	defer client.Close()

	object := fmt.Sprintf("%s/%s.tfstate", tfStatePrefix, testRunID)
	_, err = client.Bucket(bucket).Object(object).Attrs(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking state object gs://%s/%s: %w", bucket, object, err)
	}
	return true, nil
}

// CleanupTf destroys resources and deletes the OpenTofu workspace. If the
// workspace does not exist, it is a no-op and returns nil.
func CleanupTf(
	ctx context.Context,
	projectID string,
	testRunID string,
	logger *log.Logger,
) error {
	return CleanupTfWithOptions(ctx, projectID, testRunID, nil, Options{}, logger)
}

// CleanupTfWithOptions destroys resources and deletes the OpenTofu workspace
// using explicit input variables and backend/universe options.
func CleanupTfWithOptions(
	ctx context.Context,
	projectID string,
	testRunID string,
	tfVars map[string]string,
	opts Options,
	logger *log.Logger,
) error {
	if testRunID == "" || testRunID != url.PathEscape(testRunID) {
		return fmt.Errorf("invalid testRunID for cleanup: %q", testRunID)
	}
	if testRunID == "default" {
		return errors.New("refusing to clean up default workspace")
	}

	ud, err := NormalizeUniverseDomain(resolveUniverseDomain(opts, tfVars))
	if err != nil {
		return err
	}
	opts.UniverseDomain = ud
	tfVars = withUniverseTfVar(tfVars, ud)
	exists, err := gcsWorkspaceExists(ctx, projectID, testRunID, opts)
	if err != nil {
		logger.Printf("error checking if workspace %s exists: %v", testRunID, err)
		return err
	}
	if !exists {
		logger.Printf("Workspace %s does not exist; skipping cleanup", testRunID)
		return nil
	}

	const tfDir = "tf/destroy"
	cmd, err := initCommand(ctx, projectID, opts)
	if err != nil {
		return err
	}
	cmd.Dir = tfDir
	if err := runWithOutput(cmd, logger); err != nil {
		logger.Printf("error cleaning up (init) in %s: %v", tfDir, err)
		return err
	}

	// Switch to target workspace
	cmd = exec.CommandContext(ctx, "tofu", "workspace", "select", testRunID)
	cmd.Dir = tfDir
	applyUniverseEnv(cmd, opts.UniverseDomain)
	if err := runWithOutput(cmd, logger); err != nil {
		logger.Printf("error cleaning up (workspace select %s) in %s: %v", testRunID, tfDir, err)
		return err
	}

	destroyVars := tfVars
	if _, explicit := destroyVars["enable_kubernetes_provider"]; !explicit {
		stateCmd := exec.CommandContext(ctx, "tofu", "state", "list")
		stateCmd.Dir = tfDir
		applyUniverseEnv(stateCmd, opts.UniverseDomain)
		stateOut, stateErr := stateCmd.Output()
		if stateErr != nil {
			logger.Printf("warning: failed to inspect workspace %s state before destroy; keeping kubernetes provider enabled: %v", testRunID, stateErr)
		} else if !workspaceHasKubernetesResources(string(stateOut)) {
			copied := make(map[string]string, len(destroyVars)+1)
			for k, v := range destroyVars {
				copied[k] = v
			}
			copied["enable_kubernetes_provider"] = "false"
			destroyVars = copied
		}
	}
	tfVarArgs := tfVarMapToArgs(projectID, destroyVars)

	// Run tofu destroy
	cmd = exec.CommandContext(
		ctx,
		"tofu",
		"destroy",
		"-input=false",
		"-auto-approve",
	)
	cmd.Args = append(cmd.Args, tfVarArgs...)
	cmd.Dir = tfDir
	applyUniverseEnv(cmd, opts.UniverseDomain)
	if err := runWithOutput(cmd, logger); err != nil {
		logger.Printf("error cleaning up (destroy) in %s: %v", tfDir, err)
		return err
	}

	deleteWorkspace(ctx, testRunID, tfDir, opts.UniverseDomain, logger)

	return nil
}
