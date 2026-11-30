#!/usr/bin/env bash

# Copyright 2026 The Tekton Authors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Thin wrapper around the shared CRD compatibility check vendored from
# github.com/tektoncd/plumbing/scripts (see go.mod). Run it; do not source it.
#
# Usage:
#   make verify-crd-compat
#   COMPAT_BASELINE_REF=<git-ref-or-sha> make verify-crd-compat
#
# COMPAT_BASELINE_REF defaults to PULL_BASE_SHA, then upstream/main, then main.

set -o errexit
set -o nounset
set -o pipefail

ROOT="$(git rev-parse --show-toplevel)"

SCRIPT="${ROOT}/vendor/github.com/tektoncd/plumbing/scripts/verify-crd-compat.sh"
if [[ ! -f "${SCRIPT}" ]]; then
  echo "error: missing ${SCRIPT}" >&2
  echo "run ./hack/update-deps.sh to re-vendor github.com/tektoncd/plumbing" >&2
  exit 1
fi

# CRDs generated from pkg/apis/operator (see `make generate-crds`).
export CRD_DIRS="${CRD_DIRS:-config/base/generated-crds}"

exec bash "${SCRIPT}"
