#!/bin/bash
set -euo pipefail

TEST_NAME=$(basename "$0")
TEST_DIR="./testdata"
BINARY="memmondiff"
ACTUAL="${TEST_DIR}/actual_ycsb.txt"
EXPECTED="${TEST_DIR}/expected_ycsb.txt"

echo "Running test: ${TEST_NAME}"

# Run test (suppress stderr warnings so golden output compares stdout cleanly)
if ! ./${BINARY} diff --color=never "${TEST_DIR}/ycsb_before" "${TEST_DIR}/ycsb_after" >"${ACTUAL}" 2>/dev/null; then
    echo "FAIL: Program execution failed"
    rm -f "${ACTUAL}" "${BINARY}"
    exit 1
fi

# Compare results
status=0
if diff -u "${EXPECTED}" "${ACTUAL}"; then
    echo "PASS: ${TEST_NAME}"
else
    echo "FAIL: ${TEST_NAME}"
    status=1
fi

# Cleanup
rm -f "${ACTUAL}" "${BINARY}"
exit ${status}
