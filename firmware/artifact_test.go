package firmware

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadFirmware(t *testing.T) {
	dir := t.TempDir()
	_, err := readFirmware(dir)
	require.ErrorIs(t, err, ErrNoArtifact)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "tx16s.bin"), []byte("bin"), 0o600))
	data, err := readFirmware(dir)
	require.NoError(t, err)
	assert.Equal(t, "bin", string(data))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "tx16s.uf2"), []byte("uf2"), 0o600))
	data, err = readFirmware(dir)
	require.NoError(t, err)
	assert.Equal(t, "uf2", string(data), "uf2 is preferred")
}

func TestReadFirmwareRejectsUnsafeFiles(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(secret, []byte("s3-secret-key: x"), 0o600))

	for name, create := range map[string]func(path string) error{
		"link to a secret": func(path string) error { return os.Symlink(secret, path) },
		"folder":           func(path string) error { return os.Mkdir(path, 0o700) },
		"named pipe":       func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"huge file": func(path string) error {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				return err
			}
			return os.Truncate(path, maxFirmwareSize+1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, create(filepath.Join(dir, "firmware.bin")))
			data, err := readFirmware(dir)
			require.Error(t, err)
			assert.Empty(t, data)
		})
	}
}
