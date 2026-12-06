#!/usr/bin/env bash
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
base=${1:-}
all_files=false

if [[ -z "$base" ]] || ! git diff --find-renames --name-status --diff-filter=ACMRT -z "$base" HEAD -- '*.go' > "$work/files"; then
  echo "::warning::Could not determine changed Go files; checking all tracked Go files."
  git ls-files -z -- '*.go' > "$work/tracked"
  : > "$work/files"
  while IFS= read -r -d '' file; do
    printf 'A\0%s\0' "$file" >> "$work/files"
  done < "$work/tracked"
  all_files=true
fi

failed=false
while IFS= read -r -d '' status; do
  IFS= read -r -d '' file
  old_file=$file
  case "$status" in
    R*|C*) IFS= read -r -d '' file ;;
  esac
  if [[ ! -f "$file" ]]; then
    echo "::error file=$file::Changed Go file is not available."
    failed=true
    continue
  fi
  if ! gofmt "$file" > "$work/formatted"; then
    echo "::error file=$file::gofmt could not parse this file."
    failed=true
    continue
  fi
  diff_status=0
  diff -U0 --label "$file" --label "$file (gofmt)" "$file" "$work/formatted" > "$work/format.diff" || diff_status=$?
  if (( diff_status > 1 )); then
    echo "::error::Could not compare formatting for $file."
    exit 1
  fi
  (( diff_status == 1 )) || continue

  if [[ "$all_files" == true ]]; then
    cat "$work/format.diff"
    failed=true
    continue
  fi

  git diff --no-ext-diff --find-renames -U0 "$base" HEAD -- "$old_file" "$file" > "$work/changes.diff"
  awk_status=0
  awk '
    FNR == NR && /^@@ / {
      split($3, part, /[+,]/)
      start = part[2]
      count = (length(part) > 2 ? part[3] : 1)
      if (count > 0) { first[++n] = start; last[n] = start + count - 1 }
      next
    }
    FNR != NR && /^@@ / {
      split($2, part, /[-,]/)
      start = part[2]
      count = (length(part) > 2 ? part[3] : 1)
      end = start + (count > 0 ? count - 1 : 1)
      for (i = 1; i <= n; i++) {
        if (start <= last[i] && end >= first[i]) found = 1
      }
    }
    END { exit !found }
  ' "$work/changes.diff" "$work/format.diff" || awk_status=$?
  if (( awk_status > 1 )); then
    echo "::error::Could not compare changed lines for $file."
    exit 1
  elif (( awk_status == 0 )); then
    echo "::error file=$file::Changed lines are not gofmt formatted."
    cat "$work/format.diff"
    failed=true
  fi
done < "$work/files"

[[ "$failed" == false ]]
