#!/bin/bash
set -euo pipefail

export DOCKER_CONFIG=/tmp/docker-config
mkdir -p /tmp/docker-config /tmp/config

# Use a single-quoted heredoc delimiter so '$' sequences inside the rendered
# JSON (such as OTel confmap "$$1" backreferences) are never shell-expanded by bash.
cat > /tmp/config/config.json <<'OTEL_CONFIG_EOF'
${config}
OTEL_CONFIG_EOF

DOCKER_REGISTRY="${docker_registry}"
if [ -z "$DOCKER_REGISTRY" ]; then
  DOCKER_REGISTRY="us-docker.pkg.dev"
fi

# Configure docker with credentials for Artifact Registry and GCR.
# Fall back to metadata-server OAuth2 docker login if docker-credential-gcr is
# unavailable, rejects a custom universe registry host, or fails token lookup.
if ! (docker-credential-gcr configure-docker --registries "${registries}" \
  && printf '%s\n' "$DOCKER_REGISTRY" | docker-credential-gcr get >/dev/null 2>&1); then
  # Clear any partial credHelpers entry written by configure-docker so Docker
  # uses the auths entry created by docker login below.
  rm -f "$DOCKER_CONFIG/config.json"
  TOKEN="$(curl -fsS -H "Metadata-Flavor: Google" \
    "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token" \
    | sed -n 's/.*"access_token":[[:space:]]*"\([^"]*\)".*/\1/p')"
  if [ -n "$TOKEN" ]; then
    printf '%s' "$TOKEN" | docker login -u oauth2accesstoken --password-stdin "https://$DOCKER_REGISTRY"
    unset TOKEN
  else
    echo "ERROR: failed to obtain access token from metadata server for $DOCKER_REGISTRY" >&2
    exit 1
  fi
fi

docker run -v /tmp/config:/config "${image}" --config=/config/config.json
