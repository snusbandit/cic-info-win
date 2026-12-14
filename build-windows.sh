#!/usr/bin/env bash
set -euo pipefail

mkdir -p dist
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
  -trimpath \
  -ldflags "-s -w -H=windowsgui" \
  -o dist/CIC-Info-Windows-x64.exe \
  ./cmd/cic-info-win

ls -lh dist/CIC-Info-Windows-x64.exe
