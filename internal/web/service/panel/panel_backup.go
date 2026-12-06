package panel

import (
	"archive/tar"
	"compress/gzip"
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

// createPanelBackup archives the panel data folder plus the current build
// identity before an update. The update itself is not applied from it.
func createPanelBackup(reason string) (PanelBackup, error) {
	dir := panelBackupDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return PanelBackup{}, err
	}
	now := time.Now().UTC()
	name := "panel-" + now.Format("20060102-150405") + ".tar.gz"
	for i := 1; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
			break
		}
		name = fmt.Sprintf("panel-%s-%d.tar.gz", now.Format("20060102-150405"), i)
	}
	path := filepath.Join(dir, name)
	tmp := path + ".tmp"
	file, err := os.Create(tmp)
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
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	writeEntry := func(entryPath, name string, info os.FileInfo, data []byte) error {
		if data == nil {
			var err error
			data, err = os.ReadFile(entryPath)
			if err != nil {
				return err
			}
		}
		hdr := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: now}
		if info != nil {
			hdr.Mode = int64(info.Mode().Perm())
			hdr.ModTime = info.ModTime()
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := writeEntry("", "backup-info.txt", nil, []byte("created="+now.Format(time.RFC3339)+"\nreason="+reason+"\n")); err != nil {
		return PanelBackup{}, err
	}
	dbData, err := (&service.ServerService{}).GetDb()
	if err != nil {
		return PanelBackup{}, fmt.Errorf("database backup: %w", err)
	}
	dbName := "x-ui.db"
	if database.IsPostgres() {
		dbName = "x-ui.dump"
	}
	if err := writeEntry("", "database/"+dbName, nil, dbData); err != nil {
		return PanelBackup{}, err
	}
	root := config.GetDBFolderPath()
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == dir || strings.HasPrefix(path, dir+string(os.PathSeparator)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		// The database entry above is a consistent copy; skip the live SQLite
		// files and their WAL sidecars.
		switch filepath.Base(rel) {
		case "x-ui.db", "x-ui.db-wal", "x-ui.db-shm", "x-ui.dump":
			return nil
		}
		return writeEntry(path, filepath.ToSlash(rel), info, nil)
	})
	if err == nil {
		for _, meta := range []string{currentBuildMetaPath(), previousBuildMetaPath()} {
			if _, statErr := os.Stat(meta); statErr != nil {
				continue
			}
			info, _ := os.Stat(meta)
			if err := writeEntry(meta, "panel-update/"+filepath.Base(meta), info, nil); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = tw.Close()
	} else {
		_ = tw.Close()
	}
	if err == nil {
		err = gz.Close()
	} else {
		_ = gz.Close()
	}
	if err == nil {
		err = file.Close()
	}
	if err != nil {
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
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "panel-") || !strings.HasSuffix(entry.Name(), ".tar.gz") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, PanelBackup{Name: entry.Name(), Size: info.Size(), CreatedAt: info.ModTime().Unix()})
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
