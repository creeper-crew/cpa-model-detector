#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -ldflags='-s -w' -o dist/cpa-model-detector.so ./cmd/plugin
sha256sum dist/cpa-model-detector.so
