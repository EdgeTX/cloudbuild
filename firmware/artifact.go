package firmware

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// maxFirmwareSize is far above any real firmware (about 2 MiB).
const maxFirmwareSize = 64 * 1024 * 1024

var (
	ErrNoArtifact       = errors.New("cannot find build artifact")
	ErrArtifactNotFile  = errors.New("build artifact is not a regular file")
	ErrArtifactTooLarge = errors.New("build artifact is too large")
)

// readFirmware returns the firmware that a build left in dir.
func readFirmware(dir string) ([]byte, error) {
	for _, pattern := range []string{"*.uf2", "*.bin"} {
		found, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return nil, fmt.Errorf("error with pattern %s: %w", pattern, err)
		}
		if len(found) > 0 {
			return readArtifact(found[0])
		}
	}
	return nil, ErrNoArtifact
}

// readArtifact reads a file written by a build. Builds run downloaded code, so
// this must not follow links: a build could otherwise publish any file that the
// worker can read, such as its configuration.
func readArtifact(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to read firmware binary data: %w", err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to read firmware binary data: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrArtifactNotFile, filepath.Base(path))
	}

	data, err := io.ReadAll(io.LimitReader(file, maxFirmwareSize+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read firmware binary data: %w", err)
	}
	if len(data) > maxFirmwareSize {
		return nil, fmt.Errorf("%w: %s", ErrArtifactTooLarge, filepath.Base(path))
	}
	return data, nil
}
