package artifactory_test

import (
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/stretchr/testify/assert"
)

func TestClassifyBuildError(t *testing.T) {
	for _, test := range []struct {
		name string
		log  string
		want artifactory.BuildErrorType
	}{
		{"flash", "ld: firmware.elf section `.text' will not fit in region `FLASH'\n" +
			"ld: region `FLASH' overflowed by 1234 bytes\ncollect2: error: ld returned 1 exit status",
			artifactory.ErrorTooBig},
		{"compiler with colors", "\x1b[01m\x1b[K/src/a.cpp:12:5:\x1b[m\x1b[K \x1b[01;31m\x1b[Kerror: " +
			"\x1b[m\x1b[K'Multi_Buffer' was not declared in this scope\r\n", artifactory.ErrorCompile},
		{"missing header", "/src/a.cpp:1:10: fatal error: b.h: No such file or directory",
			artifactory.ErrorCompile},
		{"linker", "a.o: undefined reference to `bt_init'\ncollect2: error: ld returned 1 exit status",
			artifactory.ErrorLink},
		{"full disk", "/src/a.cpp:9:1: fatal error: error writing to /tmp/x.s: No space left on device",
			artifactory.ErrorDisk},
		{"memory", "c++: fatal error: Killed signal terminated program cc1plus\n/src/a.cpp:1:1: error: x",
			artifactory.ErrorMemory},
		{"source", "fatal: unable to access 'https://github.com/EdgeTX/edgetx/': Could not resolve host",
			artifactory.ErrorDownload},
		{"new submodule", "Cloning into '/src/radio/src/thirdparty/new'...\n" +
			"fatal: repository 'http://localhost/Someone/new.git/' not found\n" +
			"fatal: clone of 'https://github.com/Someone/new.git' into submodule path '/src/new' failed\n" +
			"failed to fetch git submodules: exit status 1", artifactory.ErrorSource},
		{"new commit", "fatal: remote error: upload-pack: not our ref 1111111111111111111111111111111111111111",
			artifactory.ErrorSource},
		{"mirror down", "fatal: unable to access 'http://localhost/Someone/new.git/': Failed to connect\n" +
			"failed to fetch git submodules: exit status 1", artifactory.ErrorDownload},
		{"image", "failed to pull container image: exit status 125", artifactory.ErrorDownload},
		{"unknown", "gmake: *** [Makefile:371: firmware-size] Error 2", artifactory.ErrorOther},
		{"empty", "", artifactory.ErrorOther},
	} {
		got := artifactory.ClassifyBuildError(time.Minute, test.log)
		assert.Equal(t, test.want, got, test.name)
	}
	got := artifactory.ClassifyBuildError(artifactory.MaxBuildDuration, "/src/a.cpp:1:1: error: x")
	assert.Equal(t, artifactory.ErrorTimeout, got)
}
