/*
Copyright 2022 The Tinkerbell Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/zerologr"
	"github.com/peterbourgon/ff/v3"
	"github.com/rs/zerolog"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	cgrecord "k8s.io/client-go/tools/record"
	"k8s.io/component-base/featuregate"
	"k8s.io/klog/v2"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	ipamv1 "sigs.k8s.io/cluster-api/api/ipam/v1beta2"
	"sigs.k8s.io/cluster-api/controllers/clustercache"
	"sigs.k8s.io/cluster-api/controllers/remote"
	capifeatures "sigs.k8s.io/cluster-api/pkg/features"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	infrastructurev1beta1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta1"
	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
	captctrl "github.com/tinkerbell/cluster-api-provider-tinkerbell/controller"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/cluster"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/crdmigration"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machine"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machinepool"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/machinetemplate"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/controller/remediation"
	"github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/build"
	tinkcluster "github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/cluster"
	captconversion "github.com/tinkerbell/cluster-api-provider-tinkerbell/pkg/conversion"
	tinkerbellwebhooks "github.com/tinkerbell/cluster-api-provider-tinkerbell/webhooks"
)

type config struct {
	EnableLeaderElection             bool
	MetricsBindAddress               string
	LeaderElectionNamespace          string
	WatchNamespace                   string
	HealthAddr                       string
	WatchFilterValue                 string
	WebhookCertDir                   string
	TinkerbellClusterConcurrency     int
	TinkerbellMachineConcurrency     int
	TinkerbellMachinePoolConcurrency int
	MaxProvisioningAttempts          int
	TinkerbellHardwareConcurrency    int
	TinkerbellTemplateConcurrency    int
	TinkerbellWorkflowConcurrency    int
	WebhookPort                      int
	SyncPeriod                       time.Duration
	LeaderElectionLeaseDuration      time.Duration
	LeaderElectionRenewDeadline      time.Duration
	LeaderElectionRetryPeriod        time.Duration
	ExternalKubeconfig               string
	SkipCRDMigrationPhases           string
	KubeAPIQPS                       float64
	KubeAPIBurst                     int

	// gates is what --feature-gates sets; the Cluster API feature gates when nil.
	gates featuregate.MutableFeatureGate
}

type tinkerbellClientResult struct {
	Client       client.Client
	External     bool
	WatchManager *tinkcluster.NamespaceWatchManager
}

func main() {
	// Set up logging before any log calls so all startup messages are visible.
	zl := zerolog.New(os.Stdout).Level(zerolog.InfoLevel).With().Caller().Timestamp().Logger()
	ctrl.SetLogger(zerologr.New(&zl))
	klog.SetLogger(ctrl.Log)

	log := ctrl.Log.WithName("setup")

	fs := flag.NewFlagSet("capt", flag.ExitOnError)
	initKlogFlags(fs)

	cfg := &config{}
	cfg.initFlags(fs)

	if err := ff.Parse(fs, os.Args[1:], ff.WithEnvVarNoPrefix(), ff.WithConfigFileParser(ff.PlainParser)); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	if cfg.WatchNamespace != "" {
		log.Info("Watching cluster-api objects only in namespace for reconciliation", "namespace", cfg.WatchNamespace)
	}

	rs, err := newScheme()
	if err != nil {
		log.Error(err, "failed to setup runtime scheme")
		os.Exit(1)
	}

	// Machine and cluster operations can create enough events to trigger the event recorder spam filter
	// Setting the burst size higher ensures all events will be recorded and submitted to the API
	broadcaster := cgrecord.NewBroadcasterWithCorrelatorOptions(cgrecord.CorrelatorOptions{
		BurstSize: 100,
	})
	opts := ctrl.Options{
		Scheme: rs,
		Metrics: metricsserver.Options{
			BindAddress: cfg.MetricsBindAddress,
		},
		LeaderElection:          cfg.EnableLeaderElection,
		LeaderElectionID:        "controller-leader-election-capt",
		LeaderElectionNamespace: cfg.LeaderElectionNamespace,
		LeaseDuration:           &cfg.LeaderElectionLeaseDuration,
		RenewDeadline:           &cfg.LeaderElectionRenewDeadline,
		RetryPeriod:             &cfg.LeaderElectionRetryPeriod,
		HealthProbeBindAddress:  cfg.HealthAddr,
		EventBroadcaster:        broadcaster,
	}

	opts.Cache = cfg.cacheOptions()

	mgr, err := ctrl.NewManager(cfg.withClientLimits(ctrl.GetConfigOrDie()), opts)
	if err != nil {
		log.Error(err, "unable to start manager")
		os.Exit(1)
	}

	// Setup the context that's going to be used in controllers and for the manager.
	ctx := ctrl.SetupSignalHandler()

	if err := cfg.setupReconcilers(ctx, log, rs, mgr); err != nil {
		log.Error(err, "failed to add Tinkerbell Reconcilers")
		os.Exit(1)
	}

	if err := setupWebhooks(mgr); err != nil {
		log.Error(err, "failed to add Tinkerbell Webhooks")
		os.Exit(1)
	}

	if err := addHealthChecks(mgr); err != nil {
		log.Error(err, "failed to add health checks")
		os.Exit(1)
	}

	log.Info("starting manager", "version", build.GitRevision())

	if err := mgr.Start(ctx); err != nil {
		log.Error(err, "problem running manager")
		os.Exit(1)
	}
}

// withClientLimits sets how fast the manager may call the management cluster's API server. The
// defaults of client-go and controller-runtime are far below what one controller per kind with
// ten workers each needs once a cluster has more than a few machines.
func (c *config) withClientLimits(restConfig *rest.Config) *rest.Config {
	restConfig.QPS = float32(c.KubeAPIQPS)
	restConfig.Burst = c.KubeAPIBurst

	return restConfig
}

// cacheOptions are the manager's cache options: --sync-period bounds how long a resource waits
// for its next reconcile without an event, and --watch-namespace limits what is watched.
func (c *config) cacheOptions() cache.Options {
	opts := cache.Options{SyncPeriod: &c.SyncPeriod}

	if c.WatchNamespace != "" {
		opts.DefaultNamespaces = map[string]cache.Config{c.WatchNamespace: {}}
	}

	return opts
}

func (c *config) setupReconcilers(ctx context.Context, log logr.Logger, rs *runtime.Scheme, mgr ctrl.Manager) error {
	log.Info("Setting up kubernetes clients for controllers")

	result, err := c.buildTinkerbellClient(ctx, log, rs, mgr)
	if err != nil {
		return err
	}

	clusterCache, err := setupClusterCache(ctx, mgr, c.WatchFilterValue)
	if err != nil {
		return err
	}

	// GetEventRecorderFor is deprecated in favor of GetEventRecorder, which records
	// events.k8s.io/v1 Events. Cluster API's own controllers still use the old recorder, and so
	// does CAPT until they move.
	recorder := mgr.GetEventRecorderFor("tinkerbell-controller") //nolint:staticcheck // SA1019: see above.

	if err := (&cluster.TinkerbellClusterReconciler{
		Client:           mgr.GetClient(),
		WatchFilterValue: c.WatchFilterValue,
	}).SetupWithManager(ctx, mgr, controller.Options{MaxConcurrentReconciles: c.TinkerbellClusterConcurrency}, rs); err != nil {
		return fmt.Errorf("unable to setup TinkerbellCluster controller:%w", err)
	}

	if err := (&machine.TinkerbellMachineReconciler{
		Client:             mgr.GetClient(),
		TinkerbellClient:   result.Client,
		APIReader:          mgr.GetAPIReader(),
		ExternalTinkerbell: result.External,
		WatchManager:       result.WatchManager,
		Scheme:             rs,
		WatchFilterValue:   c.WatchFilterValue,

		MaxProvisioningAttempts: c.MaxProvisioningAttempts,
		ClusterCache:            clusterCache,
		Recorder:                recorder,
	}).SetupWithManager(ctx, mgr, controller.Options{MaxConcurrentReconciles: c.TinkerbellMachineConcurrency}, rs); err != nil {
		return fmt.Errorf("unable to setup TinkerbellMachine controller:%w", err)
	}

	if err := (&remediation.Reconciler{
		Client:           mgr.GetClient(),
		TinkerbellClient: result.Client,
		ClusterCache:     clusterCache,
		WatchFilterValue: c.WatchFilterValue,
		Recorder:         recorder,
	}).SetupWithManager(ctx, mgr, controller.Options{MaxConcurrentReconciles: c.TinkerbellMachineConcurrency}, rs); err != nil {
		return fmt.Errorf("unable to setup TinkerbellRemediation controller: %w", err)
	}

	// One at a time is plenty: a template is only looked at when it changes and on a resync.
	if err := (&machinetemplate.Reconciler{
		Client:           mgr.GetClient(),
		TinkerbellClient: result.Client,
		WatchFilterValue: c.WatchFilterValue,
	}).SetupWithManager(ctx, mgr, controller.Options{MaxConcurrentReconciles: 1}, rs); err != nil {
		return fmt.Errorf("unable to setup TinkerbellMachineTemplate controller: %w", err)
	}

	if err := c.setupMachinePoolReconciler(ctx, log, rs, mgr); err != nil {
		return err
	}

	skip, err := crdmigration.ParsePhases(c.SkipCRDMigrationPhases)
	if err != nil {
		return fmt.Errorf("reading --skip-crd-migration-phases: %w", err)
	}

	if err := crdmigration.SetupWithManager(ctx, mgr, skip); err != nil {
		return fmt.Errorf("unable to setup the CRD migrator: %w", err)
	}

	return nil
}

// setupMachinePoolReconciler starts the TinkerbellMachinePool controller when the management
// cluster serves Cluster API MachinePools. They are behind Cluster API's MachinePool feature gate,
// and watching a kind that is not served would keep the manager from starting.
func (c *config) setupMachinePoolReconciler(ctx context.Context, log logr.Logger, rs *runtime.Scheme, mgr ctrl.Manager) error {
	if _, err := mgr.GetRESTMapper().RESTMapping(clusterv1.GroupVersion.WithKind("MachinePool").GroupKind(), clusterv1.GroupVersion.Version); err != nil {
		if meta.IsNoMatchError(err) {
			log.Info("Cluster API MachinePools are not served; TinkerbellMachinePools are not reconciled")

			return nil
		}

		return fmt.Errorf("looking up Cluster API MachinePools: %w", err)
	}

	if err := (&machinepool.TinkerbellMachinePoolReconciler{
		Client:           mgr.GetClient(),
		WatchFilterValue: c.WatchFilterValue,
	}).SetupWithManager(ctx, mgr, controller.Options{MaxConcurrentReconciles: c.TinkerbellMachinePoolConcurrency}, rs); err != nil {
		return fmt.Errorf("unable to setup TinkerbellMachinePool controller:%w", err)
	}

	return nil
}

// setupClusterCache gives the controllers access to workload clusters through their
// <cluster>-kubeconfig Secrets, the way Cluster API's own controllers reach them.
func setupClusterCache(ctx context.Context, mgr ctrl.Manager, watchFilterValue string) (clustercache.ClusterCache, error) {
	secretCachingClient, err := client.New(mgr.GetConfig(), client.Options{
		HTTPClient: mgr.GetHTTPClient(),
		Cache:      &client.CacheOptions{Reader: mgr.GetCache()},
	})
	if err != nil {
		return nil, fmt.Errorf("creating the secret caching client: %w", err)
	}

	clusterCache, err := clustercache.SetupWithManager(ctx, mgr, clustercache.Options{
		SecretClient:     secretCachingClient,
		WatchFilterValue: watchFilterValue,
		Client: clustercache.ClientOptions{
			UserAgent: remote.DefaultClusterAPIUserAgent("cluster-api-provider-tinkerbell"),
			Cache: clustercache.ClientCacheOptions{
				// Nodes are all CAPT reads; don't cache ConfigMaps and Secrets of workload clusters.
				DisableFor: []client.Object{&corev1.ConfigMap{}, &corev1.Secret{}},
			},
		},
	}, controller.Options{MaxConcurrentReconciles: 10})
	if err != nil {
		return nil, fmt.Errorf("setting up the cluster cache: %w", err)
	}

	return clusterCache, nil
}

func (c *config) buildTinkerbellClient(ctx context.Context, setupLog logr.Logger, rs *runtime.Scheme, mgr ctrl.Manager) (tinkerbellClientResult, error) {
	tinkClient := mgr.GetClient()

	restConfig, restErr := tinkcluster.RestConfig(c.ExternalKubeconfig)
	if restErr != nil && !errors.Is(restErr, tinkcluster.NoConfigError{}) {
		return tinkerbellClientResult{}, fmt.Errorf("failed to build external Tinkerbell client: %w", restErr)
	}

	if errors.Is(restErr, tinkcluster.NoConfigError{}) {
		setupLog.Info("using local Tinkerbell for CRD operations", "tinkerbellClientMode", "local", "reason", restErr.Error())
		return tinkerbellClientResult{Client: tinkClient}, nil
	}

	setupLog.Info("using external Tinkerbell with JIT per-namespace watches",
		"tinkerbellClientMode", "external",
	)
	directClient, dErr := tinkcluster.NewDirectClient(restConfig, rs)
	if dErr != nil {
		return tinkerbellClientResult{}, fmt.Errorf("failed to create external Tinkerbell client: %w", dErr)
	}
	wm := tinkcluster.NewNamespaceWatchManager(
		restConfig, rs,
		machine.LabelMachineName, machine.LabelMachineNamespace,
	)
	wm.SetContext(ctx)
	return tinkerbellClientResult{Client: directClient, External: true, WatchManager: wm}, nil
}

func setupWebhooks(mgr ctrl.Manager) error {
	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellCluster{}).
		WithValidator(&tinkerbellwebhooks.TinkerbellCluster{}).
		WithConverter(captconversion.NewTinkerbellClusterConverter()).
		Complete(); err != nil {
		return fmt.Errorf("unable to setup TinkerbellCluster webhook:%w", err)
	}

	// TinkerbellClusterTemplate is v1beta2-only, so it has no converter.
	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellClusterTemplate{}).
		WithValidator(&tinkerbellwebhooks.TinkerbellClusterTemplate{}).
		Complete(); err != nil {
		return fmt.Errorf("unable to setup TinkerbellClusterTemplate webhook:%w", err)
	}

	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellMachine{}).
		WithValidator(&tinkerbellwebhooks.TinkerbellMachine{}).
		WithConverter(captconversion.NewTinkerbellMachineConverter()).
		Complete(); err != nil {
		return fmt.Errorf("unable to setup TinkerbellMachine webhook:%w", err)
	}

	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellMachineTemplate{}).
		WithValidator(&tinkerbellwebhooks.TinkerbellMachineTemplate{}).
		WithConverter(captconversion.NewTinkerbellMachineTemplateConverter()).
		Complete(); err != nil {
		return fmt.Errorf("unable to setup TinkerbellMachineTemplate webhook:%w", err)
	}

	// TinkerbellMachinePool and TinkerbellMachinePoolTemplate are v1beta2-only, so they have no
	// converter.
	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellMachinePool{}).
		WithValidator(&tinkerbellwebhooks.TinkerbellMachinePool{}).
		Complete(); err != nil {
		return fmt.Errorf("unable to setup TinkerbellMachinePool webhook:%w", err)
	}

	if err := ctrl.NewWebhookManagedBy(mgr, &infrastructurev1.TinkerbellMachinePoolTemplate{}).
		WithValidator(&tinkerbellwebhooks.TinkerbellMachinePoolTemplate{}).
		Complete(); err != nil {
		return fmt.Errorf("unable to setup TinkerbellMachinePoolTemplate webhook:%w", err)
	}

	return nil
}

func addHealthChecks(mgr ctrl.Manager) error {
	if err := mgr.AddReadyzCheck("webhook", mgr.GetWebhookServer().StartedChecker()); err != nil {
		return fmt.Errorf("unable to create ready check: %w", err)
	}

	if err := mgr.AddHealthzCheck("webhook", mgr.GetWebhookServer().StartedChecker()); err != nil {
		return fmt.Errorf("unable to create healthz check: %w", err)
	}

	return nil
}

func (c *config) initFlags(fs *flag.FlagSet) { //nolint:funlen
	fs.StringVar(
		&c.MetricsBindAddress,
		"metrics-bind-addr",
		"localhost:8080",
		"The address the metric endpoint binds to.",
	)

	fs.BoolVar(
		&c.EnableLeaderElection,
		"leader-elect",
		false,
		"Enable leader election for controller manager. Enabling this will ensure there is only one active controller manager.",
	)

	fs.DurationVar(
		&c.LeaderElectionLeaseDuration,
		"leader-elect-lease-duration",
		15*time.Second,
		"Interval at which non-leader candidates will wait to force acquire leadership (duration string)",
	)

	fs.DurationVar(
		&c.LeaderElectionRenewDeadline,
		"leader-elect-renew-deadline",
		10*time.Second,
		"Duration that the leading controller manager will retry refreshing leadership before giving up (duration string)",
	)

	fs.DurationVar(
		&c.LeaderElectionRetryPeriod,
		"leader-elect-retry-period",
		2*time.Second,
		"Duration the LeaderElector clients should wait between tries of actions (duration string)",
	)

	fs.StringVar(
		&c.WatchNamespace,
		"namespace",
		"",
		"Namespace that the controller watches to reconcile cluster-api objects. If unspecified, the controller watches for cluster-api objects across all namespaces.",
	)

	fs.StringVar(
		&c.LeaderElectionNamespace,
		"leader-election-namespace",
		"",
		"Namespace that the controller performs leader election in. If unspecified, the controller will discover which namespace it is running in.",
	)

	fs.StringVar(
		&c.WatchFilterValue,
		"watch-filter",
		"",
		fmt.Sprintf("Label value that the controller watches to reconcile cluster-api objects. Label key is always %s. If unspecified, the controller watches for all cluster-api objects.", clusterv1.WatchLabel), //nolint:lll
	)

	fs.IntVar(&c.TinkerbellClusterConcurrency,
		"tinkerbellcluster-concurrency",
		10,
		"Number of TinkerbellClusters to process simultaneously",
	)

	fs.IntVar(&c.TinkerbellMachineConcurrency,
		"tinkerbellmachine-concurrency",
		10,
		"Number of TinkerbellMachines to process simultaneously",
	)

	fs.IntVar(&c.MaxProvisioningAttempts,
		"max-provisioning-attempts",
		machine.DefaultMaxProvisioningAttempts,
		"How many Workflows are created to provision a machine before giving up; a failed or timed-out Workflow is recreated until then",
	)

	fs.IntVar(&c.TinkerbellMachinePoolConcurrency,
		"tinkerbellmachinepool-concurrency",
		10,
		"Number of TinkerbellMachinePools to process simultaneously",
	)

	fs.IntVar(&c.TinkerbellHardwareConcurrency,
		"tinkerbell-hardware-concurrency",
		10,
		"Number of Tinkerbell Hardware resources to process simultaneously",
	)

	fs.IntVar(&c.TinkerbellTemplateConcurrency,
		"tinkerbell-template-concurrency",
		10,
		"Number of Tinkerbell Template resources to process simultaneously",
	)

	fs.IntVar(&c.TinkerbellWorkflowConcurrency,
		"tinkerbell-workflow-concurrency",
		10,
		"Number of Tinkerbell Workflow resources to process simultaneously",
	)

	fs.DurationVar(&c.SyncPeriod,
		"sync-period",
		10*time.Minute,
		"The minimum interval at which watched resources are reconciled (e.g. 15m)",
	)

	fs.IntVar(&c.WebhookPort,
		"webhook-port",
		9443,
		"Webhook Server port",
	)

	fs.StringVar(&c.WebhookCertDir,
		"webhook-cert-dir",
		"/tmp/k8s-webhook-server/serving-certs",
		"Webhook Server Certificate Directory, is the directory that contains the server key and certificate",
	)

	fs.StringVar(&c.HealthAddr,
		"health-addr",
		":9440",
		"The address the health endpoint binds to.",
	)

	fs.StringVar(&c.ExternalKubeconfig,
		"external-kubeconfig",
		"/var/run/secrets/external-tinkerbell/kubeconfig",
		"Path to a kubeconfig file for an external Tinkerbell cluster.",
	)

	fs.Float64Var(&c.KubeAPIQPS,
		"kube-api-qps",
		100, //nolint:mnd // the default Cluster API uses for its own managers
		"Maximum queries per second from the controller client to the Kubernetes API server.",
	)

	fs.IntVar(&c.KubeAPIBurst,
		"kube-api-burst",
		200, //nolint:mnd // the default Cluster API uses for its own managers
		"Maximum number of queries that should be allowed in one burst from the controller client to the Kubernetes API server.",
	)

	fs.StringVar(&c.SkipCRDMigrationPhases,
		"skip-crd-migration-phases",
		"",
		"Comma-separated list of CRD migration phases to skip. Valid values are: StorageVersionMigration, CleanupManagedFields.",
	)

	gates := c.gates
	if gates == nil {
		gates = capifeatures.MutableGates
	}

	fs.Var(featureGatesFlag{gates: gates},
		"feature-gates",
		"A set of key=value pairs that describe feature gates for various features. "+
			"CAPT consumes no gates itself; the flag is accepted so management tooling such as the "+
			"Cluster API operator can set the standard Cluster API gates uniformly across providers. "+
			"Options are:\n"+strings.Join(capifeatures.MutableGates.KnownFeatures(), "\n"))
}

// featureGatesFlag adapts mutable feature gates to the standard library's
// flag.Value, which featuregate.MutableFeatureGate does not satisfy on its own
// (no String method on the interface).
type featureGatesFlag struct {
	gates featuregate.MutableFeatureGate
}

func (f featureGatesFlag) Set(value string) error {
	if err := f.gates.Set(value); err != nil {
		return fmt.Errorf("setting feature gates: %w", err)
	}

	return nil
}

func (f featureGatesFlag) String() string {
	if s, ok := f.gates.(fmt.Stringer); ok {
		return s.String()
	}

	return ""
}

// initKlogFlags registers klog flags and opts into the new klog behavior so
// that -stderrthreshold is honored even when -logtostderr=true (the default).
// Ref: kubernetes/klog#212, kubernetes/klog#432.
func initKlogFlags(fs *flag.FlagSet) {
	klog.InitFlags(fs)
	_ = fs.Set("legacy_stderr_threshold_behavior", "false")
	_ = fs.Set("stderrthreshold", "INFO")
}

// newScheme returns a runtime.Scheme with all CAPT needed schemes added.
func newScheme() (*runtime.Scheme, error) {
	rs := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(rs); err != nil {
		return nil, fmt.Errorf("failed to add client-go scheme: err: %w", err)
	}
	// The CRD migrator reads and patches the provider's own CustomResourceDefinitions.
	if err := apiextensionsv1.AddToScheme(rs); err != nil {
		return nil, fmt.Errorf("failed to add apiextensions scheme: err: %w", err)
	}
	if err := infrastructurev1beta1.AddToScheme(rs); err != nil {
		return nil, fmt.Errorf("failed to add infrastructure v1beta1 scheme: err: %w", err)
	}
	if err := infrastructurev1.AddToScheme(rs); err != nil {
		return nil, fmt.Errorf("failed to add infrastructure v1beta2 scheme: err: %w", err)
	}
	if err := clusterv1.AddToScheme(rs); err != nil {
		return nil, fmt.Errorf("failed to add clusterv1 scheme: err: %w", err)
	}
	if err := ipamv1.AddToScheme(rs); err != nil {
		return nil, fmt.Errorf("failed to add ipamv1 scheme: err: %w", err)
	}
	if err := captctrl.AddToSchemeTinkerbell(rs); err != nil {
		return nil, fmt.Errorf("failed to add Tinkerbell scheme: err: %w", err)
	}
	if err := captctrl.AddToSchemeBMC(rs); err != nil {
		return nil, fmt.Errorf("failed to add BMC scheme: err: %w", err)
	}
	return rs, nil
}
