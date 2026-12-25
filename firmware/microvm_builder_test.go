package firmware

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/buildlogs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errBuild = errors.New("exit status 2")

// newTestBuilder returns a builder whose podman commands are recorded. The
// function run stands in for the microVM and gets its output folder.
func newTestBuilder(t *testing.T, run func(outDir string) error) (*MicroVMBuilder, *[][]string) {
	t.Helper()
	if _, err := mkfsPath(); err != nil {
		t.Skip(err)
	}
	src := filepath.Join(t.TempDir(), "source1")
	require.NoError(t, os.Mkdir(src, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(src, "CMakeLists.txt"), []byte("#"), 0o600))

	var calls [][]string
	builder := NewMicroVMBuilder(src, buildlogs.NewRecorder(), 64, 4096, 16)
	builder.PodmanExecutor = func(_ context.Context, args ...string) (string, error) {
		calls = append(calls, args)
		switch args[0] {
		case "image":
			return "rootless:rootless\n", nil
		case "run":
			for _, arg := range args {
				if dir, ok := strings.CutSuffix(arg, ":/out"); ok {
					return "build log", run(strings.TrimPrefix(dir, "--volume="))
				}
			}
		}
		return "", nil
	}
	return builder, &calls
}

func runArgs(t *testing.T, calls [][]string) []string {
	t.Helper()
	for _, args := range calls {
		if args[0] == "run" {
			return args
		}
	}
	require.Fail(t, "no microVM was started")
	return nil
}

func TestMicroVMBuild(t *testing.T) {
	builder, calls := newTestBuilder(t, func(outDir string) error {
		return os.WriteFile(filepath.Join(outDir, "tx16s.bin"), []byte("firmware"), 0o600)
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	data, err := builder.Build(ctx, "builder:2.12", "tx16s", "v2.12.6", []BuildFlag{NewFlag("PPM_UNIT", "US")})
	require.NoError(t, err)
	assert.Equal(t, "firmware", string(data))
	assert.NoDirExists(t, builder.workingDir+"-vm", "disk is deleted after the build")

	args := runArgs(t, *calls)
	for _, want := range []string{
		"--runtime", "krun", "--network=none", "--cap-drop=all",
		"--security-opt=no-new-privileges", "--uidmap=0:1:65535", "--gidmap=0:1:65535",
		"--annotation=krun.cpus=16", "--annotation=krun.ram_mib=4096",
		"--annotation=krun.disks=/build.img",
		"FLAVOR=tx16s", "EDGETX_VERSION_TAG=v2.12.6", "BUILD_USER=rootless", "builder:2.12",
	} {
		assert.Contains(t, args, want)
	}
	assert.NotContains(t, args, "--privileged")

	var volumes []string
	for _, arg := range args {
		if volume, ok := strings.CutPrefix(arg, "--volume"); ok {
			volumes = append(volumes, strings.TrimPrefix(volume, "="))
		}
	}
	vmDir := builder.workingDir + "-vm"
	assert.Equal(t, []string{vmDir + "/build.img:/build.img", vmDir + "/out:/out"}, volumes,
		"nothing else is shared with the microVM")
}

func TestMicroVMBuildFailure(t *testing.T) {
	builder, calls := newTestBuilder(t, func(string) error { return errBuild })
	_, err := builder.Build(t.Context(), "builder", "tx16s", "nightly", nil)
	require.ErrorIs(t, err, errBuild)
	assert.NoDirExists(t, builder.workingDir+"-vm")
	assert.Equal(t, "rm", (*calls)[len(*calls)-1][0], "microVM is removed")
}

func TestOptionsCheck(t *testing.T) {
	require.NoError(t, Options{Isolation: IsolationContainer}.Check())
	require.ErrorIs(t, Options{Isolation: "vm"}.Check(), ErrUnknownIsolation)
	require.Error(t, Options{}.Check())
}
