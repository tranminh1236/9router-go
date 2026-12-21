# Tino source checkout

This user systemd timer fetches `main` and tags from `https://github.com/tranminh1236/9router-go.git` at 04:15 Asia/Ho_Chi_Minh daily. It uses `%h/.local/share/9router-go-source`, separate from the running service and binary. The script rejects a dirty checkout, wrong origin or branch, and a diverged local `main`. `flock` prevents overlap. A failed run leaves the checkout untouched except for fetched refs and tags.

Install as the Tino service user:

```sh
git clone https://github.com/tranminh1236/9router-go.git ~/.local/share/9router-go-source
install -m 755 scripts/tino-source-sync.sh ~/.local/bin/9router-go-source-sync
install -m 644 deploy/tino/9router-go-source-sync.service deploy/tino/9router-go-source-sync.timer ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now 9router-go-source-sync.timer
systemctl --user start 9router-go-source-sync.service
```

View the schedule and logs with `systemctl --user list-timers 9router-go-source-sync.timer` and `journalctl --user -u 9router-go-source-sync.service -n 50 --no-pager`. Disable with `systemctl --user disable --now 9router-go-source-sync.timer`. The timer needs user lingering to run when logged out (`loginctl show-user "$USER" -p Linger`).

## Deploy and post-health cleanup handoff

Source sync does not activate a binary. The isolated Go rehearsal deploy entry point is
`/opt/9router-go-rehearsal/update.py apply`, invoked by
`9router-go-rehearsal-update.service` only for a PM-approved artifact. See
[the DevOps runbook](../systemd/README.md#post-health-retention) for setup and
the exact dry-run command. The updater calls retention itself after the new
process passes PID, `/health`, version, build SHA and release tag checks and
after its rollback snapshot is archived. A failed deploy or pending rollback
journal never calls cleanup. This source timer does not call the updater or
publish a release.
