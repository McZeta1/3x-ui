# Panel build channel

This directory is the update source for the custom panel. It contains only the
compressed `x-ui` binary, never the bundled Xray/geodata files or a previous
version.

- `index.json` — published builds for this branch, newest first.
- `x-ui-linux-amd64.gz` — the binary built by the publish script. It is
  overwritten by every build; each build commit keeps its own copy in git
  history, so a build is addressed by its commit SHA.

## Publishing

Run from a clean checkout on the branch that should receive the build:

```bash
scripts/publish-panel-build.sh
```

The script builds the panel, creates `build(panel): ...` commit containing the
archive, then a `chore(panel): publish ...` commit that prepends the build to
`index.json`. Push the branch after publishing:

```bash
git push origin <branch>
```

The panel downloads:

```text
https://raw.githubusercontent.com/<owner>/<repo>/<build-commit>/updates/x-ui-linux-amd64.gz
```

The upload is intentionally manual. GitHub Actions release/docker builds are
disabled so every published binary goes through this script.

Before every install the panel writes a consistent database copy to
`<XUI_DB_FOLDER>/backups` (default `/etc/x-ui/backups`): `panel-*.db` for
SQLite or `panel-*.dump` for PostgreSQL, exactly the format Backup & Restore
accepts. It keeps the newest five and removes legacy tar.gz snapshots. The
previous binary is kept under `<XUI_MAIN_FOLDER>/updates` for the restore
button. The updater never restores a backup automatically.

On Linux the running panel replaces the binary and sends itself `SIGUSR2`;
it then stops its servers and Xray child, closes the database, and re-execs the
new binary with the same PID. That also works when the panel is PID 1 in a
Docker container. If re-exec is unavailable, the restarter falls back to
systemctl, rc-service, or service.

A branch whose `updates/index.json` is missing or unreachable is rendered as an
empty build list with the fetch warning, not as a dialog error. The panel stays
usable and the current version is unaffected.

## Download budgets

Panel metadata requests use a short timeout so the update dialog opens even when
GitHub is slow. The build archive is tens of megabytes and has its own
30-minute budget; a slow link must not fail with `Client.Timeout` while reading
the body.

## Update status and reload

The updater records `pending` before the download and `failed` if installation
aborts, so the modal can follow a run even when the POST response is lost while
the panel re-execs. The restart script waits briefly before re-exec, and the
modal falls back to polling the run id and reloading on success.

## Publication branch

Only the `test` branch is published. The publish script refuses any other
branch so update-channel builds cannot accidentally land on a feature branch.
