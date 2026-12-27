package source_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/buildlogs"
	"github.com/edgetx/cloudbuild/source"
	"github.com/stretchr/testify/assert"
)

func TestFirmwareDownload(t *testing.T) {
	t.Skip()
	sourceDir, err := os.MkdirTemp("/tmp", "source")
	assert.Nil(t, err, "failed to create temp dir for firmware download")
	defer os.RemoveAll(sourceDir)

	repository := "https://github.com/EdgeTX/edgetx.git"
	recorder := buildlogs.NewRecorder()
	firmwareDownloader := source.NewGitDownloader(sourceDir, recorder)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*5)
	defer cancel()
	err = firmwareDownloader.Download(ctx, repository, "8620fe19289c36b574ab68008145a530d589f0fd")
	assert.Nil(t, err, "failed to download repo")
}

func TestGitUsesSettingsOfUser(t *testing.T) {
	home := t.TempDir()
	settings := "[url \"http://mirror.test/\"]\n\tinsteadOf = https://github.com/\n"
	assert.NoError(t, os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(settings), 0o600))
	t.Setenv("HOME", home)

	git := source.DefaultGitExecutor(t.TempDir())
	_, err := git(context.Background(), "git", false, "init")
	assert.NoError(t, err)
	output, err := git(context.Background(), "git", false, "ls-remote", "--get-url", "https://github.com/EdgeTX/edgetx")
	assert.NoError(t, err)
	assert.Equal(t, "http://mirror.test/EdgeTX/edgetx\n", output)
}
