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

Before every install the panel writes a database/config archive to
`<XUI_DB_FOLDER>/backups` (default `/etc/x-ui/backups`) and keeps the newest
five. The previous binary is kept under `<XUI_MAIN_FOLDER>/updates` for the
restore button. The updater never restores a backup automatically.

On Linux the running panel replaces the binary and sends itself `SIGUSR2`;
it then stops its servers and Xray child, closes the database, and re-execs the
new binary with the same PID. That also works when the panel is PID 1 in a
Docker container. If re-exec is unavailable, the restarter falls back to
systemctl, rc-service, or service.
