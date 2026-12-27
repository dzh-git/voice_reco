// Package updater has no download, install or process launch implementation.
package updater

import "errors"

type VersionInfo struct {
	Version      string `json:"version"`
	DownloadURL  string `json:"downloadUrl"`
	ReleaseNotes string `json:"releaseNotes"`
}

func CheckForUpdate() (*VersionInfo, error) {
	return nil, errors.New("updates disabled in offline build")
}
func IsNewer(_, _ string) bool { return false }
func PerformUpdate(_ string, _ func(int)) error {
	return errors.New("updates disabled in offline build")
}
func CleanupOldVersion() {}
