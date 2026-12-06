#!/usr/bin/env bash
set -euo pipefail

source_build=false
docker_build=false
spiderlib=false
lint=false
format=false

full_validation() {
  source_build=true
  docker_build=true
  spiderlib=true
  lint=true
  format=true
}

mode=${1:-}
if [[ "$mode" == "--full" ]]; then
  full_validation
else
  if [[ "$mode" == "--spiderlib-docs" ]]; then
    shift
  fi
  changes=$(mktemp)
  trap 'rm -f "$changes"' EXIT
  if [[ -z "${1:-}" ]] || ! git diff --no-renames --name-only -z "$1" HEAD -- > "$changes"; then
    echo "::warning::Could not determine changed files; running all checks."
    full_validation
  else
    spiderlib_changed=false
    delivery_ignored=true
    while IFS= read -r -d '' file; do
      if [[ "$mode" == "--spiderlib-docs" ]]; then
        case "$file" in
          spiderlib/*|cloud-control-manager/*|cloud-info-manager/*|cloud-driver-libs/*|go.mod|go.sum)
            spiderlib_changed=true
            ;;
        esac
        case "$file" in
          *.md|.all-contributorsrc|.gitignore|LICENSE|CODEOWNERS) ;;
          *) delivery_ignored=false ;;
        esac
        continue
      fi
      case "$file" in
        *.go) format=true; lint=true ;;
      esac
      case "$file" in
        README.md|CHANGELOG.md|CONTRIBUTING.md|CODE_OF_CONDUCT.md|NOTICE.md|LICENSE|.all-contributorsrc|.github/ISSUE_TEMPLATE/*.md)
          ;;
        spiderlib/*)
          spiderlib=true
          ;;
        cli/*)
          source_build=true
          ;;
        *)
          full_validation
          ;;
      esac
    done < "$changes"
    if [[ "$mode" == "--spiderlib-docs" && "$spiderlib_changed" == true && "$delivery_ignored" == true ]]; then
      spiderlib=true
    fi
  fi
fi

{
  echo "source_build=$source_build"
  echo "docker_build=$docker_build"
  echo "spiderlib=$spiderlib"
  echo "lint=$lint"
  echo "format=$format"
} >> "${GITHUB_OUTPUT:?GITHUB_OUTPUT is required}"
