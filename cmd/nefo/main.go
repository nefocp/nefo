// Command nefo is the server control panel: one binary that runs the web
// UI and API, and a few admin commands for the server's root user.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/nefocp/nefo/internal/api"
	"github.com/nefocp/nefo/internal/auth"
	"github.com/nefocp/nefo/internal/config"
	"github.com/nefocp/nefo/internal/listeners"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/tlsutil"
	"github.com/nefocp/nefo/internal/update"
	"github.com/nefocp/nefo/internal/version"
)

const usageText = `%[1]s - server control panel

Usage:
  nefo serve           Run the panel (normally started by systemd)
  nefo init            Create the config file and the first admin account
  nefo info            Show the panel URL
  nefo reset-password  Set a new random password for an account (revokes its API keys)
  nefo update          Install the latest release and restart the panel
  nefo setup           Install a web server, PHP, a database and extras
  nefo unlock-files    Give locked websites their files back (before removing the panel)
  nefo decrypt-backup  Decrypt a backup copy that remote storage encrypted
  nefo sockets         The socket units that hold the panel's ports (show, install, switch)
  nefo version         Show the version

Run "nefo <command> -h" for the options of a command.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usageText, version.AppName)
		os.Exit(2)
	}
	var err error
	args := os.Args[2:]
	switch os.Args[1] {
	case "serve":
		err = cmdServe(args)
	case "init":
		err = cmdInit(args)
	case "info":
		err = cmdInfo(args)
	case "reset-password":
		err = cmdResetPassword(args)
	case "update":
		err = cmdUpdate(args)
	case "setup":
		err = cmdSetup(args)
	case "unlock-files":
		err = cmdUnlockFiles(args)
	case "decrypt-backup":
		err = cmdDecryptBackup(args)
	case "sockets": // the installer and the panel itself (sockets.go)
		err = cmdSockets(args)
	case "bindfilter": // the panel itself and the units that run website code (bindfilter.go)
		err = cmdBindfilter(args)
	case "version", "--version", "-v":
		fmt.Printf("%s %s (commit %s)\n", version.AppName, version.Version, version.Commit)
	case "help", "--help", "-h":
		fmt.Printf(usageText, version.AppName)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		fmt.Fprintf(os.Stderr, usageText, version.AppName)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func configFlag(fs *flag.FlagSet) *string {
	def := config.DefaultPath
	if v := os.Getenv("NEFO_CONFIG"); v != "" {
		def = v
	}
	return fs.String("config", def, "config file (or set NEFO_CONFIG)")
}

func panelURL(cfg *config.Config, host string) string {
	scheme := "http"
	if cfg.TLS.Enabled {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/%s/", scheme, net.JoinHostPort(host, fmt.Sprint(cfg.Port())), cfg.Entrance)
}

func defaultHost(cfg *config.Config, host string) string {
	if host != "" {
		return host
	}
	if cfg.Dev {
		return "127.0.0.1"
	}
	if ip := firstIP(); ip != "" {
		return ip
	}
	return "SERVER_IP"
}

// firstIP returns the server's first IPv4 address that is not a loopback
// or link-local one (what the installer shows, from hostname -I), or an
// IPv6 one if it has no IPv4 address.
func firstIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	v6 := ""
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || !n.IP.IsGlobalUnicast() {
			continue
		}
		if n.IP.To4() != nil {
			return n.IP.String()
		}
		if v6 == "" {
			v6 = n.IP.String()
		}
	}
	return v6
}

// ---- init ----

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	cfgPath := configFlag(fs)
	dataDir := fs.String("data", "/var/lib/nefo", "data directory")
	listen := fs.String("listen", "", `listen address (default: a random port, or 127.0.0.1:8080 with -dev)`)
	dev := fs.Bool("dev", false, "development mode: plain HTTP on 127.0.0.1:8080 with entrance \"dev\"")
	host := fs.String("host", "", "host name or IP to show in the printed URL")
	fs.Parse(args)

	if _, err := os.Stat(*cfgPath); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite it (use \"nefo info\")", *cfgPath)
	}
	absData, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	cfg := &config.Config{DataDir: absData, Dev: *dev}
	if *dev {
		cfg.Listen, cfg.Entrance = "127.0.0.1:8080", "dev"
	} else {
		cfg.Listen = fmt.Sprintf(":%d", config.RandomPort())
		cfg.Entrance = config.RandomEntrance()
		cfg.TLS.Enabled = true
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	// phpMyAdmin and Adminer run on a port of their own (the panel's + 1
	// when it is free); chooseToolsPort saves the file.
	if err := chooseToolsPort(cfg, *cfgPath, nil); err != nil {
		return err
	}

	password, err := createFirstAdmin(cfg)
	if err != nil {
		os.Remove(*cfgPath) // let the user simply run init again
		return err
	}

	fmt.Printf("\n%s is ready.\n\n", version.AppName)
	fmt.Printf("  URL:      %s\n", panelURL(cfg, defaultHost(cfg, *host)))
	fmt.Printf("  DB tools: port %d (phpMyAdmin and Adminer open on it)\n", cfg.ToolsPort)
	if password != "" {
		fmt.Printf("  Username: admin\n  Password: %s\n\n", password)
		fmt.Println("Save this password now: it is stored only as a hash and cannot be shown again.")
		fmt.Println("After signing in, change it and turn on two-factor authentication.")
	} else {
		fmt.Println("\nThe database already has accounts; their passwords were not changed.")
		fmt.Println(`Use "nefo reset-password" if you need a new one.`)
	}
	if cfg.TLS.Enabled {
		fmt.Println("The certificate is self-signed, so your browser will warn you the first time.")
	}
	fmt.Println()
	return nil
}

// createFirstAdmin creates "admin" with a random password when the database
// has no accounts yet, and returns the password ("" if nothing was created).
func createFirstAdmin(cfg *config.Config) (string, error) {
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return "", err
	}
	defer st.Close()
	ctx := context.Background()
	n, err := st.CountUsers(ctx)
	if err != nil || n > 0 {
		return "", err
	}
	password := auth.NewPassword()
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", err
	}
	if _, err := st.CreateUser(ctx, "admin", hash); err != nil {
		return "", err
	}
	_ = st.Audit(ctx, "admin", "user_created", "cli", "first admin account")
	return password, nil
}

// ---- info ----

func cmdInfo(args []string) error {
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	cfgPath := configFlag(fs)
	host := fs.String("host", "", "host name or IP to show in the URL")
	portOnly := fs.Bool("port", false, "print only the port number (for scripts)")
	toolsPortOnly := fs.Bool("tools-port", false, "print only the database tools' port (for scripts; 0 until the panel has one)")
	fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if *portOnly {
		fmt.Println(cfg.Port())
		return nil
	}
	if *toolsPortOnly {
		fmt.Println(cfg.ToolsPort)
		return nil
	}
	if *host == "" {
		// The panel's own domain, once it has one (Settings → Panel domain).
		if domain := panelDomain(cfg); domain != "" {
			fmt.Printf("URL:    %s\n", panelURL(cfg, domain))
		}
	}
	fmt.Printf("URL:    %s\n", panelURL(cfg, defaultHost(cfg, *host)))
	if cfg.ToolsPort != 0 {
		fmt.Printf("Tools:  port %d (phpMyAdmin and Adminer)\n", cfg.ToolsPort)
	}
	fmt.Printf("Config: %s\nData:   %s\n", *cfgPath, cfg.DataDir)
	return nil
}

// panelDomain returns the panel's domain from its settings, or "".
func panelDomain(cfg *config.Config) string {
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "nefo.db")); err != nil {
		return ""
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return ""
	}
	defer st.Close()
	domain, _ := st.Setting(context.Background(), "panel_domain")
	return domain
}

// ---- reset-password ----

func cmdResetPassword(args []string) error {
	fs := flag.NewFlagSet("reset-password", flag.ExitOnError)
	cfgPath := configFlag(fs)
	user := fs.String("user", "admin", "account name")
	disable2FA := fs.Bool("disable-2fa", false, "also turn off two-factor authentication (lost phone)")
	keepKeys := fs.Bool("keep-api-keys", false, "keep the account's API keys (by default they are revoked)")
	fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	res, err := resetPassword(context.Background(), st, *user, *disable2FA, *keepKeys)
	if err != nil {
		return err
	}
	fmt.Printf("New password for %s: %s\n", res.username, res.password)
	if *disable2FA {
		fmt.Println("Two-factor authentication is off. Turn it on again after signing in.")
	}
	switch {
	case *keepKeys:
		fmt.Println("The account's API keys still work.")
	case res.revoked == 1:
		fmt.Println("1 API key was revoked: make a new one in Settings → API keys.")
	case res.revoked > 1:
		fmt.Printf("%d API keys were revoked: make new ones in Settings → API keys.\n", res.revoked)
	}
	return nil
}

type resetResult struct {
	username, password string
	revoked            int64
}

// resetPassword gives the account a new random password, which signs out
// every session (open terminals close within half a minute). Whoever knew
// the old password may have made API keys, so they are revoked too unless
// keepKeys.
func resetPassword(ctx context.Context, st *store.Store, user string, disable2FA, keepKeys bool) (resetResult, error) {
	u, err := st.UserByName(ctx, user)
	if errors.Is(err, store.ErrNotFound) {
		return resetResult{}, fmt.Errorf("no account named %q", user)
	}
	if err != nil {
		return resetResult{}, err
	}
	password := auth.NewPassword()
	hash, err := auth.HashPassword(password)
	if err != nil {
		return resetResult{}, err
	}
	var revoked int64
	if keepKeys {
		err = st.SetPassword(ctx, u.ID, hash)
	} else {
		revoked, err = st.SetPasswordAndRevokeKeys(ctx, u.ID, hash)
	}
	if err != nil {
		return resetResult{}, err
	}
	detail := "all sessions signed out"
	if disable2FA {
		if err := st.SetTOTP(ctx, u.ID, "", false); err != nil {
			return resetResult{}, err
		}
		detail += "; 2FA turned off"
	}
	switch {
	case revoked == 1:
		detail += "; 1 API key revoked"
	case revoked > 1:
		detail += fmt.Sprintf("; %d API keys revoked", revoked)
	}
	_ = st.Audit(ctx, u.Username, "password_reset", "cli", detail)
	return resetResult{u.Username, password, revoked}, nil
}

// ---- serve ----

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := configFlag(fs)
	fs.Parse(args)

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	// The sockets systemd holds for the panel (nefo.socket and
	// nefo-tools.socket), before anything starts another program.
	inherited := listeners.Inherited()
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	// An install from before the database tools had their own port gets
	// one now.
	if cfg.ToolsPort == 0 {
		if err := chooseToolsPort(cfg, *cfgPath, st); err != nil {
			logger.Error("database tools' port", "err", err)
		} else {
			logger.Info("phpMyAdmin and Adminer get a port of their own, saved in config.json", "tools_port", cfg.ToolsPort)
		}
	}
	managed := systemdSockets(cfg)
	sv, err := openListeners(cfg, inherited, managed, logger)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := api.New(cfg, st, logger)
	srv.SetToolsPort(cfg.ToolsPort, len(sv.tools) > 0)
	// "nefo setup" asks the panel through this socket (internal/api/local.go).
	// It exists before the panel listens on its port.
	if ln, err := srv.ListenLocal(); err != nil {
		logger.Warn("local socket", "err", err)
	} else {
		go srv.ServeLocal(ctx, ln)
	}
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		// The database tools' port lets in whoever the panel's port does:
		// first, as refreshing the configuration can take a while.
		srv.SyncToolsFirewall(ctx)
		srv.RefreshConfig(ctx)
	}()
	go srv.RunMaintenance(ctx)
	go srv.RunScheduler(ctx)
	go srv.RunMonitor(ctx)
	go srv.RunUptime(ctx)
	go srv.RunGitHooks(ctx) // push webhooks, through the web server, on /run/nefo-git/webhook.sock
	go srv.RunHtaccessWatch(ctx)

	newServer := func(h http.Handler) *http.Server {
		return &http.Server{
			Handler:           h,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    64 << 10,
			// TLS handshake errors from internet scanners are noise: log them at debug level.
			ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
		}
	}
	hs := newServer(srv.Handler())
	// phpMyAdmin and Adminer on their own port: imports and exports take
	// as long as their internal servers allow (10 minutes).
	ts := newServer(srv.ToolsHandler())
	ts.ReadTimeout, ts.WriteTimeout = 10*time.Minute, 10*time.Minute

	if cfg.TLS.Enabled {
		// Certificates in order of preference: one set in config.json, the
		// panel's Let's Encrypt certificate, and the self-signed fallback.
		// New or renewed files are picked up without a restart. The
		// database tools use the same ones.
		selfCert := filepath.Join(cfg.DataDir, "tls", "cert.pem")
		selfKey := filepath.Join(cfg.DataDir, "tls", "key.pem")
		created, err := tlsutil.EnsureSelfSigned(selfCert, selfKey)
		if err != nil {
			return fmt.Errorf("self-signed certificate: %w", err)
		}
		if created {
			logger.Info("created a self-signed certificate", "cert", selfCert)
		}
		var pairs []tlsutil.Pair
		if cfg.TLS.Cert != "" && cfg.TLS.Key != "" {
			pairs = append(pairs, tlsutil.Pair{Cert: cfg.TLS.Cert, Key: cfg.TLS.Key})
		}
		le := filepath.Join(cfg.DataDir, "certs", "_panel")
		pairs = append(pairs, tlsutil.Pair{Cert: filepath.Join(le, "fullchain.pem"), Key: filepath.Join(le, "privkey.pem")},
			tlsutil.Pair{Cert: selfCert, Key: selfKey})
		reloader, err := tlsutil.NewReloader(pairs...)
		if err != nil {
			return fmt.Errorf("load certificate: %w", err)
		}
		hs.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: reloader.GetCertificate}
		ts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: reloader.GetCertificate}
	} else if !cfg.Dev && !isLoopback(cfg.Listen) {
		logger.Warn("TLS is off and the panel listens on a public address: passwords travel in plain text")
	}
	serve := func(s *http.Server, ln net.Listener) error {
		if s.TLSConfig != nil {
			return s.ServeTLS(ln, "", "")
		}
		return s.Serve(ln)
	}
	errc := make(chan error, len(sv.panel))
	for _, ln := range sv.panel {
		go func() { errc <- serve(hs, ln) }()
	}
	for _, ln := range sv.tools {
		go func() {
			if err := serve(ts, ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("database tools' port", "err", err)
			}
		}()
	}
	logger.Info("panel started", "version", version.Version, "listen", cfg.Listen, "tools_port", cfg.ToolsPort,
		"tls", cfg.TLS.Enabled, "socket_activation", len(inherited) > 0)
	if managed {
		go func() {
			select {
			case <-refreshed:
				ensureSockets(ctx, srv, st, cfg, *cfgPath, sv, logger)
			case <-ctx.Done():
			}
		}()
	}

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		logger.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ts.Shutdown(shutdownCtx)
		err := hs.Shutdown(shutdownCtx)
		// Give a running job (such as apt) time to finish rather than cutting
		// it off half way. systemd waits 90 seconds before it kills the panel.
		jobsCtx, cancelJobs := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancelJobs()
		srv.WaitJobs(jobsCtx)
		return err
	}
}

func isLoopback(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ---- update ----

type stdoutLogger struct{}

func (stdoutLogger) Logf(format string, args ...any) { fmt.Println(fmt.Sprintf(format, args...)) }

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	cfgPath := configFlag(fs)
	check := fs.Bool("check", false, "only show whether an update is available")
	downgrade := fs.Bool("downgrade", false, "install the latest release even when it is not newer than this version")
	fs.Parse(args)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	u, err := update.New(cfg.UpdateURL, bin, run.System{})
	if err != nil {
		return err
	}
	u.AllowDowngrade = *downgrade
	ctx := context.Background()
	latest, err := u.Latest(ctx)
	if err != nil {
		return err
	}
	fmt.Println("Installed:", version.Version)
	fmt.Println("Latest:   ", latest)
	if *check {
		return nil
	}
	if newer, known := update.Newer(latest, version.Version); known && !newer && !*downgrade {
		if latest != version.Version && latest != "v"+version.Version {
			fmt.Println("The latest release is older than this version. To install it anyway, run: nefo update --downgrade")
		}
		return nil
	}
	_, err = u.Apply(ctx, stdoutLogger{})
	return err
}
