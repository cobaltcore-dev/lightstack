package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/cinder"
	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/internal/compute"
	"github.com/cobaltcore-dev/lightstack/internal/console"
	"github.com/cobaltcore-dev/lightstack/internal/database"
	"github.com/cobaltcore-dev/lightstack/internal/glance"
	"github.com/cobaltcore-dev/lightstack/internal/health"
	"github.com/cobaltcore-dev/lightstack/internal/keystone"
	"github.com/cobaltcore-dev/lightstack/internal/metadata"
	"github.com/cobaltcore-dev/lightstack/internal/middleware"
	"github.com/cobaltcore-dev/lightstack/internal/neutron"
	"github.com/cobaltcore-dev/lightstack/internal/nova"
	"github.com/cobaltcore-dev/lightstack/internal/placement"
	"github.com/cobaltcore-dev/lightstack/internal/teardown"
	"github.com/cobaltcore-dev/lightstack/pkg/cache"
	"github.com/cobaltcore-dev/lightstack/pkg/hypervisor"
	"github.com/cobaltcore-dev/lightstack/pkg/networking"
	"github.com/cobaltcore-dev/lightstack/pkg/paths"
	"github.com/cobaltcore-dev/lightstack/pkg/storage"
	"github.com/gin-gonic/gin"
	zlog "github.com/rs/zerolog/log"
)

var (
	configPath     = flag.String("config", "config/lightstack.yaml", "Path to configuration file")
	migrationsPath = flag.String("migrations", "migrations", "Path to migrations directory")
	printVersion   = flag.Bool("version", false, "Print the build version and exit")
)

// Version identifies the running build in the field: it is stamped at build
// time by the Makefile, the Dockerfile and the release workflow via
// `-ldflags "-X main.Version=<version>"`, and defaults to "dev" otherwise.
// R1 of docs/review/comprehensive-review-report-2026-10-12.md: without this
// variable the ldflags injection silently did nothing, making every shipped
// binary unidentifiable.
var Version = "dev"

func main() {
	// Subcommand dispatch: `lightstack cleanup` runs the SPEC-010 teardown and exits,
	// before flag.Parse (which would otherwise treat the subcommand as a positional).
	if len(os.Args) > 1 && os.Args[1] == "cleanup" {
		runCleanup(os.Args[2:])
		return
	}

	// `lightstack healthcheck` probes this node's identity-port health endpoints and
	// exits 0/1 — a local diagnosis / exec-probe alternative (SPEC-013 FR-011).
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(runHealthcheck(os.Args[2:]))
	}

	// `lightstack migrate` applies pending database migrations and exits. The
	// deploy and upgrade scripts call exactly this (scripts/deploy-single-node.sh,
	// scripts/upgrade-lightstack.sh) — before it existed, the "migrate"
	// positional fell through to flag parsing and silently started the server
	// instead of migrating.
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		os.Exit(runMigrate(os.Args[2:]))
	}

	// `lightstack console-tokens list|purge` inspects and revokes noVNC console tokens
	// (SPEC-021). The projection files under /var/lib/lightstack/console-tokens are
	// readable by hand, but they carry no expiry or ownership — both live in the
	// database, which is what this reads.
	if len(os.Args) > 1 && os.Args[1] == "console-tokens" {
		os.Exit(runConsoleTokens(os.Args[2:]))
	}

	flag.Parse()

	// `lightstack --version` reports the stamped build version and exits, so a
	// node in the field can be identified without its deployment metadata.
	if *printVersion {
		fmt.Println(Version)
		return
	}

	log.Printf("lightstack %s starting", Version)

	// Load configuration
	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}
	if err := checkDatabaseConfig(cfg, true); err != nil {
		log.Fatalf("%v", err)
	}
	// With VXLAN on, one named node holds every router and DHCP namespace (SPEC-033 FR-033).
	if err := cfg.Neutron.CheckNetworkNode(); err != nil {
		log.Fatalf("%v", err)
	}
	// The name this node reserves block-storage rows under while it creates them (FR-033).
	nodeName, err := common.NodeName()
	if err != nil {
		log.Fatalf("Cannot determine the node name: %v; set LIGHTSTACK_NODE_NAME", err)
	}

	// Initialize structured logging
	middleware.InitLogger(&cfg.Logging)

	// Set up Gin mode based on log level
	if cfg.Logging.Level == "debug" {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	// Connect to database with optimized pool settings
	ctx := context.Background()
	poolConfig := newPoolConfig(cfg)

	pool, err := database.Open(ctx, cfg.Database.URL, database.Options{Pool: *poolConfig})
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer pool.Close()

	log.Printf("Database connection established (pool: max=%d, min=%d)", poolConfig.MaxConns, poolConfig.MinConns)

	// Run migrations
	log.Println("Running database migrations...")
	if err := database.MigrateUp(cfg.Database.URL, *migrationsPath); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}
	logDatabaseReady(ctx, pool, cfg.Database.URL, nodeName)

	// Bootstrap the admin account from configuration (SPEC-007 WS-2). Fail-soft:
	// the install-blocking gate is owned by the Helm chart, not the binary.
	if err := keystone.BootstrapAdmin(ctx, pool, cfg.Keystone); err != nil {
		log.Printf("WARNING: admin bootstrap failed: %v", err)
	}

	// Initialize cache
	var cacheInstance *cache.Cache
	if cfg.Cache.Enabled {
		cacheInstance, err = cache.NewCache(cache.Config{
			RedisURL:   cfg.Cache.RedisURL,
			Enabled:    cfg.Cache.Enabled,
			KeyPrefix:  cfg.Cache.KeyPrefix,
			DefaultTTL: cfg.Cache.DefaultTTL,
		})
		if err != nil {
			log.Fatalf("Failed to initialize cache: %v", err)
		}
		log.Printf("Redis cache enabled (prefix: %s, default TTL: %v)", cfg.Cache.KeyPrefix, cfg.Cache.DefaultTTL)
	} else {
		log.Println("Cache disabled")
	}

	// Initialize services
	authService := keystone.NewAuthService(pool, cfg.Keystone.JWTSecret, cfg.Keystone.TokenTTL)
	authService.SetGlanceS3Endpoint(cfg.Glance.S3Endpoint)             // advertise the RGW endpoint in the s3 catalog
	authService.SetRGWCompatTenantIDs(cfg.Keystone.RGWCompatTenantIDs) // RGW-safe project ids in token payloads
	keystoneService := keystone.NewService(pool, authService)

	// Set default libvirt mode if not specified
	libvirtMode := cfg.Nova.LibvirtMode
	if libvirtMode == "" {
		libvirtMode = "stub"
	}
	novaService := nova.NewService(pool, cfg.Nova.LibvirtURI, libvirtMode, cacheInstance)

	// Initialize the hypervisor. In real mode the connection to libvirt is made in the
	// background, and the console socket directory every domain names (SPEC-021 FR-017a) is
	// prepared after every connection, so startup never waits on libvirt (SPEC-031). The only
	// error left is a real-mode libvirt_uri Lightstack cannot honour, which configuration load
	// refuses first; it is fatal anyway, because real mode never runs without a hypervisor
	// (Constitution IV). Stub mode cannot fail here.
	if err := novaService.InitHypervisor(); err != nil {
		log.Fatalf("Failed to initialize hypervisor: %v", err)
	}
	if libvirtMode == "real" {
		log.Printf("Hypervisor started in real mode; connecting to libvirt in the background")
	} else {
		log.Printf("Hypervisor initialized successfully in %s mode", libvirtMode)
	}

	// Set default networking mode if not specified
	networkingMode := cfg.Neutron.NetworkingMode
	if networkingMode == "" {
		networkingMode = "stub"
	}
	neutronService := neutron.NewService(pool, networkingMode, cacheInstance)
	log.Printf("Neutron initialized in %s mode", networkingMode)

	// Health checker for the Kubernetes probes (SPEC-013): readiness gates on the database being
	// reachable and all listeners bound, and in real mode on the hypervisor being able to start guests
	// (SPEC-031 FR-017); liveness is dependency-free. Real-mode networking also gates it on the node's
	// bridge netfilter (SPEC-033 FR-046, research R35): the ports' chains see bridged traffic only with
	// br_netfilter loaded and both bridge-nf-call settings on. Until they hold, readiness fails naming
	// the check — a node that reported ready would pass every port's traffic unfiltered.
	checks := readinessChecks(pool, novaService, libvirtMode)
	if networkingMode != "stub" {
		bridgeNetfilter := networking.NewNodeSettings(networkingMode)
		if err := bridgeNetfilter.Ensure(ctx); err != nil {
			log.Printf("WARNING: bridge netfilter not in force; readiness fails until it is: %v", err)
		}
		checks = append(checks, health.Check{Name: "bridge-netfilter",
			Probe: func(context.Context) error { return bridgeNetfilter.Check() }})
	}
	healthChecker := health.New(zlog.Logger, checks...)

	// Wire up Nova-Neutron integration (so Nova can allocate ports)
	novaService.SetNeutronService(neutronService)

	// Initialize VXLAN if enabled
	var vxlanCoordinator *neutron.VXLANCoordinator
	var nodeRegistry *compute.NodeRegistry

	if cfg.Neutron.VXLANEnabled {
		// Create node registry
		nodeRegistry, err = compute.NewNodeRegistry(
			pool,
			cfg.Compute.NodeID,
			cfg.Compute.TunnelIP,
			cfg.Compute.HeartbeatInterval,
		)
		if err != nil {
			log.Fatalf("Failed to create node registry: %v", err)
		}

		// Register node
		if err := nodeRegistry.RegisterNode(ctx); err != nil {
			log.Fatalf("Failed to register node: %v", err)
		}
		log.Printf("Node registered: %s (tunnel IP: %s)", nodeRegistry.GetHostname(), nodeRegistry.GetTunnelIP())

		// Start heartbeat
		go nodeRegistry.StartHeartbeat(ctx)

		// Create VXLAN manager
		vxlanManager := networking.NewVXLANManager(networkingMode, cfg.Compute.VXLANPort)

		// Create VXLAN coordinator
		vxlanCoordinator = neutron.NewVXLANCoordinator(
			pool,
			vxlanManager,
			nodeRegistry,
			cfg.Neutron.CoordinationPollInterval,
			neutron.VNIRange{Start: cfg.Neutron.VNIRangeStart, End: cfg.Neutron.VNIRangeEnd},
		)

		// Set coordinator in neutron service
		neutronService.SetVXLANCoordinator(vxlanCoordinator)

		// Start coordinator
		go vxlanCoordinator.Start(ctx)

		log.Printf("VXLAN overlay networking enabled (VNI range: %d-%d)", cfg.Neutron.VNIRangeStart, cfg.Neutron.VNIRangeEnd)
	}

	// This node's place in the deployment (SPEC-033 research R26, R27): its name, the network node —
	// itself without VXLAN — and how the node-to-node call reaches the others, which needs the
	// registry, so a single node reaches none.
	neutronService.SetNodes(neutron.NodeOptions{
		Name:        nodeName,
		NetworkNode: cfg.Neutron.NetworkNodeFor(nodeName),
		Registry:    nodeRegistry,
		Port:        cfg.Neutron.Port,
		Secret:      []byte(cfg.Keystone.JWTSecret),
	})
	log.Printf("Node %s; network node %s", nodeName, cfg.Neutron.NetworkNodeFor(nodeName))

	// Initialize metadata service. Guests reach it in their network's DHCP namespace, where the network
	// node's listeners serve its engine (SPEC-033 R29); the host's own listener serves loopback and the
	// tests. In real networking mode the DHCP unit opens and closes the namespace listeners, before the
	// reconciler's first pass opens them.
	mdBind := cfg.Metadata.BindAddress
	if mdBind == "" {
		mdBind = ":8775"
	}
	metadataService := metadata.NewService(pool, mdBind)
	metadataService.SetTrustInstanceHeader(cfg.Metadata.TrustInstanceHeader)
	metadataEngine := newMetadataEngine(metadataService)
	log.Printf("Metadata service initialized (bind %s)", mdBind)
	if cfg.Metadata.TrustInstanceHeader {
		log.Println("WARNING: metadata.trust_instance_header is on: any caller can read any instance's metadata and user-data. Test stacks only.")
	}
	if networkingMode != "stub" {
		neutronService.SetMetadataListeners(metadata.NewListeners(metadataEngine))
	}

	// Real-mode network-state reconciler (SPEC-009 WS-2, SPEC-033 R24–R32): on startup and periodically
	// it converges this node's state to the records both ways — every node its bridges and its bound
	// ports' chains; the network node its routers and networks' DHCP, restarting the dnsmasq that died
	// with the pod and re-opening the metadata listeners — and removes what earlier layouts left. Real
	// networking modes only.
	var networkReconciler *neutron.NetworkReconciler
	if networkingMode != "stub" {
		networkReconciler = neutron.NewNetworkReconciler(neutronService, cfg.Neutron.ReconcileInterval)
		go networkReconciler.Start(ctx)
		// The EFFECTIVE interval, not the configured one: NewNetworkReconciler clamps anything <= 0
		// to 30s, so logging the config made a default deployment print "interval: 0s" and read as
		// though periodic reconciliation were off (cloud-storage#546).
		log.Printf("Real-mode network reconciler started (interval: %s)", networkReconciler.PollInterval())
	}

	// Set default storage mode if not specified
	cinderStorageMode := cfg.Cinder.StorageMode
	if cinderStorageMode == "" {
		cinderStorageMode = "stub"
	}
	cinderService := cinder.NewService(pool, cinderStorageMode, cfg.Cinder.CephPool, cfg.Cinder.CephConf, nodeName)
	log.Printf("Cinder initialized in %s mode", cinderStorageMode)
	// Register this process as a live reservation owner and keep its heartbeat fresh before
	// the sweep runs, so the sweep tells this process's creates from a stopped owner's and a
	// second process sharing the node never reclaims a live sibling's (SPEC-028 FR-033).
	if err := cinderService.RegisterReservationOwner(ctx); err != nil {
		log.Fatalf("Failed to register reservation owner: %v", err)
	}
	go cinderService.StartReservationHeartbeat(ctx)
	// Before the listeners open: no request may meet a volume this node stopped creating.
	cinderService.SweepInterruptedReservations(ctx)
	// Then re-run it periodically: a crashed owner skipped because its heartbeat had not yet
	// expired — a restart within the stale window — is reclaimed once it does.
	sweepCtx, stopReservationSweeper := context.WithCancel(ctx)
	go cinderService.RunReservationSweeper(sweepCtx)

	// Nova creates boot volumes through Cinder (boot-from-new-volume, SPEC-020 FR-025).
	novaService.SetCinderService(cinderService)

	glanceStorageMode := cfg.Glance.StorageMode
	if glanceStorageMode == "" {
		glanceStorageMode = "stub"
	}
	glanceService, err := glance.NewService(
		pool,
		glanceStorageMode,
		cfg.Glance.CephPool,
		cfg.Glance.CephConf,
		storage.S3Options{
			Bucket:             cfg.Glance.S3Bucket,
			Region:             cfg.Glance.S3Region,
			Endpoint:           cfg.Glance.S3Endpoint,
			CABundlePath:       cfg.Glance.S3CABundle,
			InsecureSkipVerify: cfg.Glance.S3InsecureSkipVerify,
			ConnectTimeout:     cfg.Glance.S3ConnectTimeout,
		},
		cacheInstance,
	)
	if err != nil {
		log.Fatalf("Failed to initialize Glance: %v", err)
	}
	log.Printf("Glance initialized in %s mode", glanceStorageMode)

	// Share Glance's image store with Nova so real-mode boots can lazily fetch
	// an S3/RGW-backed image base on this node before staging the overlay (SPEC-014).
	novaService.SetImageStore(glanceService.ImageStore())
	// Cinder fetches the same base before a local create-from-image of an RGW-backed image.
	cinderService.SetImageStore(glanceService.ImageStore())

	// Console tokens (SPEC-021). The store is shared with Nova's console handlers;
	// the reconciler is what actually enforces expiry, because the noVNC proxy
	// resolves whatever entry it finds on disk and never checks a clock. Its
	// startup sweep also clears entries orphaned by an unclean shutdown.
	consoleStore := console.NewStore(pool, paths.ConsoleTokenDir(), cfg.Nova.ConsoleTokenTTL)
	// Real mode only: stub mode refuses console requests (501), and a dev machine
	// may not be able to write /var/lib/lightstack at all.
	if libvirtMode == "real" {
		if err := consoleStore.EnsureDir(); err != nil {
			log.Fatalf("Failed to create console token directory: %v", err)
		}
	}
	novaService.SetConsoleStore(consoleStore)
	novaService.SetConsoleProxyBaseURL(cfg.Nova.ConsoleProxyBaseURL)
	novaService.SetConsoleEnabled(cfg.Nova.ConsolesEnabled())
	// Its own cancellable context so shutdown can stop it before the pool closes.
	// On the process context it would keep sweeping through shutdown and log a
	// reaping failure against a closing pool on every restart.
	consoleCtx, stopConsoleReconciler := context.WithCancel(ctx)
	// Real mode also compares every token with the socket its guest serves now, which
	// catches the console moves that never reach the API: a guest powering itself
	// off, a crash, a restart outside Lightstack.
	var currentSocket console.CurrentSocket
	if libvirtMode == "real" {
		currentSocket = novaService.CurrentConsoleSocket
	}
	go console.NewReconciler(consoleStore, cfg.Nova.ConsoleReconcileInterval, currentSocket).Run(consoleCtx)
	log.Printf("Console tokens: dir=%s ttl=%s reconcile=%s",
		paths.ConsoleTokenDir(), cfg.Nova.ConsoleTokenTTL, cfg.Nova.ConsoleReconcileInterval)

	// How long a guest gets to shut down cleanly before a stop forces it off
	// (SPEC-025 FR-022). A stop is synchronous, so this also bounds how long an
	// os-stop request can take.
	novaService.SetShutdownTimeout(cfg.Nova.ShutdownTimeout)

	// Compute state reconciler (SPEC-025 FR-024b): correct records that claim a
	// server is running when the hypervisor has no guest for it. Real mode only —
	// stub mode has no hypervisor to disagree with.
	//
	// Only drift Lightstack did not cause needs this: every lifecycle action persists its
	// own result, so this catches a crashed guest or one removed out of band. Its own
	// cancellable context so shutdown can stop it before the pool closes: on the
	// process context it would keep sweeping against a closing pool.
	// Runs in EVERY mode, not just real: it owns two sweeps, and only one of them is
	// hypervisor-dependent. Action-history retention applies to any deployment that
	// records actions, which is all of them (SPEC-025 FR-042a). The state sweep
	// short-circuits on its own when there is no hypervisor to compare against.
	stateCtx, stopStateReconciler := context.WithCancel(ctx)
	stateReconciler := nova.NewStateReconciler(novaService, cfg.Nova.StateReconcileInterval).
		WithActionRetention(cfg.Nova.InstanceActionRetention)
	go stateReconciler.Run(stateCtx)
	// The EFFECTIVE interval, after clamping — a deployment configuring 0 would
	// otherwise read as though reconciliation were off.
	log.Printf("Compute state reconciler started (interval: %s, action retention: %s)",
		stateReconciler.Interval(), cfg.Nova.InstanceActionRetention)

	// Initialize placement service
	placementService := placement.NewService()
	log.Println("Placement service initialized")

	// Create HTTP servers for each service
	servers := []*http.Server{
		createKeystoneServer(cfg, keystoneService, authService, healthChecker),
		createNovaServer(cfg, novaService, authService),
		createNeutronServer(cfg, neutronService, authService),
		createCinderServer(cfg, cinderService, authService),
		createGlanceServer(cfg, glanceService, authService),
		createPlacementServer(cfg, placementService, authService),
		createMetadataServer(metadataService, metadataEngine),
	}

	// Bind all listeners up-front so readiness can honestly report "all HTTP
	// listeners are up" only once every bind has succeeded (SPEC-013 FR-001).
	// net.Listen binds synchronously and fails fast on a port clash.
	listeners := make([]net.Listener, len(servers))
	for i, srv := range servers {
		ln, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			log.Fatalf("Failed to bind %s: %v", srv.Addr, err)
		}
		listeners[i] = ln
	}
	// Start all servers. Each goroutine signals just before it begins accepting,
	// so readiness reports "all listeners up" only once every Serve loop is
	// running — not merely once the sockets are bound (PR #70 review). Binding
	// up-front already means connections are backlogged (not refused) in the
	// interim; this closes the scheduler gap before MarkStarted.
	var serving sync.WaitGroup
	serving.Add(len(servers))
	for i, srv := range servers {
		srv, ln := srv, listeners[i] // capture loop variables
		go func() {
			log.Printf("Starting server on %s", srv.Addr)
			serving.Done()
			// Serve always returns non-nil (net/http); the only non-fatal case is
			// ErrServerClosed, which occurs solely during the coordinated shutdown
			// below (all servers, after MarkDraining → /readyz is already 503).
			// Every other Serve error is fatal, so a dead service port always takes
			// the whole process down — process-alive implies all listeners serving,
			// which is why /readyz needn't re-probe the other ports (PR #70 review).
			if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Fatalf("Server failed: %v", err)
			}
		}()
	}
	serving.Wait()
	healthChecker.MarkStarted()

	log.Println("Lightstack started successfully")
	log.Println("  - Keystone (Identity):    http://localhost:35357/v3")
	log.Println("  - Nova (Compute):         http://localhost:8774/v2.1")
	log.Println("  - Neutron (Network):      http://localhost:9696/v2.0")
	log.Println("  - Cinder (Block Storage): http://localhost:8776/v3")
	log.Println("  - Glance (Image):         http://localhost:9292/v2")
	log.Println("  - Placement:              http://localhost:8778")
	log.Println("  - Metadata Service:       http://localhost:8775")

	// Wait for interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down servers...")

	// Flip readiness to not-ready first so the pod leaves the Service before we
	// stop serving (SPEC-013 FR-009). The chart's preStop/terminationGracePeriod
	// governs how long the platform waits for endpoint deregistration.
	healthChecker.MarkDraining()
	if d := drainDelay(); d > 0 {
		log.Printf("Draining: reporting not-ready for %s before shutdown", d)
		time.Sleep(d)
	}

	// Stop service background goroutines before closing HTTP servers
	novaService.Shutdown()
	log.Println("Nova background goroutines stopped")
	stopConsoleReconciler()
	log.Println("Console-token reconciler stopped")

	// Stop VXLAN services
	if vxlanCoordinator != nil {
		vxlanCoordinator.Stop()
		log.Println("VXLAN coordinator stopped")
	}
	if nodeRegistry != nil {
		nodeRegistry.StopHeartbeat()
		log.Println("Node heartbeat stopped")
	}
	if networkReconciler != nil {
		networkReconciler.Stop()
		log.Println("Network reconciler stopped")
	}
	stopStateReconciler()
	log.Println("Compute state reconciler stopped")
	stopReservationSweeper()
	log.Println("Reservation sweeper stopped")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, srv := range servers {
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("Server shutdown error: %v", err)
		}
	}

	// Deregister the reservation owner only now the listeners are closed: a create building
	// its backing during the drain keeps a live owner until it finishes, so a replacement
	// starting meanwhile cannot sweep it.
	cinderService.StopReservationHeartbeat()
	log.Println("Reservation-owner heartbeat stopped")

	log.Println("Lightstack stopped")
}

// subcommandVersionFlag registers -version/--version on a subcommand's FlagSet
// (the flag package accepts one or two leading dashes, so both spellings work)
// and returns it for the post-parse check. Every subcommand answers it with the
// same string `lightstack --version` prints, before loading any configuration:
// identifying the binary in the field must not need a config file or a database
// (P3, PR #103 review — `lightstack migrate --version` used to exit 2).
func subcommandVersionFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("version", false, "Print the build version and exit")
}

// runMigrate executes the `lightstack migrate` subcommand: apply pending
// database migrations and exit, without starting the server — the entry point
// the deploy and upgrade scripts use. `--dry-run` reports pending migrations
// on stdout (printing "No migrations to run" when the schema is current, the
// exact string scripts/upgrade-lightstack.sh greps for). Exit codes: 0
// success or nothing to do, 1 migration or status failure, 2 usage or config
// error.
func runMigrate(args []string) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	cfgPath := fs.String("config", "config/lightstack.yaml", "Path to configuration file")
	migrationsDir := fs.String("migrations", "migrations", "Path to migrations directory")
	dryRun := fs.Bool("dry-run", false, "Report pending migrations without applying them")
	version := subcommandVersionFlag(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	// Answered before the config load: identifying the binary must not depend on
	// a config file or a database (P3, PR #103 review).
	if *version {
		fmt.Println(Version)
		return 0
	}
	// Go's flag parsing stops at the first positional, so
	// `migrate up --config X --dry-run` would silently run a REAL migration
	// against the DEFAULT config with the flags dropped (round-2 review F5).
	// Reject positionals instead; the sibling tool's `lightstack-migrate up`
	// style has no equivalent here.
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "migrate: unexpected argument %q (flags only — no subcommand; see `lightstack migrate --help`)\n", fs.Arg(0))
		return 2
	}

	cfg, err := loadConfigForCLI(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "migrate: failed to load config: %v\n", err)
		return 2
	}
	if err := checkDatabaseConfig(cfg, false); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
		return 2
	}
	middleware.InitLogger(&cfg.Logging)

	if *dryRun {
		status, err := database.GetMigrationStatus(cfg.Database.URL, *migrationsDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
			return 1
		}
		if status.Dirty {
			fmt.Fprintln(os.Stderr, "migrate: database is dirty; manual intervention required")
			return 1
		}
		pending, latest, err := database.PendingSourceMigrations(cfg.Database.URL, *migrationsDir, status.Version)
		if err != nil {
			fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
			return 1
		}
		if pending == 0 {
			fmt.Println("No migrations to run")
			return 0
		}
		fmt.Printf("%d pending migration(s) (current %d, latest %d)\n", pending, status.Version, latest)
		return 0
	}

	if err := database.MigrateUp(cfg.Database.URL, *migrationsDir); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
		return 1
	}
	return 0
}

// loadConfig loads the config and applies state_path as the node-local root.
// The server goes through here — the guarded path, since it signs and
// validates tokens. Every subcommand goes through loadConfigForCLI, which
// applies the same root so it can never act on a different root than the
// server it serves.
func loadConfig(path string) (*common.Config, error) {
	cfg, err := common.LoadConfig(path)
	if err != nil {
		return nil, err
	}
	// Real mode dials libvirt, so a libvirt_uri it cannot honour stops every entry point here,
	// before anything is opened, naming the value and the accepted forms (SPEC-031 FR-009).
	// Stub mode never dials libvirt and does not check it.
	if cfg.Nova.LibvirtMode == "real" {
		if _, err := hypervisor.ParseLibvirtURI(cfg.Nova.LibvirtURI); err != nil {
			return nil, err
		}
	}
	paths.SetBase(cfg.StatePath)
	return cfg, nil
}

// loadConfigForCLI is loadConfig without the secret guard: the CLI
// subcommands (cleanup, console-tokens, migrate) neither sign nor validate
// tokens (see common.LoadConfigForCLI).
func loadConfigForCLI(path string) (*common.Config, error) {
	cfg, err := common.LoadConfigForCLI(path)
	if err != nil {
		return nil, err
	}
	if cfg.Nova.LibvirtMode == "real" {
		if _, err := hypervisor.ParseLibvirtURI(cfg.Nova.LibvirtURI); err != nil {
			return nil, err
		}
	}
	paths.SetBase(cfg.StatePath)
	return cfg, nil
}

// newPoolConfig builds the pgx pool settings, substituting defaults for anything
// the config file omits or sets to a non-positive value.
//
// The defaults are not cosmetic. pgxpool starts a background health-check ticker,
// and time.NewTicker panics on a non-positive interval — so a config without
// database.health_check_period (which is exactly what the Helm chart renders)
// crashed the process at startup. And pgxpool hands MaxConns to its pool as the
// size, which must be at least 1, so a config without database.max_connections
// failed to open the pool at all. Every path that opens a pool must go through
// here; a subcommand that built the struct by hand is how that panic was found.
func newPoolConfig(cfg *common.Config) *database.PoolConfig {
	pc := &database.PoolConfig{
		MaxConns:          int32(cfg.Database.MaxConnections),
		MinConns:          int32(cfg.Database.MinConnections),
		MaxConnLifetime:   cfg.Database.MaxConnLifetime,
		MaxConnIdleTime:   cfg.Database.MaxConnIdleTime,
		HealthCheckPeriod: cfg.Database.HealthCheckPeriod,
	}
	if pc.MaxConns <= 0 {
		pc.MaxConns = 20 // docs/CONFIGURATION.md's documented default
	}
	if pc.MinConns <= 0 {
		pc.MinConns = 2
	}
	if pc.MaxConnLifetime <= 0 {
		pc.MaxConnLifetime = 1 * time.Hour
	}
	if pc.MaxConnIdleTime <= 0 {
		pc.MaxConnIdleTime = 15 * time.Minute
	}
	if pc.HealthCheckPeriod <= 0 {
		pc.HealthCheckPeriod = 1 * time.Minute
	}
	return pc
}

// runConsoleTokens implements the `lightstack console-tokens` subcommand (SPEC-021,
// Article II). list and purge need a database connection — the projection directory
// alone cannot answer "when does this expire" or "whose is it" — so for them it loads
// the config and connects before delegating; usage and help need neither. Exit codes:
// 0 success, 1 operation failed, 2 usage/config error.
func runConsoleTokens(args []string) int {
	// The leading --config is consumed here so the subcommand's own flags stay
	// clean; everything after it belongs to console.RunCLI.
	fs := flag.NewFlagSet("console-tokens", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // usage is console.RunCLI's job, not the flag package's
	cfgPath := fs.String("config", "config/lightstack.yaml", "Path to configuration file")
	version := subcommandVersionFlag(fs)
	if err := fs.Parse(args); err != nil {
		// --help must not need a database: RunCLI prints usage without touching the
		// store, so answer before the config load and connect below.
		if errors.Is(err, flag.ErrHelp) {
			return console.RunCLI(context.Background(), nil, []string{"--help"}, os.Stdout, os.Stderr)
		}
		// Anything else is a misuse. Reporting it beats continuing: flag.Parse stops
		// at the first non-flag argument, so `list --json` never reaches here, and
		// swallowing the error would run the subcommand with the offending flag
		// silently dropped.
		fmt.Fprintf(os.Stderr, "console-tokens: %v\n", err)
		return 2
	}
	// Before the store check: identifying the binary needs no database either.
	if *version {
		fmt.Println(Version)
		return 0
	}
	// Everything after the consumed --config belongs to console.RunCLI.
	rest := fs.Args()
	// Usage, help and an unknown subcommand need no database either, and an operator
	// asking for them may be doing so because the database is down.
	if !console.NeedsStore(rest) {
		return console.RunCLI(context.Background(), nil, rest, os.Stdout, os.Stderr)
	}

	cfg, err := loadConfigForCLI(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "console-tokens: failed to load config: %v\n", err)
		return 2
	}
	if err := checkDatabaseConfig(cfg, false); err != nil {
		fmt.Fprintf(os.Stderr, "console-tokens: %v\n", err)
		return 2
	}
	middleware.InitLogger(&cfg.Logging)

	// A short-lived CLI needs only a couple of connections, but it must still go
	// through newPoolConfig so the health-check ticker gets a positive interval.
	pc := newPoolConfig(cfg)
	pc.MaxConns = 2
	pc.MinConns = 1

	ctx := context.Background()
	// MustExist: inspecting tokens never creates a database; a missing SQLite file is
	// reported, naming its path.
	pool, err := database.Open(ctx, cfg.Database.URL, database.Options{Pool: *pc, MustExist: true})
	if err != nil {
		fmt.Fprintf(os.Stderr, "console-tokens: failed to connect to the database: %v\n", err)
		return 1
	}
	defer pool.Close()

	store := console.NewStore(pool, paths.ConsoleTokenDir(), cfg.Nova.ConsoleTokenTTL)
	return console.RunCLI(ctx, store, rest, os.Stdout, os.Stderr)
}

// checkDatabaseConfig runs the checks every entry point runs right after loading its
// configuration, before it opens anything, so a refusal leaves nothing behind
// (contracts/configuration-and-startup.md §1–§3): the URL, the backend
// LIGHTSTACK_DB_BACKEND declares and — for the server, which runs the networking —
// SQLite's single-node limit.
func checkDatabaseConfig(cfg *common.Config, server bool) error {
	backend, err := database.ParseURL(cfg.Database.URL)
	if err != nil {
		return err
	}
	if err := database.CheckDeclaredBackend(os.Getenv("LIGHTSTACK_DB_BACKEND"), backend); err != nil {
		return err
	}
	if err := database.CheckSQLiteStorageLayout(cfg.Database.URL); err != nil {
		return err
	}
	if server && backend == database.SQLite && cfg.Neutron.VXLANEnabled {
		return errors.New("database.url selects sqlite, but neutron.vxlan_enabled is true; SQLite serves a single node only")
	}
	return nil
}

// readinessChecks are what readiness gates on besides the listeners: the database, and in real
// mode the hypervisor, until it has prepared the console socket directory once (SPEC-031
// FR-017). Stub mode's readiness is unchanged.
func readinessChecks(pool database.DB, novaSvc *nova.Service, libvirtMode string) []health.Check {
	checks := []health.Check{health.DatabaseCheck(pool)}
	if libvirtMode == "real" {
		checks = append(checks, health.Check{Name: "hypervisor", Probe: novaSvc.HypervisorReady})
	}
	return checks
}

// logDatabaseReady writes the line that says which database the server runs on
// (FR-013a): the backend, where it is — never with credentials — the schema version, the
// node name and, on SQLite, the connection settings as read back from a pooled connection.
func logDatabaseReady(ctx context.Context, db database.DB, url, node string) {
	d, err := database.Describe(ctx, db, url)
	if err != nil {
		zlog.Warn().Err(err).Msg("database ready, but describing it failed")
		return
	}
	ev := zlog.Info().Str("backend", string(d.Backend)).Str("location", d.Location).Uint("schema_version", d.SchemaVersion).
		Str("node", node)
	if d.Backend == database.SQLite {
		ev = ev.Str("journal_mode", d.JournalMode).Str("synchronous", d.Synchronous).Bool("foreign_keys", d.ForeignKeys).
			Int("busy_timeout_ms", d.BusyTimeoutMS).Str("txlock", d.TxLock)
	}
	ev.Msg("database ready")
}

// runCleanup executes the `lightstack cleanup` subcommand: the SPEC-010 release teardown
// (issue #53). Exit codes: 0 success, 1 a required class could not be purged
// (fail-closed — the blocking pre-delete hook then aborts uninstall), 2 usage or
// config error.
func runCleanup(args []string) {
	fs := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	cfgPath := fs.String("config", "config/lightstack.yaml", "Path to configuration file")
	dryRun := fs.Bool("dry-run", false, "Enumerate and log what would be purged; delete nothing")
	version := subcommandVersionFlag(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(2)
	}
	if *version {
		fmt.Println(Version)
		os.Exit(0)
	}

	cfg, err := loadConfigForCLI(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cleanup: failed to load config: %v\n", err)
		os.Exit(2)
	}
	if err := checkDatabaseConfig(cfg, false); err != nil {
		fmt.Fprintf(os.Stderr, "cleanup: %v\n", err)
		os.Exit(2)
	}
	middleware.InitLogger(&cfg.Logging)

	if err := teardown.Run(context.Background(), cfg, teardown.Options{DryRun: *dryRun}); err != nil {
		fmt.Fprintf(os.Stderr, "cleanup failed: %v\n", err)
		os.Exit(1)
	}
}

// runHealthcheck implements the `lightstack healthcheck` subcommand (SPEC-013 FR-011):
// a local probe of this node's identity-port endpoints, usable as an exec-probe
// alternative or for host-side diagnosis. Exit codes: 0 ready/live, 1 not-ready
// or unreachable, 2 usage error.
func runHealthcheck(args []string) int {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	live := fs.Bool("live", false, "query /livez instead of /readyz")
	fs.Bool("ready", false, "query /readyz (the default)")
	addr := fs.String("addr", "http://localhost:35357", "base URL of the identity listener")
	version := subcommandVersionFlag(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *version {
		fmt.Println(Version)
		return 0
	}

	path := health.ReadyzPath
	if *live {
		path = health.LivezPath
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(strings.TrimRight(*addr, "/") + path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("%s %d %s\n", path, resp.StatusCode, strings.TrimSpace(string(body)))
	if resp.StatusCode == http.StatusOK {
		return 0
	}
	return 1
}

// maxDrainDelay caps the graceful-shutdown drain pause. LIGHTSTACK_DRAIN_SECONDS is
// operator-supplied and read directly here — outside the chart's render-time
// "drainSeconds < terminationGracePeriodSeconds" guard (e.g. raw manifests or a
// bare binary) — so bound it too: a bad value must never block shutdown for an
// absurd time.
const maxDrainDelay = 5 * time.Minute

// drainDelay returns the graceful-shutdown drain pause from LIGHTSTACK_DRAIN_SECONDS
// (whole seconds; default 0 = no pause), clamped to maxDrainDelay. The chart
// sets it so the pod is removed from the Service before the process stops
// serving (SPEC-013 FR-009). Done in the app (not a preStop `sleep`) so it works
// on minimal/distroless images too.
func drainDelay() time.Duration {
	n, err := strconv.Atoi(os.Getenv("LIGHTSTACK_DRAIN_SECONDS"))
	if err != nil || n <= 0 {
		return 0
	}
	d := time.Duration(n) * time.Second
	if d > maxDrainDelay {
		log.Printf("WARNING: LIGHTSTACK_DRAIN_SECONDS=%d exceeds the %s cap; clamping", n, maxDrainDelay)
		return maxDrainDelay
	}
	return d
}

// newEngine returns the gin engine every server is built on. It trusts no proxy: gin
// otherwise believes X-Forwarded-For and X-Real-IP from any caller, so ClientIP(),
// which the request log records as remote_addr and the s3tokens denial log as
// client_ip, would be whatever address the caller chose. Upstream OpenStack parses
// proxy headers only when told to (oslo.middleware's enable_proxy_headers_parsing, off
// by default).
func newEngine() *gin.Engine {
	r := gin.New()
	if err := r.SetTrustedProxies(nil); err != nil {
		log.Fatalf("gin: %v", err)
	}
	return r
}

func createKeystoneServer(cfg *common.Config, svc *keystone.Service, authService *keystone.AuthService, checker *health.Checker) *http.Server {
	r := newEngine()
	// FIRST, and on the engine rather than only the /v3 group (which keeps
	// its own copy for the test routers): keystone answers in its own error
	// envelope, and NoRoute/NoMethod are engine-level — without this, an
	// unknown path under :35357 rendered the compute envelope and
	// keystoneauth1 degraded it to "Unrecognized schema in response body."
	// (SPEC-031; same placement Neutron's ErrorEnvelope uses.)
	r.Use(common.MarkIdentityErrors)
	r.Use(middleware.ErrorHandlingMiddleware())
	r.Use(middleware.LoggingMiddleware())
	r.Use(middleware.RecoveryMiddleware())
	r.Use(middleware.CORSMiddlewareWithConfig(cfg.Server.CORSAllowedOrigins))
	r.NoRoute(middleware.NotFoundHandler())
	r.HandleMethodNotAllowed = true
	r.NoMethod(middleware.MethodNotAllowedHandler())

	// Unauthenticated k8s health probes + OpenStack /healthcheck alias (SPEC-013),
	// mounted on the identity engine beside the root version route (no auth group).
	checker.Register(r)

	// Root version discovery
	r.GET("/", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"versions": gin.H{
				"values": []gin.H{
					{
						"id":     "v3.14",
						"status": "stable",
						"links": []gin.H{
							{"rel": "self", "href": fmt.Sprintf("http://localhost:%d/v3", cfg.Keystone.Port)},
						},
					},
				},
			},
		})
	})

	svc.RegisterRoutes(r.Group(""), middleware.AuthMiddleware(authService))

	return &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Keystone.Port),
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      common.HTTPWriteTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

func createNovaServer(cfg *common.Config, svc *nova.Service, authService *keystone.AuthService) *http.Server {
	r := newEngine()
	r.Use(middleware.ErrorHandlingMiddleware())
	r.Use(middleware.LoggingMiddleware())
	r.Use(middleware.RecoveryMiddleware())
	r.Use(middleware.CORSMiddlewareWithConfig(cfg.Server.CORSAllowedOrigins))
	r.Use(middleware.AuthMiddleware(authService))
	r.NoRoute(middleware.NotFoundHandler())
	r.HandleMethodNotAllowed = true
	r.NoMethod(middleware.MethodNotAllowedHandler())

	svc.RegisterRoutes(r.Group(""))

	return &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Nova.Port),
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      common.HTTPWriteTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

func createNeutronServer(cfg *common.Config, svc *neutron.Service, authService *keystone.AuthService) *http.Server {
	r := newEngine()
	// FIRST, and on the engine rather than the route group: Neutron answers in its own error
	// envelope, and the paths that need it most do not run inside a group — AuthMiddleware aborts
	// below, and NoRoute/NoMethod are engine-level. Ahead of ErrorHandlingMiddleware so a recovered
	// panic renders through it too (SPEC-024 FR-006/FR-008).
	r.Use(neutron.ErrorEnvelope())
	r.Use(middleware.ErrorHandlingMiddleware())
	r.Use(middleware.LoggingMiddleware())
	r.Use(middleware.RecoveryMiddleware())
	r.Use(middleware.CORSMiddlewareWithConfig(cfg.Server.CORSAllowedOrigins))
	// The node call checks its own node token: registered before the user-token middleware, which a
	// route only gets when it is registered after it (SPEC-033 T210).
	svc.RegisterNodeRoutes(r.Group(""))
	r.Use(middleware.AuthMiddleware(authService))
	r.NoRoute(middleware.NotFoundHandler())
	r.HandleMethodNotAllowed = true
	r.NoMethod(middleware.MethodNotAllowedHandler())

	svc.RegisterRoutes(r.Group(""))

	return &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Neutron.Port),
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      common.HTTPWriteTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

func createCinderServer(cfg *common.Config, svc *cinder.Service, authService *keystone.AuthService) *http.Server {
	r := newEngine()
	r.Use(middleware.ErrorHandlingMiddleware())
	r.Use(middleware.LoggingMiddleware())
	r.Use(middleware.RecoveryMiddleware())
	r.Use(middleware.CORSMiddlewareWithConfig(cfg.Server.CORSAllowedOrigins))
	r.Use(middleware.AuthMiddleware(authService))
	r.NoRoute(middleware.NotFoundHandler())
	r.HandleMethodNotAllowed = true
	r.NoMethod(middleware.MethodNotAllowedHandler())

	svc.RegisterRoutes(r.Group(""))

	return &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Cinder.Port),
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      common.HTTPWriteTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

func createGlanceServer(cfg *common.Config, svc *glance.Service, authService *keystone.AuthService) *http.Server {
	r := newEngine()
	r.Use(middleware.ErrorHandlingMiddleware())
	r.Use(middleware.LoggingMiddleware())
	r.Use(middleware.RecoveryMiddleware())
	r.Use(middleware.CORSMiddlewareWithConfig(cfg.Server.CORSAllowedOrigins))
	r.NoRoute(middleware.NotFoundHandler())
	r.HandleMethodNotAllowed = true
	r.NoMethod(middleware.MethodNotAllowedHandler())

	// Version discovery endpoints (no auth required per OpenStack spec)
	root := r.Group("")
	root.GET("/", svc.GetVersions)
	root.GET("/v2", svc.GetVersionV2)

	// All other routes require authentication and are under /v2
	authGroup := r.Group("/v2")
	authGroup.Use(middleware.AuthMiddleware(authService))
	svc.RegisterRoutes(authGroup)

	return &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Glance.Port),
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       300 * time.Second,
		WriteTimeout:      300 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

func createPlacementServer(cfg *common.Config, svc *placement.Service, authService *keystone.AuthService) *http.Server {
	r := newEngine()
	r.Use(middleware.ErrorHandlingMiddleware())
	r.Use(middleware.LoggingMiddleware())
	r.Use(middleware.RecoveryMiddleware())
	r.Use(middleware.AuthMiddleware(authService))
	r.NoRoute(middleware.NotFoundHandler())
	r.HandleMethodNotAllowed = true
	r.NoMethod(middleware.MethodNotAllowedHandler())

	svc.RegisterRoutes(r.Group(""))

	return &http.Server{
		Addr:              ":8778",
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      common.HTTPWriteTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

// newMetadataEngine is the metadata service's engine, which the host's listener and every network's
// namespace listener serve.
func newMetadataEngine(svc *metadata.Service) *gin.Engine {
	// Guests are identified by their TCP peer address (see metadata.Service); the engine
	// trusts no proxy either, so no forwarding header speaks for the caller in its logs.
	r := newEngine()
	r.Use(middleware.ErrorHandlingMiddleware())
	r.Use(middleware.LoggingMiddleware())
	r.Use(middleware.RecoveryMiddleware())
	// No auth middleware - metadata service uses instance IP identification
	r.NoRoute(middleware.NotFoundHandler())
	r.HandleMethodNotAllowed = true
	r.NoMethod(middleware.MethodNotAllowedHandler())

	svc.RegisterRoutes(r.Group(""))
	return r
}

func createMetadataServer(svc *metadata.Service, engine http.Handler) *http.Server {
	return &http.Server{
		Addr:              svc.BindAddr(),
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      common.HTTPWriteTimeout,
		IdleTimeout:       120 * time.Second,
	}
}
