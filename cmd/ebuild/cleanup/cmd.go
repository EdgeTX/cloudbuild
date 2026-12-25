package cleanup

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/storage"
	"github.com/edgetx/cloudbuild/targets"
	"github.com/spf13/cobra"
)

const mb = 1e6

type cleanupRunner struct {
	ctx     context.Context
	opts    *config.CloudbuildOpts
	delete  bool
	verbose bool
}

type refTotal struct {
	jobs   int
	failed int
	bytes  int64
	oldest time.Time
	newest time.Time
}

func (r *cleanupRunner) listExpired(art *artifactory.Artifactory, policy *artifactory.RetentionPolicy) error {
	jobs, err := art.BuildJobsRepository.ListExpired(policy, time.Now())
	if err != nil {
		return err
	}

	var refs []string
	totals := make(map[string]*refTotal)
	all := refTotal{}
	for i := range jobs {
		job := &jobs[i]
		total, ok := totals[job.CommitRef]
		if !ok {
			total = &refTotal{oldest: job.CreatedAt}
			totals[job.CommitRef] = total
			refs = append(refs, job.CommitRef)
		}
		for _, t := range []*refTotal{total, &all} {
			t.jobs++
			if job.Status == artifactory.BuildError {
				t.failed++
			}
			for j := range job.Artifacts {
				t.bytes += job.Artifacts[j].Size
			}
		}
		total.newest = job.CreatedAt
		if r.verbose {
			fmt.Println("expired", job.CommitRef, job.Target, job.Status,
				job.CreatedAt.Format(time.DateOnly), job.ID)
		}
	}

	fmt.Println("Expired builds:")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(w, "release\tbuilds\tof these failed\tMB\tfrom\tto\t")
	for _, ref := range refs {
		t := totals[ref]
		fmt.Fprintf(w, "%s\t%d\t%d\t%.0f\t%s\t%s\t\n", ref, t.jobs, t.failed, float64(t.bytes)/mb,
			t.oldest.Format(time.DateOnly), t.newest.Format(time.DateOnly))
	}
	fmt.Fprintf(w, "total\t%d\t%d\t%.0f\t\t\t\n", all.jobs, all.failed, float64(all.bytes)/mb)
	return w.Flush()
}

func (r *cleanupRunner) listLeftover(art *artifactory.Artifactory) error {
	leftover, unknown, err := art.ListLeftoverFiles(r.ctx, artifactory.MinLeftoverAge)
	if err != nil {
		return err
	}
	size := func(objects []storage.Object) float64 {
		var bytes int64
		for i := range objects {
			bytes += objects[i].Size
		}
		return float64(bytes) / mb
	}
	if r.verbose {
		for i := range leftover {
			fmt.Println("leftover", leftover[i].Name, leftover[i].Size,
				leftover[i].LastModified.Format(time.DateOnly))
		}
	}
	fmt.Printf("\nFirmware files no build refers to: %d, %.0f MB\n", len(leftover), size(leftover))
	fmt.Printf("Other files, never deleted: %d, %.0f MB\n", len(unknown), size(unknown))
	for i := range unknown {
		fmt.Printf("  %q %d bytes %s\n", unknown[i].Name, unknown[i].Size,
			unknown[i].LastModified.Format(time.DateOnly))
	}
	return nil
}

func (r *cleanupRunner) run(art *artifactory.Artifactory) error {
	policy := artifactory.NewRetentionPolicyFromConfig(r.opts)
	if policy.Unsupported > 0 {
		defs, err := targets.ReadTargetsDef(r.opts.TargetsDef, r.opts.SourceRepository)
		if err != nil {
			return fmt.Errorf("failed to read targets: %w", err)
		}
		targets.SetTargets(defs)
		policy.UpdateSupported()
	}
	fmt.Printf("Limits: nightly %d, release candidates %d, releases %d,"+
		" unsupported releases %d days (0: never), always kept: %v\n\n",
		r.opts.RetentionNightlyDays, r.opts.RetentionPrereleaseDays, r.opts.RetentionReleaseDays,
		r.opts.RetentionUnsupportedDays, r.opts.RetentionKeep)

	if !r.delete {
		if err := r.listExpired(art, policy); err != nil {
			return err
		}
		if err := r.listLeftover(art); err != nil {
			return err
		}
		fmt.Println("\nNothing was deleted. Use --delete to delete the expired builds," +
			" and --cleanup-leftover-files to include the firmware files no build refers to.")
		return nil
	}

	result, err := art.DeleteExpiredBuilds(r.ctx, policy)
	fmt.Printf("Expired builds: deleted %d builds and %d files, %.0f MB\n",
		result.Jobs, result.Files, float64(result.Bytes)/mb)
	if err != nil || !r.opts.CleanupLeftoverFiles {
		return err
	}
	result, err = art.DeleteLeftoverFiles(r.ctx, artifactory.MinLeftoverAge)
	fmt.Printf("Files no build refers to: deleted %d, %.0f MB\n", result.Files, float64(result.Bytes)/mb)
	return err
}

func NewCleanupCommand(ctx context.Context, o *config.CloudbuildOpts) *cobra.Command {
	r := &cleanupRunner{ctx: ctx, opts: o}
	cmd := &cobra.Command{
		Use:   "cleanup",
		Short: "List old builds and leftover files, and delete them with --delete",
		Run: func(cmd *cobra.Command, args []string) {
			art, err := artifactory.NewFromConfig(ctx, o)
			if err == nil {
				err = r.run(art)
			}
			if err != nil {
				fmt.Println("cleanup failed:", err)
				os.Exit(1)
			}
		},
	}
	o.BindCliOpts(cmd)
	o.BindDBOpts(cmd)
	o.BindStorageOpts(cmd)
	o.BindCleanupOpts(cmd)
	cmd.Flags().BoolVar(&r.delete, "delete", false, "Delete instead of only listing")
	cmd.Flags().BoolVar(&r.verbose, "verbose", false, "List every build and file")
	return cmd
}
