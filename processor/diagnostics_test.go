package processor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseDu(t *testing.T) {
	out := "4096\t/tmp\n123456789\t/home/rootless/.local/share/containers/storage\ngarbage\n"
	assert.Equal(t, map[string]int64{
		"/tmp": 4096,
		"/home/rootless/.local/share/containers/storage": 123456789,
	}, parseDu(out))
	assert.Empty(t, parseDu(""))
}

func TestCountLines(t *testing.T) {
	assert.Equal(t, 0, countLines(""))
	assert.Equal(t, 1, countLines("abc"))
	assert.Equal(t, 3, countLines("a\nb\nc"))
}

func TestCountSourceDirs(t *testing.T) {
	parent := t.TempDir()
	mkdirs := func(names ...string) {
		for _, name := range names {
			assert.NoError(t, os.Mkdir(filepath.Join(parent, name), 0o700))
		}
	}
	count := func() int {
		n, err := countSourceDirs(parent)
		assert.NoError(t, err)
		return n
	}

	assert.Equal(t, 0, count())
	mkdirs("source123", "source123-vm", "other")
	assert.Equal(t, 1, count(), "both folders belong to the same build")
	mkdirs("source456-vm")
	assert.Equal(t, 2, count(), "the source folder of an earlier build is gone, but not the other one")
}
