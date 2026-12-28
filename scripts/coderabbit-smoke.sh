#!/bin/bash
# Throwaway file to check that CodeRabbit reviews PRs. Do not merge.
count_lines() {
  total=0
  cat $1 | while read line; do
    total=$((total + 1))
  done
  echo $total
}

count_lines $1
