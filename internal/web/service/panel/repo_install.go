package panel

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/config"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// StartRepoUpdate installs a published build from the tracked branch and
// restarts the panel. The archive is a gzipped x-ui binary; bin/ is untouched.
func (s *PanelService) StartRepoUpdate(branch, commit string) (int64, error) {
	if _, err := repoSlug(); err != nil {
		return 0, err
	}
	branch = strings.TrimSpace(branch)
	if !validRepoBranch(branch) {
		return 0, fmt.Errorf("invalid branch %q", branch)
	}
	if runtime.GOOS != "linux" {
		return 0, errors.New("panel self-update is supported only on Linux")
	}
	build, err := findRepoBuild(branch, commit)
	if err != nil {
		return 0, err
	}
	return s.installRepoBuild(branch, build, "update")
}

// StartRepoRollback restores the binary and identity saved before the last
// update. The rolled-back-from build becomes the new previous build.
func (s *PanelService) StartRepoRollback() (int64, error) {
	if _, err := repoSlug(); err != nil {
		return 0, err
	}
	if runtime.GOOS != "linux" {
		return 0, errors.New("panel self-update is supported only on Linux")
	}
	previousMeta := readBuildMeta(previousBuildMetaPath())
	if previousMeta == nil {
		return 0, errors.New("no previous panel build is recorded")
	}
	previousBin := previousBinaryPath()
	if _, err := os.Stat(previousBin); err != nil {
		return 0, errors.New("previous panel binary is missing")
	}
	return s.installRepoRollback(*previousMeta, previousBin)
}

func (s *PanelService) installRepoBuild(branch string, build RepoBuild, reason string) (int64, error) {
	runID := time.Now().UnixNano()
	if !acquireUpdateSlot(runID) {
		return 0, errors.New("a panel update is already in progress")
	}
	writePendingStatus(runID)
	launched := false
	defer func() {
		if !launched {
			writeFailedStatus(runID)
			releaseUpdateSlot()
		}
	}()

	target, err := os.Executable()
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(repoUpdateDir(), 0o755); err != nil {
		return 0, err
	}
	current := currentInstalledBuild()
	if err := writeBuildMeta(currentBuildMetaPath(), current); err != nil {
		return 0, err
	}

	compressed, err := os.CreateTemp(repoUpdateDir(), ".archive-*.gz")
	if err != nil {
		return 0, err
	}
	compressedPath := compressed.Name()
	_ = compressed.Close()
	defer os.Remove(compressedPath)
	if err := downloadRepoArchive(build, compressedPath); err != nil {
		return 0, err
	}
	newBin, err := os.CreateTemp(repoUpdateDir(), ".x-ui-new-*")
	if err != nil {
		return 0, err
	}
	newBinPath := newBin.Name()
	_ = newBin.Close()
	defer os.Remove(newBinPath)
	if err := gunzipBinary(compressedPath, newBinPath); err != nil {
		return 0, err
	}
	if err := os.Chmod(newBinPath, 0o755); err != nil {
		return 0, err
	}

	backup, err := createPanelBackup()
	if err != nil {
		return 0, fmt.Errorf("pre-update backup failed: %w", err)
	}
	if err := copyFile(target, previousBinaryPath(), 0o755); err != nil {
		return 0, fmt.Errorf("save previous binary: %w", err)
	}
	if err := writeBuildMeta(previousBuildMetaPath(), current); err != nil {
		return 0, fmt.Errorf("save previous build identity: %w", err)
	}

	next := InstalledBuild{
		Repo:        config.GetRepoSlug(),
		Branch:      branch,
		Commit:      buildIdentity(build),
		Version:     build.Version,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := os.Rename(newBinPath, target); err != nil {
		return 0, fmt.Errorf("install panel binary: %w", err)
	}
	if err := writeBuildMeta(currentBuildMetaPath(), next); err != nil {
		_ = copyFile(previousBinaryPath(), target, 0o755)
		_ = writeBuildMeta(currentBuildMetaPath(), current)
		return 0, fmt.Errorf("write build identity: %w", err)
	}
	if err := launchRestartScript(runID, target, previousBinaryPath(), previousBuildMetaPath(), currentBuildMetaPath()); err != nil {
		_ = copyFile(previousBinaryPath(), target, 0o755)
		_ = writeBuildMeta(currentBuildMetaPath(), current)
		return 0, err
	}
	logger.Infof("panel update installed branch=%s build=%s backup=%s", branch, shortRepoCommit(buildIdentity(build)), backup.Name)
	launched = true
	return runID, nil
}

func (s *PanelService) installRepoRollback(previous InstalledBuild, previousBin string) (int64, error) {
	runID := time.Now().UnixNano()
	if !acquireUpdateSlot(runID) {
		return 0, errors.New("a panel update is already in progress")
	}
	writePendingStatus(runID)
	launched := false
	defer func() {
		if !launched {
			writeFailedStatus(runID)
			releaseUpdateSlot()
		}
	}()

	target, err := os.Executable()
	if err != nil {
		return 0, err
	}
	current := currentInstalledBuild()
	if _, err := createPanelBackup(); err != nil {
		return 0, fmt.Errorf("pre-rollback backup failed: %w", err)
	}

	nextBin := filepath.Join(repoUpdateDir(), ".rollback-next")
	if err := copyFile(target, nextBin, 0o755); err != nil {
		return 0, fmt.Errorf("save current binary: %w", err)
	}
	if err := copyFile(previousBin, target, 0o755); err != nil {
		return 0, fmt.Errorf("restore previous binary: %w", err)
	}
	if err := writeBuildMeta(currentBuildMetaPath(), previous); err != nil {
		return 0, fmt.Errorf("write current identity: %w", err)
	}
	if err := os.Rename(nextBin, previousBinaryPath()); err != nil {
		return 0, fmt.Errorf("save rollback source: %w", err)
	}
	if err := writeBuildMeta(previousBuildMetaPath(), current); err != nil {
		return 0, fmt.Errorf("write previous identity: %w", err)
	}

	if err := launchRestartScript(runID, target, previousBinaryPath(), previousBuildMetaPath(), currentBuildMetaPath()); err != nil {
		_ = copyFile(previousBinaryPath(), target, 0o755)
		_ = writeBuildMeta(currentBuildMetaPath(), current)
		return 0, err
	}
	logger.Infof("panel rollback installed branch=%s build=%s", previous.Branch, shortRepoCommit(previous.Commit))
	launched = true
	return runID, nil
}

func buildIdentity(build RepoBuild) string {
	if build.SourceCommit != "" {
		return build.SourceCommit
	}
	return build.Commit
}

func downloadRepoArchive(build RepoBuild, dest string) error {
	return downloadRepoArchiveFromURL(repoArchiveURL(build), build, dest, repoDownloadClient())
}

func downloadRepoArchiveFromURL(rawURL string, build RepoBuild, dest string, client *http.Client) error {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "3x-ui-panel")
	if token := config.GetRepoToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download panel build: HTTP %d", resp.StatusCode)
	}
	file, err := os.Create(dest)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = os.Remove(dest)
		}
	}()
	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(resp.Body, repoArchiveLimit+1))
	if err != nil {
		return err
	}
	if n > repoArchiveLimit {
		return fmt.Errorf("panel build exceeds %d bytes", repoArchiveLimit)
	}
	if build.Size > 0 && n != build.Size {
		return fmt.Errorf("panel build size mismatch: got %d, want %d", n, build.Size)
	}
	if got := hex.EncodeToString(hasher.Sum(nil)); got != build.SHA256 {
		return fmt.Errorf("panel build checksum mismatch")
	}
	if err := file.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func gunzipBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer gz.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = out.Close()
		if !ok {
			_ = os.Remove(dst)
		}
	}()
	n, err := io.Copy(out, io.LimitReader(gz, 300<<20))
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("panel build archive is empty")
	}
	if err := out.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func writePendingStatus(runID int64) {
	status := PanelUpdateStatus{
		RunID: strconv.FormatInt(runID, 10),
		State: updateStatePending,
	}
	data, _ := json.Marshal(status)
	_ = os.WriteFile(config.GetUpdateStatusFilePath(), data, 0o600)
}

func writeFailedStatus(runID int64) {
	status := PanelUpdateStatus{
		RunID:      strconv.FormatInt(runID, 10),
		State:      updateStateFailed,
		ExitCode:   1,
		FinishedAt: time.Now().Unix(),
	}
	data, _ := json.Marshal(status)
	_ = os.WriteFile(config.GetUpdateStatusFilePath(), data, 0o600)
}

func restartScript(runID int64, target, previousBin, previousMeta, currentMeta, statusFile, service string, panelPID int) string {
	return fmt.Sprintf(`#!/bin/sh
set -u
status() {
  code="$2"; message="$3"
  message=$(printf '%%s' "$message" | tr -d '\r\n' | tr -d '"\\')
  printf '{"runId":"%s","state":"%%s","exitCode":%%d,"finishedAt":%%d}' "$1" "$code" "$(date +%%s)" > "%s.tmp"
  mv -f "%s.tmp" "%s"
}
restart() {
  if command -v systemctl >/dev/null 2>&1; then systemctl restart %s && return 0; fi
  if command -v rc-service >/dev/null 2>&1; then rc-service %s restart && return 0; fi
  if command -v service >/dev/null 2>&1; then service %s restart && return 0; fi
  return 1
}
sleep 1
if kill -USR2 "%d" 2>/dev/null; then
  sleep 2
  if kill -0 "%d" 2>/dev/null; then
    status success 0 "panel re-executed"
    exit 0
  fi
fi
if restart; then
  status success 0 "panel restarted"
  exit 0
fi
cp -f %s %s 2>/dev/null || true
cp -f %s %s 2>/dev/null || true
if restart; then
  status failed 1 "panel restart failed; previous binary restored"
  exit 1
fi
status failed 1 "panel restart failed; previous binary restored but the panel needs a manual restart"
exit 1
`, strconv.FormatInt(runID, 10), statusFile, statusFile, statusFile,
		shellQuote(service), shellQuote(service), shellQuote(service), panelPID, panelPID,
		shellQuote(previousBin), shellQuote(target), shellQuote(previousMeta), shellQuote(currentMeta))
}

func launchRestartScript(runID int64, target, previousBin, previousMeta, currentMeta string) error {
	statusFile := config.GetUpdateStatusFilePath()
	scriptPath := filepath.Join(repoUpdateDir(), ".restart.sh")
	service := strings.TrimSpace(os.Getenv("XUI_SERVICE_NAME"))
	if service == "" {
		service = "x-ui"
	}
	script := restartScript(runID, target, previousBin, previousMeta, currentMeta, statusFile, service, os.Getpid())
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		return err
	}
	shell, err := exec.LookPath("sh")
	if err != nil {
		return errors.New("sh is required to restart the panel")
	}
	if systemdRun, err := exec.LookPath("systemd-run"); err == nil {
		unit := fmt.Sprintf("x-ui-panel-update-%d", runID)
		cmd := exec.CommandContext(context.Background(), systemdRun,
			"--unit", unit, "--collect", shell, scriptPath)
		if out, err := cmd.CombinedOutput(); err == nil {
			return nil
		} else if !strings.Contains(string(out), "System has not been booted with systemd") &&
			!strings.Contains(string(out), "Failed to connect to bus") {
			logger.Warning("systemd-run panel updater failed, using detached process:", strings.TrimSpace(string(out)))
		}
	}
	cmd := exec.CommandContext(context.Background(), shell, scriptPath)
	cmd.Env = os.Environ()
	setDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start panel restarter: %w", err)
	}
	return cmd.Process.Release()
}
