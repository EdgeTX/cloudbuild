package run

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/auth"
	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/database"
	"github.com/edgetx/cloudbuild/firmware"
	"github.com/edgetx/cloudbuild/processor"
	"github.com/edgetx/cloudbuild/server"
	"github.com/edgetx/cloudbuild/targets"
	"github.com/edgetx/cloudbuild/usage"
	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

type serverRunner struct {
	opts *config.CloudbuildOpts
	ctx  context.Context
}

func (s *serverRunner) initLogging() {
	log.SetOutput(os.Stdout)
	if s.opts.LogLevel != config.DebugLevel {
		gin.SetMode(gin.ReleaseMode)
	}
	log.SetLevel(s.opts.LogLevel.Level())
	log.Debugln("Logging initialised")
}

func (s *serverRunner) runAPI(cmd *cobra.Command, args []string) {
	s.initLogging()
	if err := database.Migrate(s.opts.DatabaseDSN); err != nil {
		fmt.Printf("failed to migrate database: %s", err)
		os.Exit(1)
	}
	if defs, err := targets.ReadTargetsDef(
		s.opts.TargetsDef,
		s.opts.SourceRepository,
	); err != nil {
		fmt.Printf("failed to read targets: %s", err)
		os.Exit(1)
	} else {
		targets.SetTargets(defs)
	}
	go targets.Updater(
		time.Second*time.Duration(s.opts.TargetsRefreshInterval),
		s.opts.SourceRepository,
	)
	art, err := artifactory.NewFromConfig(s.ctx, s.opts)
	if err != nil {
		fmt.Printf("failed to create artifactory: %s", err)
		os.Exit(1)
	}
	auth, err := auth.NewAuthTokenDBFromConfig(s.opts)
	if err != nil {
		fmt.Printf("failed to create authenticator: %s", err)
		os.Exit(1)
	}
	if s.opts.DatabaseBackup != "" {
		go database.RunBackups(s.ctx, s.opts.DatabaseDSN, s.opts.DatabaseBackup)
	}
	go processor.GarbageCollector(s.opts)
	go art.RunGarbageCollector()
	go art.RunCleanup(s.ctx, artifactory.NewRetentionPolicyFromConfig(s.opts), s.opts.CleanupLeftoverFiles)
	sources, err := usage.NewSourcesFromConfig(s.opts)
	if err != nil {
		fmt.Printf("failed to set up the usage metrics: %s", err)
		os.Exit(1)
	}
	app := server.New(s.ctx, art, auth, processor.NewWorkerDB(s.opts), sources)
	err = app.Start(
		fmt.Sprintf("%s:%d",
			s.opts.HTTPBindAddress,
			s.opts.HTTPBindPort,
		),
		s.opts,
	)
	if err != nil {
		fmt.Printf("failed to start API server: %s", err)
		os.Exit(1)
	}
}

func (s *serverRunner) runWorker(cmd *cobra.Command, args []string) {
	s.initLogging()
	buildOpts := firmware.Options{
		Isolation: s.opts.BuildIsolation,
		CPUs:      int(s.opts.BuildCPUs),
		MemoryMiB: int(s.opts.BuildMemory),
		DiskMiB:   int(s.opts.BuildDisk),
	}
	if err := buildOpts.Check(); err != nil {
		fmt.Printf("cannot run builds: %s\n", err)
		os.Exit(1)
	}
	hostname, err := os.Hostname()
	if err != nil {
		fmt.Printf("failed to get host name: %s\n", err)
		os.Exit(1)
	}
	client, err := processor.NewClient(s.opts.APIURL, s.opts.WorkerToken, hostname)
	if err != nil {
		fmt.Printf("failed to create API client: %s\n", err)
		os.Exit(1)
	}

	processor.CleanupStaleBuilds(s.ctx)

	worker := processor.New(client, s.opts.SourceRepository, buildOpts)
	err = worker.PullImage(s.ctx, s.opts.BuildImage)
	if err != nil {
		fmt.Printf("failed to pre-pull edgetx build image")
		os.Exit(1)
	} else {
		log.Infof("Image downloaded successfully")
	}

	go processor.RunDiagnostics(s.ctx)
	go client.RunHeartbeat(s.ctx)
	go worker.Run()

	// Wait for interrupt signal to gracefully shutdown the server with
	// a timeout of 4 minutes.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down server...")

	ctx, cancel := context.WithTimeout(s.ctx, 4*time.Minute)
	defer cancel()

	if err := worker.Stop(ctx); err != nil {
		log.Fatalf("Worker forced to shutdown: %s", err)
	}
}

type cobraRunFunc func(*cobra.Command, []string)

func (s *serverRunner) makeCmd(use, short string, f cobraRunFunc) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Run:   f,
	}
}

func newServerRunner(ctx context.Context, o *config.CloudbuildOpts) *serverRunner {
	return &serverRunner{
		opts: o,
		ctx:  ctx,
	}
}

func NewAPICommand(s *serverRunner) *cobra.Command {
	cmd := s.makeCmd("api", "Run the API server", s.runAPI)
	s.opts.BindAPIOpts(cmd)
	s.opts.BindDBOpts(cmd)
	s.opts.BindStorageOpts(cmd)
	s.opts.BindCleanupOpts(cmd)
	return cmd
}

func NewWorkerCommand(s *serverRunner) *cobra.Command {
	cmd := s.makeCmd("worker", "Run a cloudbuild worker", s.runWorker)
	s.opts.BindWorkerOpts(cmd)
	return cmd
}

func NewRunCommand(ctx context.Context, o *config.CloudbuildOpts) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the EdgeTX build server",
	}
	o.BindCliOpts(cmd)
	o.BindBuildOpts(cmd)

	s := newServerRunner(ctx, o)
	cmd.AddCommand(NewAPICommand(s))
	cmd.AddCommand(NewWorkerCommand(s))

	return cmd
}
