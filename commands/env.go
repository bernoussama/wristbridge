package commands

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WriteEnv creates the settings file with a new key, and leaves an existing one alone.
func WriteEnv(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key) // It never fails.
	_, err = fmt.Fprintf(file, `APP_NAME="Wristbridge"
APP_ENV=local
# Encrypts the linked Huawei account. Losing it means signing in again.
APP_KEY=base64:%s
APP_URL=http://localhost:8000
LOG_CHANNEL=stderr
DATABASE_URL=sqlite:storage/database.sqlite
CACHE_STORE=database
SESSION_DRIVER=database
# The time zone of the watch, which decides where a day starts.
HUAWEI_TZ=%s
# A question fetches new data first when the last sync is older than this. 0 turns that off.
HUAWEI_SYNC_AFTER=5m
`, base64.StdEncoding.EncodeToString(key), localZone())

	return errors.Join(err, file.Close())
}

// localZone names this computer's time zone, or UTC when it can't tell.
func localZone() string {
	name := os.Getenv("TZ")
	if name == "" || name == "UTC" || name == "GMT" {
		// The system's zone says more, where there is one.
		target, _ := filepath.EvalSymlinks("/etc/localtime")
		if _, system, ok := strings.Cut(target, "zoneinfo/"); ok {
			name = system
		}
	}
	if _, err := time.LoadLocation(name); err != nil || name == "" {
		return "UTC"
	}

	return name
}
