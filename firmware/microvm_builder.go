package firmware

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/edgetx/cloudbuild/buildlogs"
	log "github.com/sirupsen/logrus"
)

// maxMicroVMCPUs is the most libkrun supports.
const maxMicroVMCPUs = 16

var (
	ErrWorkerIsRoot = errors.New("microVMs need a worker that doesn't run as root")
	ErrNoMkfs       = errors.New("microVMs need mkfs.ext4 (package e2fsprogs)")
)

// microVMInit runs as root inside the microVM. It mounts the disk with the
// source code, builds as the image's normal user and hands over the firmware.
const microVMInit = `set -e
src=/home/rootless/src
mkdir -p "$src"
mount -o noatime /dev/vda "$src"
cd "$src"
uid=$(id -u "$BUILD_USER")
gid=$(id -g "$BUILD_USER")
home=$(getent passwd "$uid" | cut -d: -f6)
chown -R "$uid:$gid" .
rc=0
if command -v setpriv >/dev/null; then
  as_user() { setpriv --reuid="$uid" --regid="$gid" --init-groups --no-new-privs "$@"; }
else # older images
  as_user() { runuser -u "$(id -un "$uid")" -- "$@"; }
fi
as_user env HOME="${home:-/}" ./tools/build-gh.sh || rc=$?
for f in ./*.uf2 ./*.bin; do
  if [ -f "$f" ] && [ ! -L "$f" ]; then install -m 644 "$f" /out/; fi
done
exit $rc
`

// MicroVMBuilder runs every build in its own microVM (podman with the krun
// runtime), which is thrown away afterwards.
//
// The build scripts are downloaded code, so the microVM gets nothing but the
// source code: no network, no credentials and no rights on the host. The source
// is on a disk image, because builds on a shared folder are much slower.
// The microVM runs under a different (subordinate) user than the worker, so
// even a breakout can't read the worker's configuration.
// MicroVMDirSuffix is added to the name of the source folder for the folder
// with the disk of the microVM. It is next to the source folder, so that the
// worker's cleanup of stale builds finds both.
const MicroVMDirSuffix = "-vm"

type MicroVMBuilder struct {
	*PodmanBuilder
	memoryMiB int
	diskMiB   int
}

func NewMicroVMBuilder(
	workingDir string, recorder *buildlogs.Recorder, cpus, memoryMiB, diskMiB int,
) *MicroVMBuilder {
	return &MicroVMBuilder{
		PodmanBuilder: NewPodmanBuilder(workingDir, recorder, min(cpus, maxMicroVMCPUs), 0),
		memoryMiB:     memoryMiB,
		diskMiB:       diskMiB,
	}
}

// CheckMicroVMSupport reports what is missing to run builds in microVMs.
func CheckMicroVMSupport() error {
	if os.Getuid() == 0 {
		// "--uidmap" would then map to real users instead of subordinate ones
		return ErrWorkerIsRoot
	}
	if _, err := mkfsPath(); err != nil {
		return err
	}
	kvm, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("microVMs need access to /dev/kvm: %w", err)
	}
	return kvm.Close()
}

// mkfsPath finds mkfs.ext4, which is usually not in the PATH of normal users.
func mkfsPath() (string, error) {
	for _, name := range []string{"mkfs.ext4", "/usr/sbin/mkfs.ext4", "/sbin/mkfs.ext4"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", ErrNoMkfs
}

// createDisk creates a disk image containing the source code.
func (builder *MicroVMBuilder) createDisk(ctx context.Context, image string) error {
	mkfs, err := mkfsPath()
	if err != nil {
		return err
	}
	file, err := os.OpenFile(image, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = file.Truncate(int64(builder.diskMiB) * 1024 * 1024)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	output, err := exec.CommandContext(ctx, mkfs, "-q", "-m", "0", "-d", builder.workingDir, image).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, output)
	}
	// The microVM runs under another user. The parent folder is only
	// accessible to the worker, so this doesn't open it to anybody else.
	return os.Chmod(image, 0o666)
}

func (builder *MicroVMBuilder) imageUser(ctx context.Context, buildContainer string) (string, error) {
	output, err := builder.PodmanExecutor(ctx, "image", "inspect", "--format", "{{.Config.User}}", buildContainer)
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, output)
	}
	// may be "user:group"
	user, _, _ := strings.Cut(strings.TrimSpace(output), ":")
	if user == "" {
		user = "root"
	}
	return user, nil
}

func (builder *MicroVMBuilder) microVMArgs(
	ctx context.Context, buildContainer, user, image, outDir, target, versionTag string, flags []BuildFlag,
) []string {
	args := []string{
		"run",
		"--rm",
		"--pull=never",
		"--runtime", "krun",
		"--name", builder.containerName(),
		"--network=none",
		"--user=0",
		"--cap-drop=all",
		// for the files in the image, valid for the subordinate IDs only
		"--cap-add=chown,dac_override,fowner,setgid,setuid",
		"--security-opt=no-new-privileges",
		"--log-driver=none",
		// access to /dev/kvm through the worker's group
		"--group-add=keep-groups",
		// not the worker's own user, see above
		"--uidmap=0:1:65535",
		"--gidmap=0:1:65535",
		fmt.Sprintf("--annotation=krun.cpus=%d", builder.CPULimit),
		fmt.Sprintf("--annotation=krun.ram_mib=%d", builder.memoryMiB),
		"--annotation=krun.disks=/build.img",
		fmt.Sprintf("--volume=%s:/build.img", image),
		fmt.Sprintf("--volume=%s:/out", outDir),
	}
	args = append(args, timeoutArgs(ctx)...)
	args = append(args, builder.envArgs(target, versionTag, flags)...)
	args = append(args, "--env", "BUILD_USER="+user)
	return append(args, buildContainer, "sh", "-c", microVMInit)
}

// removeDir removes the disk and output folders, including files that belong
// to the microVM's user.
func (builder *MicroVMBuilder) removeDir(dir string) {
	if os.RemoveAll(dir) == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), containerCleanupTimeout)
	defer cancel()
	if output, err := builder.PodmanExecutor(ctx, "unshare", "rm", "-rf", dir); err != nil {
		log.Errorf("failed to remove %s: %s: %s", dir, err, output)
	}
}

func (builder *MicroVMBuilder) Build(
	ctx context.Context,
	buildContainer string,
	target string,
	versionTag string,
	flags []BuildFlag,
) ([]byte, error) {
	if err := builder.PullImage(ctx, buildContainer); err != nil {
		return nil, err
	}
	user, err := builder.imageUser(ctx, buildContainer)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect build image: %w", err)
	}

	vmDir := builder.workingDir + MicroVMDirSuffix
	if err := os.Mkdir(vmDir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create microVM folder: %w", err)
	}
	defer builder.removeDir(vmDir)

	image := filepath.Join(vmDir, "build.img")
	if err := builder.createDisk(ctx, image); err != nil {
		return nil, fmt.Errorf("failed to create build disk: %w", err)
	}
	outDir := filepath.Join(vmDir, "out")
	if err := os.Mkdir(outDir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create output folder: %w", err)
	}
	// written by the microVM's user, see createDisk
	if err := os.Chmod(outDir, 0o777); err != nil {
		return nil, fmt.Errorf("failed to open output folder: %w", err)
	}

	args := builder.microVMArgs(ctx, buildContainer, user, image, outDir, target, versionTag, flags)
	output, err := builder.PodmanExecutor(ctx, args...)
	builder.removeContainer()

	builder.recorder.AddStdOut(output)
	log.Debugf("microVM build output: %s", output)
	if err != nil {
		return nil, fmt.Errorf("failed to build: %w", err)
	}
	return readFirmware(outDir)
}
