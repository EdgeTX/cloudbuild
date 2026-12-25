package firmware

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/edgetx/cloudbuild/buildlogs"
)

const (
	// IsolationContainer builds in a container on the worker's own kernel.
	IsolationContainer = "container"
	// IsolationMicroVM builds in a microVM that is only used once.
	IsolationMicroVM = "microvm"
)

// ErrUnknownIsolation is returned for unsupported values of Options.Isolation.
var ErrUnknownIsolation = errors.New("unknown build isolation")

// Options define how builds are run.
type Options struct {
	Isolation string
	CPUs      int // 0: all
	MemoryMiB int // only for microVMs
	DiskMiB   int // only for microVMs
}

// Check reports options that can't work on this machine.
func (o Options) Check() error {
	switch o.Isolation {
	case IsolationContainer:
		return nil
	case IsolationMicroVM:
		return CheckMicroVMSupport()
	}
	return fmt.Errorf("%w %q, use %q or %q",
		ErrUnknownIsolation, o.Isolation, IsolationContainer, IsolationMicroVM)
}

// NewBuilder returns the builder for the source code in workingDir.
func NewBuilder(workingDir string, recorder *buildlogs.Recorder, o Options) Builder {
	cpus := o.CPUs
	if cpus <= 0 {
		cpus = runtime.NumCPU()
	}
	if o.Isolation == IsolationMicroVM {
		return NewMicroVMBuilder(workingDir, recorder, cpus, o.MemoryMiB, o.DiskMiB)
	}
	return NewPodmanBuilder(workingDir, recorder, cpus, 0)
}

type Builder interface {
	PullImage(ctx context.Context, buildContainer string) error
	Build(ctx context.Context, buildContainer string, target string, versionTag string, flags []BuildFlag) ([]byte, error)
}
