package targets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"

	semver "github.com/Masterminds/semver/v3"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/storage/memory"
	log "github.com/sirupsen/logrus"
	"golang.org/x/exp/slices"
)

var (
	// global targets pointer.
	targetsDef = atomic.Pointer[TargetsDef]{}

	// absurdly high version.
	NightlyVersion = semver.New(math.MaxUint64, 0, 0, "", "")

	ErrMissingSHA                    = errors.New("missing SHA")
	ErrMissingRef                    = errors.New("missing ref")
	ErrInvalidSchema                 = errors.New("invalid URL schema")
	ErrInvalidValuesVersionSupported = errors.New("values_version_supported for undefined value")
)

type RemoteAPI struct {
	URL  string `json:"url"`
	Path string `json:"json_path"`
}

type Release struct {
	SHA            string   `json:"sha"`
	ExcludeTargets []string `json:"exclude_targets,omitempty"`
	// ExcludeFlags maps an option flag name to the values that this release
	// does not support (computed from the OptionFlag version constraints).
	ExcludeFlags   map[string][]string `json:"exclude_flags,omitempty"`
	BuildContainer string              `json:"build_container,omitempty"`
	SemVer         string              `json:"sem_ver,omitempty"`
	update         bool
	version        *semver.Version
}

type OptionFlag struct {
	BuildFlag string   `json:"build_flag,omitempty"`
	Values    []string `json:"values"`
	// VersionSupported optionally limits the whole flag (every value in this
	// definition) to the releases matching a semver constraint, like
	// Target.VersionSupported (e.g. "< 3.0.0-0").
	VersionSupported *semver.Constraints `json:"version_supported,omitempty"`
	// ValuesVersionSupported optionally limits individual values, as a map
	// from value to constraint (e.g. {"AR": ">= 3.0.0-0"}). Values without an
	// entry are only limited by VersionSupported.
	ValuesVersionSupported map[string]semver.Constraints `json:"values_version_supported,omitempty"`
}

type BuildFlags map[string]string

type Target struct {
	Description      string             `json:"description"`
	Tags             []string           `json:"tags,omitempty"`
	BuildFlags       BuildFlags         `json:"build_flags,omitempty"`
	VersionSupported semver.Constraints `json:"version_supported,omitempty"`
}

type OptionFlags map[string]OptionFlag

type TagDef struct {
	Flags OptionFlags `json:"flags"`
}

type VersionRef struct {
	v semver.Version
}

type TargetsDef struct {
	Releases    map[VersionRef]*Release `json:"releases"`
	OptionFlags OptionFlags             `json:"flags"`
	Tags        map[string]TagDef       `json:"tags"`
	Targets     map[string]*Target      `json:"targets"`
	sourceURL   string
	update      bool
}

func ReadTargetsDefFromBytes(data []byte, repoURL string) (*TargetsDef, error) {
	defs := TargetsDef{}
	if err := json.Unmarshal(data, &defs); err != nil {
		return nil, err
	}
	if err := defs.validateSHA(repoURL); err != nil {
		return nil, err
	}
	return &defs, nil
}

func ReadTargetsDef(targetsURL, repoURL string) (*TargetsDef, error) {
	src, err := url.Parse(targetsURL)
	if err != nil {
		return nil, err
	}
	var (
		bytes  []byte
		update bool
	)
	switch src.Scheme {
	case "", "file":
		log.Debugf("Reading target definitions from file: %s", src.Path)
		bytes, err = os.ReadFile(src.Path)
		if err != nil {
			return nil, err
		}
	case "http", "https":
		log.Debugf("Reading target definitions from URL: %s", src.String())
		if resp, err := http.Get(src.String()); err != nil {
			return nil, err
		} else {
			defer resp.Body.Close()
			if bytes, err = io.ReadAll(resp.Body); err != nil {
				return nil, err
			}
			update = true
		}
	default:
		return nil, ErrInvalidSchema
	}
	defs, err := ReadTargetsDefFromBytes(bytes, repoURL)
	if defs != nil {
		defs.sourceURL = targetsURL
		defs.update = update
	}
	return defs, err
}

func NewVersionRef(v string) (*VersionRef, error) {
	if v == "nightly" {
		return &VersionRef{*NightlyVersion}, nil
	}
	if version, err := semver.NewVersion(v); err != nil {
		return nil, err
	} else {
		return &VersionRef{*version}, nil
	}
}

func (r *VersionRef) String() string {
	v := r.v
	if v == *NightlyVersion {
		return "nightly"
	}
	return v.Original()
}

func (r *VersionRef) UnmarshalText(text []byte) error {
	v, err := NewVersionRef(string(text))
	if err != nil {
		return err
	}
	*r = *v
	return nil
}

func (r VersionRef) MarshalText() ([]byte, error) {
	return []byte(r.String()), nil
}

func (opts OptionFlags) HasOptionValue(name, value string) bool {
	if opt, ok := opts[name]; ok {
		return slices.Contains(opt.Values, value)
	}
	return false
}

// releaseConstraint reports whether value may be used with release r. When
// it may not, the constraint that excludes it is returned: the whole-flag
// one first, then the value's own.
func (opt *OptionFlag) releaseConstraint(value string, r *Release) (bool, string) {
	if opt.VersionSupported != nil && !opt.VersionSupported.Check(r.version) {
		return false, opt.VersionSupported.String()
	}
	if c, ok := opt.ValuesVersionSupported[value]; ok && !c.Check(r.version) {
		return false, c.String()
	}
	return true, ""
}

func (opts OptionFlags) validateValuesVersionSupported(scope string) error {
	for name, opt := range opts {
		for value := range opt.ValuesVersionSupported {
			if !slices.Contains(opt.Values, value) {
				return fmt.Errorf("%s: flag %q, value %q: %w",
					scope, name, value, ErrInvalidValuesVersionSupported)
			}
		}
	}
	return nil
}

func (target *Target) SupportsRelease(r *Release) bool {
	if len(target.VersionSupported.String()) > 0 {
		return target.VersionSupported.Check(r.version)
	}
	return true
}

func (def *TargetsDef) UnmarshalJSON(text []byte) error {
	type targetsDef TargetsDef
	var alias targetsDef

	if err := json.Unmarshal(text, &alias); err != nil {
		return err
	}

	tmp := TargetsDef(alias)
	if err := tmp.fillSemVer(); err != nil {
		return err
	}
	if err := tmp.validateValuesVersionSupported(); err != nil {
		return err
	}
	tmp.fillExcludeTargets()
	tmp.fillExcludeFlags()

	*def = tmp
	return nil
}

func (def *TargetsDef) validateSHA(repoURL string) error {
	return def.updateRefs(repoURL, true)
}

func (def *TargetsDef) updateRefs(repoURL string, failEarly bool) error {
	var (
		tags map[string]string
		err  error
	)

	if repoURL != "" {
		log.Debugf("Listing tags from %s", repoURL)
		tags, err = ListTags(repoURL)
		if err != nil {
			return fmt.Errorf("could not list tags from %s: %w", repoURL, err)
		}
	} else {
		tags = make(map[string]string)
	}

	for k := range def.Releases {
		v := def.Releases[k]
		if v.SHA == "" || v.update {
			tag := k.String()
			if sha, ok := tags[tag]; ok {
				v.SHA = sha
				v.update = true
				log.Debugf("%s -> %s", tag, v.SHA)
			} else if failEarly {
				return fmt.Errorf("%s: %w", tag, ErrMissingSHA)
			} else {
				log.Errorf("could not update %s from %s", tag, repoURL)
			}
		}
	}

	return nil
}

func (def *TargetsDef) fillExcludeTargets() {
	for k := range def.Releases {
		r := def.Releases[k]
		r.ExcludeTargets = make([]string, 0)
		for t := range def.Targets {
			if !def.Targets[t].SupportsRelease(r) {
				r.ExcludeTargets = append(r.ExcludeTargets, t)
			}
		}
		slices.Sort(r.ExcludeTargets)
	}
}

func (def *TargetsDef) validateValuesVersionSupported() error {
	if err := def.OptionFlags.validateValuesVersionSupported("flags"); err != nil {
		return err
	}
	for name, tag := range def.Tags {
		if err := tag.Flags.validateValuesVersionSupported("tags." + name); err != nil {
			return err
		}
	}
	return nil
}

// fillExcludeFlags computes Release.ExcludeFlags: for each release, the flag
// values (global or from any tag) excluded by their flag's version_supported
// or their own values_version_supported constraint.
func (def *TargetsDef) fillExcludeFlags() {
	for k := range def.Releases {
		r := def.Releases[k]
		r.ExcludeFlags = nil
		exclude := func(opts OptionFlags) {
			for name, opt := range opts {
				for _, value := range opt.Values {
					if ok, _ := opt.releaseConstraint(value, r); !ok {
						if r.ExcludeFlags == nil {
							r.ExcludeFlags = make(map[string][]string)
						}
						r.ExcludeFlags[name] = append(r.ExcludeFlags[name], value)
					}
				}
			}
		}
		exclude(def.OptionFlags)
		for _, tag := range def.Tags {
			exclude(tag.Flags)
		}
		for name, values := range r.ExcludeFlags {
			slices.Sort(values)
			r.ExcludeFlags[name] = slices.Compact(values)
		}
	}
}

func (def *TargetsDef) fillSemVer() error {
	for k := range def.Releases {
		r := def.Releases[k]
		if r.SemVer != "" {
			if v, err := semver.NewVersion(r.SemVer); err != nil {
				return err
			} else {
				r.version = v
			}
		} else {
			r.version = &k.v
		}
	}
	return nil
}

func (def *TargetsDef) IsRefSupported(ref string) bool {
	v, err := NewVersionRef(ref)
	if err != nil {
		return false
	}
	_, ok := def.Releases[*v]
	return ok
}

// SupportedRefs returns the names of all releases that can be requested.
func (def *TargetsDef) SupportedRefs() []string {
	refs := make([]string, 0, len(def.Releases))
	for ref := range def.Releases {
		refs = append(refs, ref.String())
	}
	return refs
}

func (def *TargetsDef) IsTargetSupported(name, ref string) bool {
	v, err := NewVersionRef(ref)
	if err != nil {
		return false
	}
	r, ok := def.Releases[*v]
	if !ok {
		return false
	}
	target, ok := def.Targets[name]
	if !ok {
		return false
	}
	return target.SupportsRelease(r)
}

// optionFlagDefs returns the definitions of flag name that apply to target:
// the global one first (if any), followed by those of the target's tags.
func (def *TargetsDef) optionFlagDefs(target, name string) []OptionFlag {
	defs := make([]OptionFlag, 0, 1)
	if opt, ok := def.OptionFlags[name]; ok {
		defs = append(defs, opt)
	}
	if t, ok := def.Targets[target]; ok {
		for _, tag := range t.Tags {
			if tagDef, ok := def.Tags[tag]; ok {
				if opt, ok := tagDef.Flags[name]; ok {
					defs = append(defs, opt)
				}
			}
		}
	}
	return defs
}

// IsOptionFlagSupported reports whether value is a known value of flag name
// for target, regardless of the release.
func (def *TargetsDef) IsOptionFlagSupported(target, name, value string) bool {
	for _, opt := range def.optionFlagDefs(target, name) {
		if slices.Contains(opt.Values, value) {
			return true
		}
	}
	return false
}

// IsOptionFlagSupportedByRelease reports whether value of flag name may be
// used for target at release ref, i.e. no applicable definition listing that
// value has a constraint excluding the release. When it may not, the
// offending constraint is returned (empty if ref is unknown).
func (def *TargetsDef) IsOptionFlagSupportedByRelease(target, name, value, ref string) (bool, string) {
	v, err := NewVersionRef(ref)
	if err != nil {
		return false, ""
	}
	r, ok := def.Releases[*v]
	if !ok {
		return false, ""
	}
	for _, opt := range def.optionFlagDefs(target, name) {
		if !slices.Contains(opt.Values, value) {
			continue
		}
		if ok, c := opt.releaseConstraint(value, r); !ok {
			return false, c
		}
	}
	return true, ""
}

func (def *TargetsDef) GetCommitHashByRef(ref string) string {
	v, err := NewVersionRef(ref)
	if err != nil {
		return ""
	}
	release, ok := def.Releases[*v]
	if !ok {
		return ""
	}
	return release.SHA
}

func (def *TargetsDef) GetTargetBuildFlags(target string) *BuildFlags {
	if t, ok := def.Targets[target]; ok {
		return &t.BuildFlags
	}
	return nil
}

func (def *TargetsDef) GetOptionBuildFlag(target, name string) string {
	if opt, ok := def.OptionFlags[name]; ok {
		return opt.BuildFlag
	}

	if t, ok := def.Targets[target]; ok {
		for _, tag := range t.Tags {
			tagDef, ok := def.Tags[tag]
			if ok {
				if opt, ok := tagDef.Flags[name]; ok {
					return opt.BuildFlag
				}
			}
		}
	}

	return ""
}

func (def *TargetsDef) GetBuildContainer(ref string) string {
	v, err := NewVersionRef(ref)
	if err != nil {
		return ""
	}
	release, ok := def.Releases[*v]
	if !ok {
		return ""
	}
	return release.BuildContainer
}

func (def *TargetsDef) ExcludeTargetsFromRef(ref string) ([]string, error) {
	v, err := NewVersionRef(ref)
	if err != nil {
		return nil, err
	}
	r, ok := def.Releases[*v]
	if !ok {
		return nil, ErrMissingRef
	}
	return r.ExcludeTargets, nil
}

func SetTargets(defs *TargetsDef) {
	targetsDef.Store(defs)
}

func GetTargets() *TargetsDef {
	return targetsDef.Load()
}

func ListTags(repoURL string) (tags map[string]string, err error) {
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{
		Name: "origin",
		URLs: []string{repoURL},
	})

	refs, err := remote.List(&git.ListOptions{
		PeelingOption: git.AppendPeeled,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list remote references: %w", err)
	}

	tags = make(map[string]string)
	for _, ref := range refs {
		if ref.Name().IsTag() {
			shortRef, isPeeled := strings.CutSuffix(ref.Name().Short(), "^{}")
			_, ok := tags[shortRef]
			if !ok || isPeeled {
				tags[shortRef] = ref.Hash().String()
			}
		}
	}

	return tags, nil
}
