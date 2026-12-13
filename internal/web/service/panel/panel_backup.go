package panel

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/config"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func panelBackupDir() string {
	return filepath.Join(config.GetDBFolderPath(), "backups")
}

// createPanelBackup writes the same consistent database file the panel's
// Backup & Restore produces. The update itself is never applied from it.
func createPanelBackup() (PanelBackup, error) {
	dir := panelBackupDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return PanelBackup{}, err
	}
	dbData, err := (&service.ServerService{}).GetDb()
	if err != nil {
		return PanelBackup{}, fmt.Errorf("database backup: %w", err)
	}
	ext := ".db"
	if database.IsPostgres() {
		ext = ".dump"
	}
	now := time.Now().UTC()
	name := "panel-" + now.Format("20060102-150405") + ext
	for i := 1; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
			break
		}
		name = fmt.Sprintf("panel-%s-%d%s", now.Format("20060102-150405"), i, ext)
	}
	path := filepath.Join(dir, name)
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return PanelBackup{}, err
	}
	ok := false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := file.Write(dbData); err != nil {
		return PanelBackup{}, err
	}
	if err := file.Close(); err != nil {
		return PanelBackup{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return PanelBackup{}, err
	}
	ok = true
	if err := prunePanelBackups(); err != nil {
		return PanelBackup{}, err
	}
	info, _ := os.Stat(path)
	size := int64(0)
	if info != nil {
		size = info.Size()
	}
	return PanelBackup{Name: name, Size: size, CreatedAt: now.Unix()}, nil
}

func listPanelBackups() ([]PanelBackup, error) {
	dir := panelBackupDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]PanelBackup, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "panel-") {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".db") && !strings.HasSuffix(name, ".dump") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, PanelBackup{Name: name, Size: info.Size(), CreatedAt: info.ModTime().Unix()})
	}
	slices.SortFunc(out, func(a, b PanelBackup) int {
		if a.CreatedAt != b.CreatedAt {
			if a.CreatedAt > b.CreatedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Name, a.Name)
	})
	return out, nil
}

func prunePanelBackups() error {
	backups, err := listPanelBackups()
	if err != nil {
		return err
	}
	for _, backup := range backups[min(len(backups), panelBackupLimit):] {
		_ = os.Remove(filepath.Join(panelBackupDir(), backup.Name))
	}
	// Older releases wrote tar.gz snapshots here; the channel now keeps only
	// database files, so drop those leftovers.
	entries, _ := os.ReadDir(panelBackupDir())
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasPrefix(name, "panel-") &&
			(strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tar.gz.tmp")) {
			_ = os.Remove(filepath.Join(panelBackupDir(), name))
		}
	}
	return nil
}

// copyFile writes src to dst atomically when dst is on the same filesystem.
func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
