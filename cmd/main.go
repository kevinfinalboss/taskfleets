/*
Copyright 2026 Kevin Gomes.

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
	"bufio"
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	// time zones for schedules, as the image has no tzdata
	_ "time/tzdata"

	"golang.org/x/term"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	taskfleetsv1alpha1 "github.com/kevinfinalboss/taskfleets/api/v1alpha1"
	"github.com/kevinfinalboss/taskfleets/internal/config"
	"github.com/kevinfinalboss/taskfleets/internal/controller"
	"github.com/kevinfinalboss/taskfleets/internal/executor"
	"github.com/kevinfinalboss/taskfleets/internal/github"
	"github.com/kevinfinalboss/taskfleets/internal/gitsync"
	"github.com/kevinfinalboss/taskfleets/internal/notify"
	"github.com/kevinfinalboss/taskfleets/internal/runner"
	"github.com/kevinfinalboss/taskfleets/internal/tokens"
	"github.com/kevinfinalboss/taskfleets/internal/web"
	// +kubebuilder:scaffold:imports
)

// defaultRunnerImage ships bash, kubectl, curl and jq for inline scripts.
const defaultRunnerImage = "ghcr.io/kevinfinalboss/taskfleets-runner:latest"

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(taskfleetsv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// nolint:gocyclo
func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hash-password":
			hashPassword()
			return
		case "hash-token":
			hashToken(os.Args[2:])
			return
		case "exec":
			// wraps a step's command in its pod: hides secrets, keeps outputs
			os.Exit(runner.Exec(os.Args[2:]))
		case "install-tools":
			if len(os.Args) != 3 {
				fmt.Fprintln(os.Stderr, "usage: taskfleets install-tools <dir>")
				os.Exit(2)
			}
			if err := runner.InstallTools(os.Args[2]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}

	var metricsAddr string
	var runnerImage string
	var toolsImage string
	var logArchiveURL string
	var demo bool
	var webAddr string
	var adminUser string
	var configPath string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var webhookPort int
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var tlsOpts []func(*tls.Config)
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.IntVar(&webhookPort, "webhook-port", 9443, "Port the webhook server listens on. "+
		"Defaults to 9443. Set -1 to disable the webhook server.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.StringVar(&runnerImage, "runner-image", defaultRunnerImage,
		"Image that runs runbook scripts when a runbook sets no image of its own.")
	flag.StringVar(&toolsImage, "tools-image", "",
		"Image with the taskfleets binary, copied into each step's pod to hide secrets in the logs and collect "+
			"outputs. Defaults to the controller's own image; set to none to run steps without it.")
	flag.StringVar(&logArchiveURL, "log-archive-url", "",
		"VictoriaLogs URL, such as http://victoria-logs.monitoring:9428, to read the logs of runs whose pods are gone.")
	flag.StringVar(&webAddr, "web-bind-address", ":8080",
		"Address the web UI and API listen on. Set to 0 to turn them off.")
	flag.StringVar(&adminUser, "admin-username", "admin",
		"Username of the admin account. Its password comes from TASKFLEETS_ADMIN_PASSWORD.")
	flag.StringVar(&configPath, "config", "",
		"Config file with users, roles and notification channels, usually mounted from a Secret.")
	flag.BoolVar(&demo, "demo", false,
		"Simulate runs instead of creating Jobs. Nothing is executed; meant for public demos.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	opts := zap.Options{
		Development: true,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts
	webhookServerOptions := webhook.Options{
		TLSOpts: webhookTLSOpts,
		Port:    webhookPort,
	}

	if len(webhookCertPath) > 0 {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		webhookServerOptions.CertDir = webhookCertPath
		webhookServerOptions.CertName = webhookCertName
		webhookServerOptions.KeyName = webhookCertKey
	}

	webhookServer := webhook.NewServer(webhookServerOptions)

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// If the certificate is not specified, controller-runtime will automatically
	// generate self-signed certificates for the metrics server. While convenient for development and testing,
	// this setup is not recommended for production.
	//
	// TODO(user): If you enable certManager, uncomment the following lines:
	// - [METRICS-WITH-CERTS] at config/default/kustomization.yaml to generate and use certificates
	// managed by cert-manager for the metrics server.
	// - [PROMETHEUS-WITH-CERTS] at config/prometheus/kustomization.yaml for TLS certification.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "7f764ff1.com",
		// LeaderElectionReleaseOnCancel defines if the leader should step down voluntarily
		// when the Manager ends. This requires the binary to immediately end when the
		// Manager is stopped, otherwise, this setting is unsafe. Setting this significantly
		// speeds up voluntary leader transitions as the new leader don't have to wait
		// LeaseDuration time first.
		//
		// In the default scaffold provided, the program ends immediately after
		// the manager stops, so would be fine to enable this option. However,
		// if you are doing or is intended to do any operation such as perform cleanups
		// after the manager stops then its usage might be unsafe.
		// LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	switch toolsImage {
	case "none":
		toolsImage = ""
	case "":
		if !demo {
			toolsImage = ownImage(mgr.GetAPIReader())
		}
	}
	if toolsImage == "" && !demo {
		setupLog.Info("No tools image: steps run without secret masking and outputs")
	}
	var exec executor.Executor = &executor.JobExecutor{
		Client:      mgr.GetClient(),
		Scheme:      mgr.GetScheme(),
		RunnerImage: runnerImage,
		ToolsImage:  toolsImage,
	}
	pollInterval := 5 * time.Second
	var logs web.LogSource
	if demo {
		setupLog.Info("Demo mode: runs are simulated and nothing is executed")
		demoExec := executor.NewDemoExecutor()
		exec = demoExec
		logs = &web.DemoLogs{Client: mgr.GetClient(), Executor: demoExec}
		// simulated runs last seconds and have no events to wake the controller
		pollInterval = time.Second
		if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			t := time.NewTicker(10 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return nil
				case <-t.C:
					demoExec.Forget(time.Hour)
				}
			}
		})); err != nil {
			setupLog.Error(err, "Failed to add the demo cleanup")
			os.Exit(1)
		}
	} else {
		clientset, err := kubernetes.NewForConfig(mgr.GetConfig())
		if err != nil {
			setupLog.Error(err, "Failed to create the Kubernetes client")
			os.Exit(1)
		}
		podLogs := &web.PodLogs{Client: mgr.GetClient(), Clientset: clientset}
		if logArchiveURL != "" {
			podLogs.Archive = &web.VictoriaLogs{URL: logArchiveURL}
		}
		logs = podLogs
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		setupLog.Error(err, "Failed to load the config file")
		os.Exit(1)
	}
	var githubApp *github.App
	if cfg.GitHub != nil {
		if githubApp, err = github.NewApp(cfg.GitHub.AppID, cfg.GitHub.PrivateKey); err != nil {
			setupLog.Error(err, "Invalid GitHub App in the config")
			os.Exit(1)
		}
	}

	notifier := &notify.Notifier{
		Channels:    cfg.Channels,
		ExternalURL: cfg.ExternalURL,
		Log:         ctrl.Log.WithName("notify"),
	}
	controller.RegisterMetrics(mgr.GetClient())

	if webAddr != "0" {
		auth, err := web.NewAuth(cfg.Users, adminUser, os.Getenv("TASKFLEETS_ADMIN_PASSWORD"),
			[]byte(os.Getenv("TASKFLEETS_SESSION_KEY")), demo)
		if err != nil {
			setupLog.Error(err, "Failed to set up the web UI")
			os.Exit(1)
		}
		server := &web.Server{
			Client: mgr.GetClient(), Auth: auth, Access: cfg, Logs: logs, Addr: webAddr,
			Reader: mgr.GetAPIReader(), TokenNamespace: os.Getenv("POD_NAMESPACE"),
		}
		if !demo {
			server.Choices = &web.ImpersonatingLister{Config: mgr.GetConfig()}
			if ns := os.Getenv("POD_NAMESPACE"); ns != "" {
				server.Audit = web.NewAuditLog(mgr.GetClient(), mgr.GetAPIReader(), ns)
				if err := mgr.Add(server.Audit); err != nil {
					setupLog.Error(err, "Failed to add the audit log")
					os.Exit(1)
				}
			}
		}
		if githubApp != nil {
			server.GitHub = githubApp
		}
		if err := mgr.Add(server); err != nil {
			setupLog.Error(err, "Failed to add the web UI")
			os.Exit(1)
		}
	}
	if err := (&controller.RunReconciler{
		Client:       mgr.GetClient(),
		Scheme:       mgr.GetScheme(),
		Executor:     exec,
		PollInterval: pollInterval,
		Recorder:     mgr.GetEventRecorder("taskfleets"),
		Notifier:     notifier,
		APIReader:    mgr.GetAPIReader(),
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "run")
		os.Exit(1)
	}
	if err := (&controller.ScheduleReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "schedule")
		os.Exit(1)
	}
	gitSources := &controller.GitSourceReconciler{
		Client:   mgr.GetClient(),
		Scheme:   mgr.GetScheme(),
		Reader:   &gitsync.Fetcher{Token: githubToken(githubApp)},
		Recorder: mgr.GetEventRecorder("taskfleets"),
	}
	if githubApp != nil {
		gitSources.PullRequests = githubApp
	}
	if err := gitSources.SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "gitsource")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}

// hashPassword prints a bcrypt hash for the config file. It reads the
// password without echo from a terminal, or a line from stdin.
func hashPassword() {
	var password string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "Password: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		password = string(b)
	} else {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(os.Stderr, "no password on stdin")
			os.Exit(1)
		}
		password = strings.TrimRight(line, "\r\n")
	}
	hash, err := config.HashPassword(password)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(hash)
}

// hashToken prints the hash a Webhook's tokenHash takes. With --new it
// makes a random token too and prints both.
func hashToken(args []string) {
	if len(args) == 1 && args[0] == "--new" {
		tok := tokens.NewSecret()
		fmt.Println("token:", tok)
		fmt.Println("hash: ", tokens.Hash(tok))
		return
	}
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "usage: taskfleets hash-token [--new]   (reads the token from stdin)")
		os.Exit(2)
	}
	var token string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "Token: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		token = string(b)
	} else {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		token = strings.TrimSpace(line)
	}
	if token == "" {
		fmt.Fprintln(os.Stderr, "no token given")
		os.Exit(1)
	}
	fmt.Println(tokens.Hash(token))
}

// ownImage is the image of the container this controller runs in, read
// from its own pod, named by POD_NAME and POD_NAMESPACE.
func ownImage(reader client.Reader) string {
	name, ns := os.Getenv("POD_NAME"), os.Getenv("POD_NAMESPACE")
	if name == "" || ns == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var pod corev1.Pod
	if err := reader.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &pod); err != nil {
		setupLog.Error(err, "Could not read the controller's own pod to find its image")
		return ""
	}
	for _, c := range pod.Spec.Containers {
		if c.Name == "manager" {
			return c.Image
		}
	}
	if len(pod.Spec.Containers) > 0 {
		return pod.Spec.Containers[0].Image
	}
	return ""
}

// githubToken gives clones the App's token for repositories it is installed
// on; other repositories are cloned anonymously, which works when public.
func githubToken(app *github.App) func(ctx context.Context, url string) (string, error) {
	return func(ctx context.Context, url string) (string, error) {
		if app == nil {
			return "", nil
		}
		repo, err := github.ParseURL(url)
		if err != nil {
			return "", err
		}
		tok, err := app.Token(ctx, repo)
		if err != nil {
			setupLog.V(1).Info("cloning anonymously", "repository", repo.String(), "reason", err.Error())
			return "", nil
		}
		return tok, nil
	}
}
