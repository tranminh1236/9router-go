#!/usr/bin/env bash
# Run the supplied command as the caller in a fresh namespace with only loopback.
set -euo pipefail
[[ $# -gt 0 && $(uname -s) == Linux ]]
exec sudo unshare --net -- bash -c '
  set -euo pipefail
  ip link set lo up
  exec setpriv --reuid "$SUDO_UID" --regid "$SUDO_GID" --init-groups "$@"
' bash "$@"
