// Package model preserves only the disabled legacy API.
package model

import "errors"

type ProgressCallback func(percent float64, downloaded, total int64)

func Download(_, _, _ string, _ ProgressCallback) error {
	return errors.New("offline build: copy local SenseVoice model beside the executable")
}
