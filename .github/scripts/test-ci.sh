#!/usr/bin/env bash
set -euo pipefail

scripts=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
real_git=$(command -v git)
mkdir -p "$work/bin" "$work/repo"

cat > "$work/bin/git" <<'EOF'
#!/usr/bin/env bash
if [[ "${CI_TEST_FAIL:-false}" == true && "${1:-}" != ls-files ]]; then
  exit 1
fi
case "$*" in
  *--name-status*)
    if [[ -n "${CI_TEST_OLD_FILE:-}" ]]; then
      printf 'R100\0%s\0%s\0' "$CI_TEST_OLD_FILE" "$CI_TEST_FILE"
    else
      printf 'M\0%s\0' "$CI_TEST_FILE"
    fi
    ;;
  *--name-only*)
    printf '%s\0' "$CI_TEST_FILE"
    if [[ -n "${CI_TEST_EXTRA:-}" ]]; then printf '%s\0' "$CI_TEST_EXTRA"; fi
    ;;
  *--no-ext-diff*) cat "$CI_TEST_PATCH" ;;
  *ls-files*) printf '%s\0' "$CI_TEST_FILE" ;;
  *) echo "Unexpected git arguments: $*" >&2; exit 1 ;;
esac
EOF
chmod +x "$work/bin/git"
export PATH="$work/bin:$PATH"
export CI_TEST_PATCH="$work/patch"
export GITHUB_OUTPUT="$work/output"

check_changes() {
  local file="$1" expected="$2"
  export CI_TEST_FILE="$file"
  : > "$GITHUB_OUTPUT"
  if ! bash "$scripts/ci-changes.sh" base > "$work/check-log" 2>&1; then
    cat "$work/check-log" >&2
    exit 1
  fi
  actual=$(tr '\n' ' ' < "$GITHUB_OUTPUT")
  if [[ "$actual" != "$expected" ]]; then
    echo "Unexpected change classification for $file: $actual" >&2
    exit 1
  fi
}

check_changes README.md 'source_build=false docker_build=false spiderlib=false lint=false format=false '
check_changes spiderlib/client.go 'source_build=false docker_build=false spiderlib=true lint=true format=true '
check_changes cli/spctl.go 'source_build=true docker_build=false spiderlib=false lint=true format=true '
check_changes go.mod 'source_build=true docker_build=true spiderlib=true lint=true format=true '
export CI_TEST_FILE=spiderlib/docs/capability.md
: > "$GITHUB_OUTPUT"
bash "$scripts/ci-changes.sh" --spiderlib-docs base
grep -qx 'spiderlib=true' "$GITHUB_OUTPUT"
export CI_TEST_EXTRA=api-runtime/apiserver.go
: > "$GITHUB_OUTPUT"
bash "$scripts/ci-changes.sh" --spiderlib-docs base
grep -qx 'spiderlib=false' "$GITHUB_OUTPUT"
unset CI_TEST_EXTRA
export CI_TEST_FILE=spiderlib/client.go
: > "$GITHUB_OUTPUT"
bash "$scripts/ci-changes.sh" --spiderlib-docs base
grep -qx 'spiderlib=false' "$GITHUB_OUTPUT"
export CI_TEST_FAIL=true
check_changes unknown 'source_build=true docker_build=true spiderlib=true lint=true format=true '
unset CI_TEST_FAIL

cd "$work/repo"
export CI_TEST_FILE='file with spaces.go'
cat > "$work/base.go" <<'EOF'
package sample

func old(){println("old")}

func recent() {
	println("before")
}
EOF
cat > "$CI_TEST_FILE" <<'EOF'
package sample

func old(){println("old")}

func recent() {
	println("after")
}
EOF
"$real_git" diff --no-index -U0 "$work/base.go" "$CI_TEST_FILE" > "$CI_TEST_PATCH" || [[ $? == 1 ]]
bash "$scripts/check-go-format.sh" base

sed 's/println("after")/println( "after")/' "$CI_TEST_FILE" > "$work/invalid.go"
cp "$work/invalid.go" "$CI_TEST_FILE"
"$real_git" diff --no-index -U0 "$work/base.go" "$CI_TEST_FILE" > "$CI_TEST_PATCH" || [[ $? == 1 ]]
if bash "$scripts/check-go-format.sh" base > "$work/format-error" 2>&1; then
  echo "Expected changed unformatted lines to fail." >&2
  exit 1
fi
export CI_TEST_OLD_FILE='old name.go'
: > "$CI_TEST_PATCH"
bash "$scripts/check-go-format.sh" base
unset CI_TEST_OLD_FILE
export CI_TEST_FAIL=true
if bash "$scripts/check-go-format.sh" base > "$work/format-error" 2>&1; then
  echo "Expected the full formatting fallback to fail." >&2
  exit 1
fi
grep -q 'checking all tracked Go files' "$work/format-error"

echo "CI script tests passed."
