#!/usr/bin/env bash

# Copyright (c) 2024-2026 chaunsin
# SPDX-License-Identifier: MIT

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TASK_SCRIPT="$SCRIPT_DIR/../qinglong_ncmctl_task.sh"
TEST_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/ncmctl_task_test.XXXXXX")"
ORIGINAL_PATH="$PATH"
FAKE_BIN="$TEST_ROOT/bin"
COMMAND_LOG="$TEST_ROOT/commands.log"
PASS_COUNT=0

cleanup_test() {
  rm -rf -- "$TEST_ROOT"
}
trap cleanup_test EXIT

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

assert_equal() {
  local expected="$1"
  local actual="$2"

  [[ "$actual" == "$expected" ]] || fail "expected <$expected>, got <$actual>"
}

create_fake_ncmctl() {
  mkdir -p "$FAKE_BIN"
  cat > "$FAKE_BIN/ncmctl" <<'EOF'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >> "$NCMCTL_TASK_TEST_LOG"
if [[ "${NCMCTL_TASK_TEST_FAIL_YUNBEI:-false}" == "true" && "${1:-}" == "yunbei" ]]; then
  exit 1
fi
EOF
  chmod 0755 "$FAKE_BIN/ncmctl"
}

test_new_tasks_are_disabled_by_default() {
  : > "$COMMAND_LOG"

  (
    export PATH="$FAKE_BIN:$ORIGINAL_PATH"
    export NCMCTL_TASK_TEST_LOG="$COMMAND_LOG"
    unset NCMCTL_QINGLONG_SIGN
    unset NCMCTL_QINGLONG_SIGN_AUTOMATIC
    unset NCMCTL_QINGLONG_SCROBBLE
    unset NCMCTL_QINGLONG_PARTNER
    unset NCMCTL_QINGLONG_SHARE
    unset NCMCTL_QINGLONG_FANSGROUP
    unset NCMCTL_QINGLONG_YUNBEI
    unset NCMCTL_QINGLONG_YUNBEI_TASKS
    unset NCMCTL_QINGLONG_YUNBEI_DELETE
    bash "$TASK_SCRIPT"
  ) > "$TEST_ROOT/default.log"

  assert_equal $'sign --automatic=false\npartner' "$(cat "$COMMAND_LOG")"
}

test_new_tasks_run_when_enabled() {
  : > "$COMMAND_LOG"

  (
    export PATH="$FAKE_BIN:$ORIGINAL_PATH"
    export NCMCTL_TASK_TEST_LOG="$COMMAND_LOG"
    export NCMCTL_QINGLONG_SIGN=false
    export NCMCTL_QINGLONG_SCROBBLE=false
    export NCMCTL_QINGLONG_PARTNER=false
    export NCMCTL_QINGLONG_SHARE=TRUE
    export NCMCTL_QINGLONG_FANSGROUP=True
    export NCMCTL_QINGLONG_YUNBEI=false
    bash "$TASK_SCRIPT"
  ) > "$TEST_ROOT/enabled.log"

  assert_equal $'share\nfansgroup' "$(cat "$COMMAND_LOG")"
}

test_yunbei_runs_all_tasks_when_enabled_without_selection() {
  : > "$COMMAND_LOG"

  (
    export PATH="$FAKE_BIN:$ORIGINAL_PATH"
    export NCMCTL_TASK_TEST_LOG="$COMMAND_LOG"
    export NCMCTL_QINGLONG_SIGN=false
    export NCMCTL_QINGLONG_SCROBBLE=false
    export NCMCTL_QINGLONG_PARTNER=false
    export NCMCTL_QINGLONG_SHARE=false
    export NCMCTL_QINGLONG_FANSGROUP=false
    export NCMCTL_QINGLONG_YUNBEI=True
    unset NCMCTL_QINGLONG_YUNBEI_TASKS
    unset NCMCTL_QINGLONG_YUNBEI_DELETE
    bash "$TASK_SCRIPT"
  ) > "$TEST_ROOT/yunbei_all.log"

  assert_equal 'yunbei' "$(cat "$COMMAND_LOG")"
}

test_yunbei_passes_selected_tasks_and_delete() {
  : > "$COMMAND_LOG"

  (
    export PATH="$FAKE_BIN:$ORIGINAL_PATH"
    export NCMCTL_TASK_TEST_LOG="$COMMAND_LOG"
    export NCMCTL_QINGLONG_SIGN=false
    export NCMCTL_QINGLONG_SCROBBLE=false
    export NCMCTL_QINGLONG_PARTNER=false
    export NCMCTL_QINGLONG_SHARE=false
    export NCMCTL_QINGLONG_FANSGROUP=false
    export NCMCTL_QINGLONG_YUNBEI=TRUE
    export NCMCTL_QINGLONG_YUNBEI_TASKS="sign,claim"
    export NCMCTL_QINGLONG_YUNBEI_DELETE=True
    bash "$TASK_SCRIPT"
  ) > "$TEST_ROOT/yunbei_selected.log"

  assert_equal 'yunbei --task sign,claim --delete' "$(cat "$COMMAND_LOG")"
}

test_yunbei_failure_runs_last_without_skipping_earlier_tasks() {
  : > "$COMMAND_LOG"
  local exit_code=0

  (
    export PATH="$FAKE_BIN:$ORIGINAL_PATH"
    export NCMCTL_TASK_TEST_LOG="$COMMAND_LOG"
    export NCMCTL_TASK_TEST_FAIL_YUNBEI=true
    export NCMCTL_QINGLONG_SIGN=true
    export NCMCTL_QINGLONG_SCROBBLE=true
    export NCMCTL_QINGLONG_PARTNER=true
    export NCMCTL_QINGLONG_SHARE=true
    export NCMCTL_QINGLONG_FANSGROUP=true
    export NCMCTL_QINGLONG_YUNBEI=true
    bash "$TASK_SCRIPT"
  ) > "$TEST_ROOT/yunbei_failure.log" 2>&1 || exit_code=$?

  assert_equal '1' "$exit_code"
  assert_equal $'sign --automatic=false\nscrobble\npartner\nshare\nfansgroup\nyunbei' "$(cat "$COMMAND_LOG")"
}

run_test() {
  local name="$1"
  shift

  "$@"
  PASS_COUNT=$((PASS_COUNT + 1))
  echo "ok $PASS_COUNT - $name"
}

create_fake_ncmctl

run_test "new tasks stay disabled by default" test_new_tasks_are_disabled_by_default
run_test "new tasks run when explicitly enabled" test_new_tasks_run_when_enabled
run_test "yunbei runs all tasks when enabled without task selection" test_yunbei_runs_all_tasks_when_enabled_without_selection
run_test "yunbei passes selected tasks and delete flag" test_yunbei_passes_selected_tasks_and_delete
run_test "yunbei failure runs last without skipping earlier tasks" test_yunbei_failure_runs_last_without_skipping_earlier_tasks

echo "$PASS_COUNT tests passed"
