package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"

	"github.com/mitchellh/mapstructure"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Define a static error.
var ErrInvalidDataType = errors.New("invalid data type, expected string")

type LogLevel log.Level

const (
	DebugLevel = (LogLevel)(log.DebugLevel)
	InfoLevel  = (LogLevel)(log.InfoLevel)
	WarnLevel  = (LogLevel)(log.WarnLevel)
	ErrorLevel = (LogLevel)(log.ErrorLevel)
)

func (ll *LogLevel) Set(value string) error {
	level, err := log.ParseLevel(value)
	*ll = (LogLevel)(level)
	return err
}

func (ll *LogLevel) String() string {
	return (log.Level)(*ll).String()
}

func (ll *LogLevel) Type() string {
	return "LogLevel"
}

func (ll *LogLevel) Level() log.Level {
	return (log.Level)(*ll)
}

func LogLevelDecodeHookFunc() mapstructure.DecodeHookFunc {
	return func(
		f reflect.Type,
		t reflect.Type,
		data any,
	) (any, error) {
		if f.Kind() != reflect.String {
			return data, nil
		}

		if t != reflect.TypeOf(InfoLevel) {
			return data, nil
		}

		str, ok := data.(string)
		if !ok {
			return InfoLevel, fmt.Errorf("%w: got %T", ErrInvalidDataType, data)
		}

		level, err := log.ParseLevel(str)
		if err != nil {
			return InfoLevel, err
		}
		return (LogLevel)(level), nil
	}
}

type CloudbuildOpts struct {
	// General options:
	ConfigPath      string   `mapstructure:"config-path"`
	LogLevel        LogLevel `mapstructure:"log-level"`
	HTTPBindAddress string   `mapstructure:"listen-ip"`
	HTTPBindPort    uint16   `mapstructure:"port"`
	TrustedPlatform string   `mapstructure:"platform"`
	AdminHost       string   `mapstructure:"admin-host"`
	WorkerHost      string   `mapstructure:"worker-host"`
	MetricsURL      string   `mapstructure:"metrics-url"`

	// Database options:
	DatabaseDSN  string `mapstructure:"database-dsn"`
	DatabaseHost string `mapstructure:"database-host"`
	// DatabaseBackup is a file that gets a copy of the SQLite database daily.
	DatabaseBackup string `mapstructure:"database-backup"`

	// Targets options:
	TargetsDef             string `mapstructure:"targets"`
	TargetsRefreshInterval uint32 `mapstructure:"targets-refresh-interval"`

	// Build options:
	BuildImage       string `mapstructure:"build-img"`
	SourceRepository string `mapstructure:"src-repo"`
	BuildIsolation   string `mapstructure:"build-isolation"`
	BuildCPUs        uint16 `mapstructure:"build-cpus"`
	BuildMemory      uint32 `mapstructure:"build-memory"`
	BuildDisk        uint32 `mapstructure:"build-disk"`

	// Worker options:
	APIURL      string `mapstructure:"api-url"`
	WorkerToken string `mapstructure:"worker-token"`

	// Storage options:
	DownloadURL            string `mapstructure:"download-url"`
	StorageType            string `mapstructure:"storage-type"`
	StoragePath            string `mapstructure:"storage-path"`
	StorageS3Bucket        string `mapstructure:"s3-bucket"`
	StorageS3URL           string `mapstructure:"s3-url"`
	StorageS3HostImmutable bool   `mapstructure:"s3-url-immutable"`
	StorageS3AccessKey     string `mapstructure:"s3-access-key"`
	StorageS3SecretKey     string `mapstructure:"s3-secret-key"`

	// Cleanup options:
	RetentionNightlyDays     uint32   `mapstructure:"retention-nightly-days"`
	RetentionPrereleaseDays  uint32   `mapstructure:"retention-prerelease-days"`
	RetentionReleaseDays     uint32   `mapstructure:"retention-release-days"`
	RetentionUnsupportedDays uint32   `mapstructure:"retention-unsupported-days"`
	RetentionKeep            []string `mapstructure:"retention-keep"`
	CleanupLeftoverFiles     bool     `mapstructure:"cleanup-leftover-files"`

	Viper *viper.Viper
}

func NewOpts(v *viper.Viper) *CloudbuildOpts {
	return &CloudbuildOpts{
		Viper:                  v,
		LogLevel:               InfoLevel,
		HTTPBindPort:           3000,
		TargetsDef:             "./targets.json",
		TargetsRefreshInterval: 300,
		BuildImage:             "ghcr.io/edgetx/edgetx-builder",
		SourceRepository:       "https://github.com/EdgeTX/edgetx.git",
		BuildIsolation:         "container",
		BuildMemory:            4096,
		BuildDisk:              6144,
		APIURL:                 "http://localhost:3000",
		DownloadURL:            "http://localhost:3000",
		StorageType:            "FILE_SYSTEM_STORAGE",
		StoragePath:            "/tmp",
	}
}

func (o *CloudbuildOpts) BindCliOpts(c *cobra.Command) {
	c.PersistentFlags().Var(&o.LogLevel, "log-level", "Log level")
	c.PersistentFlags().StringVar(&o.ConfigPath, "config-path", o.ConfigPath, "Config path")
}

func (o *CloudbuildOpts) BindDBOpts(c *cobra.Command) {
	c.PersistentFlags().StringVar(
		&o.DatabaseDSN, "database-dsn", o.DatabaseDSN,
		"Database: file:[path] for SQLite, otherwise a Postgres DSN")
	c.PersistentFlags().StringVar(
		&o.DatabaseHost, "database-host", o.DatabaseHost, "Database host")
}

func (o *CloudbuildOpts) BindStorageOpts(c *cobra.Command) {
	c.PersistentFlags().StringVar(
		&o.StorageType, "storage-type", o.StorageType,
		"Storage type (S3 or FILE_SYSTEM_STORAGE)",
	)
	c.PersistentFlags().StringVar(
		&o.StoragePath, "storage-path", o.StoragePath,
		"Storage path (FILE_SYSTEM_STORAGE)",
	)
	c.PersistentFlags().StringVar(
		&o.StorageS3Bucket, "s3-bucket", o.StorageS3Bucket,
		"S3 bucket",
	)
	c.PersistentFlags().StringVar(
		&o.StorageS3URL, "s3-url", o.StorageS3URL,
		"S3 API URL",
	)
	c.PersistentFlags().BoolVar(
		&o.StorageS3HostImmutable, "s3-url-immutable", o.StorageS3HostImmutable,
		"S3 API URL does not change",
	)
	c.PersistentFlags().StringVar(
		&o.StorageS3AccessKey, "s3-access-key", o.StorageS3AccessKey,
		"Storage access key",
	)
	c.PersistentFlags().StringVar(
		&o.StorageS3SecretKey, "s3-secret-key", o.StorageS3SecretKey,
		"Storage secret key",
	)
}

func (o *CloudbuildOpts) BindCleanupOpts(c *cobra.Command) {
	c.Flags().Uint32Var(
		&o.RetentionNightlyDays, "retention-nightly-days", o.RetentionNightlyDays,
		"Delete nightly builds after this many days (0: never)",
	)
	c.Flags().Uint32Var(
		&o.RetentionPrereleaseDays, "retention-prerelease-days", o.RetentionPrereleaseDays,
		"Delete release candidate builds after this many days (0: never)",
	)
	c.Flags().Uint32Var(
		&o.RetentionReleaseDays, "retention-release-days", o.RetentionReleaseDays,
		"Delete release builds after this many days (0: never)",
	)
	c.Flags().Uint32Var(
		&o.RetentionUnsupportedDays, "retention-unsupported-days", o.RetentionUnsupportedDays,
		"Delete builds of releases missing from the targets definition after this many days (0: never)",
	)
	c.Flags().StringSliceVar(
		&o.RetentionKeep, "retention-keep", o.RetentionKeep,
		"Releases whose builds are never deleted",
	)
	c.Flags().BoolVar(
		&o.CleanupLeftoverFiles, "cleanup-leftover-files", o.CleanupLeftoverFiles,
		"Delete stored firmware files that no build refers to",
	)
}

func (o *CloudbuildOpts) BindBuildOpts(c *cobra.Command) {
	c.PersistentFlags().StringVar(
		&o.BuildImage, "build-img", o.BuildImage, "Build docker image",
	)
	c.Flags().StringVar(
		&o.SourceRepository, "src-repo", o.SourceRepository, "Source repository",
	)
	c.PersistentFlags().StringVar(
		&o.BuildIsolation, "build-isolation", o.BuildIsolation,
		"Run builds in a \"container\" or in a \"microvm\" (podman with krun)",
	)
	c.PersistentFlags().Uint16Var(
		&o.BuildCPUs, "build-cpus", o.BuildCPUs, "CPUs per build (0: all)",
	)
	c.PersistentFlags().Uint32Var(
		&o.BuildMemory, "build-memory", o.BuildMemory, "Memory per microVM build in MiB",
	)
	c.PersistentFlags().Uint32Var(
		&o.BuildDisk, "build-disk", o.BuildDisk, "Disk size per microVM build in MiB",
	)
}

func (o *CloudbuildOpts) BindWorkerOpts(c *cobra.Command) {
	c.Flags().StringVar(
		&o.APIURL, "api-url", o.APIURL, "Address of the API server",
	)
	c.Flags().StringVar(
		&o.WorkerToken, "worker-token", o.WorkerToken,
		"Token of this worker: [AccessKey]-[SecretKey]",
	)
}

func (o *CloudbuildOpts) BindAPIOpts(c *cobra.Command) {
	c.Flags().Uint16VarP(
		&o.HTTPBindPort, "port", "p", o.HTTPBindPort, "HTTP listen port",
	)
	c.Flags().StringVarP(
		&o.HTTPBindAddress, "listen-ip", "l", o.HTTPBindAddress, "HTTP listen IP",
	)
	c.Flags().StringVar(
		&o.DatabaseBackup, "database-backup", o.DatabaseBackup,
		"File to write a copy of the SQLite database to once a day",
	)
	c.Flags().StringVar(
		&o.AdminHost, "admin-host", o.AdminHost,
		"Host name under which admin functions are available (default: all)",
	)
	c.Flags().StringVar(
		&o.WorkerHost, "worker-host", o.WorkerHost,
		"Host name under which workers reach the API (default: all)",
	)
	c.Flags().StringVar(
		&o.MetricsURL, "metrics-url", o.MetricsURL,
		"Prometheus or VictoriaMetrics server that the dashboard shows data from",
	)
	c.Flags().StringVar(
		&o.TargetsDef, "targets", o.TargetsDef, "Targets definition",
	)
	c.Flags().Uint32Var(
		&o.TargetsRefreshInterval, "targets-refresh-interval",
		o.TargetsRefreshInterval, "Targets refresh interval",
	)
	c.Flags().StringVarP(
		&o.DownloadURL, "download-url", "u", o.DownloadURL, "Artifact download URL",
	)
}

func (o *CloudbuildOpts) Unmarshal() error {
	// Unmarshal config into struct
	return o.Viper.Unmarshal(
		o,
		viper.DecodeHook(
			mapstructure.ComposeDecodeHookFunc(
				mapstructure.StringToIPHookFunc(),
				LogLevelDecodeHookFunc(),
			),
		),
	)
}

func (o *CloudbuildOpts) JSON() string {
	bytes, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		panic(err)
	}
	return string(bytes)
}

func InitConfig(v *viper.Viper) func() {
	return func() {
		v.SetEnvPrefix("ebuild")
		v.AutomaticEnv()

		// This normalizes "-" to an underscore in env names.
		v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))

		configPath := v.GetString("config-path")
		if configPath == "" {
			// Default to looking in the working directory of the running process.
			configPath = "."
		}

		switch strings.ToLower(path.Ext(configPath)) {
		case ".json", ".toml", ".yaml", ".yml":
			v.SetConfigFile(configPath)
		default:
			v.AddConfigPath(configPath)
		}

		if err := v.ReadInConfig(); err != nil && !os.IsNotExist(err) {
			var verr viper.ConfigFileNotFoundError
			if !errors.As(err, &verr) {
				fmt.Println("Can't read config:", err)
				os.Exit(1)
			}
		}

		configFile := v.ConfigFileUsed()
		if configFile != "" {
			log.Debugln("Config filename:", configFile)
		}
	}
}
