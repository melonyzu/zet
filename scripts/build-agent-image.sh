#!/usr/bin/env bash
# Build an explicitly versioned CLI image on the operator's own computer.
set -euo pipefail
if [[ $# != 3 ]]; then
  echo "Usage: $0 <codex|claude|gemini|opencode|copilot|qwen|cline|aider> <exact-version> <base@sha256:digest>" >&2
  exit 2
fi
provider=$1
version=$2
base=$3
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "Use an exact stable release version" >&2; exit 2; }
[[ $base =~ ^[a-z0-9][a-z0-9./:_-]*@sha256:[0-9a-f]{64}$ ]] || { echo "Use a digest-pinned base image" >&2; exit 2; }
case "$provider" in
  codex) package=@openai/codex; binary=codex ;;
  claude) package=@anthropic-ai/claude-code; binary=claude ;;
  gemini) package=@google/gemini-cli; binary=gemini ;;
  opencode) package=@opencode/cli; binary=opencode ;;
  copilot) package=@github/copilot; binary=copilot ;;
  qwen) package=@qwen-code/qwen-code; binary=qwen ;;
  cline) package=cline; binary=cline ;;
  aider) package=""; binary=aider ;;
  *) echo "Unknown provider" >&2; exit 2 ;;
esac
root=$(cd -- "$(dirname -- "$0")/.." && pwd)
tag="zet-${provider}:${version}"
file=node
if [[ $provider == aider ]]; then file=aider; fi
docker build --pull --file "$root/agents/Dockerfile.$file" \
  --build-arg "BASE_IMAGE=$base" --build-arg "CLI_VERSION=$version" \
  --build-arg "CLI_PACKAGE=$package" --tag "$tag" "$root/agents"
docker run --rm --network none --read-only --cap-drop ALL \
  --security-opt no-new-privileges=true --memory 512m --pids-limit 128 \
  --tmpfs /tmp --entrypoint "$binary" "$tag" --version
docker image inspect --format '{{.Id}}' "$tag"
