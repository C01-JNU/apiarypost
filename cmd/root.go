// Package cmd provides the native ApiaryPost command.
package cmd

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/C01-JNU/apiarypost/config"
	"github.com/C01-JNU/apiarypost/internal/ap"
	"github.com/C01-JNU/apiarypost/internal/logger"
	"github.com/C01-JNU/apiarypost/server"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "apiarypost",
	Short: "Local-first mail server for AI agents",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if err := config.VerifyConfig(); err != nil {
			return err
		}
		if err := ap.Init(); err != nil {
			return err
		}
		defer ap.Close()

		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return server.Listen(ctx, ap.DB())
	},
}

// Execute runs the requested command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func init() {
	rootCmd.CompletionOptions.DisableDefaultCmd = true

	if listen := os.Getenv("MP_UI_BIND_ADDR"); listen != "" {
		config.HTTPListen = listen
	}
	if root := os.Getenv("MP_WEBROOT"); root != "" {
		config.Webroot = root
	}
	config.UITLSCert = os.Getenv("MP_UI_TLS_CERT")
	config.UITLSKey = os.Getenv("MP_UI_TLS_KEY")
	server.AllowedHosts = os.Getenv("MP_ALLOWED_HOSTS")
	server.AccessControlAllowOrigin = os.Getenv("MP_API_CORS")
	logger.LogFile = os.Getenv("MP_LOG_FILE")

	flags := rootCmd.Flags()
	flags.StringVarP(&config.HTTPListen, "listen", "l", config.HTTPListen, "HTTP listen address")
	flags.StringVar(&config.Webroot, "webroot", config.Webroot, "URL prefix for the web UI and APIs")
	flags.StringVar(&config.UITLSCert, "ui-tls-cert", config.UITLSCert, "HTTPS certificate file")
	flags.StringVar(&config.UITLSKey, "ui-tls-key", config.UITLSKey, "HTTPS private key file")
	flags.StringVar(&server.AllowedHosts, "allowed-hosts", server.AllowedHosts, "Additional permitted HTTP Host values")
	flags.StringVar(&server.AccessControlAllowOrigin, "api-cors", server.AccessControlAllowOrigin, "Additional permitted browser origins for the APIs")
	flags.StringVar(&config.APDatabase, "ap-database", config.APDatabase, "Path to the SQLite mailbox database (default: next to the executable)")
	flags.StringVar(&config.APAdminEmail, "ap-admin-email", config.APAdminEmail, "Bootstrap administrator email")
	flags.StringVar(&config.APAdminPassword, "ap-admin-password", config.APAdminPassword, "Bootstrap administrator password (or AP_ADMIN_PASSWORD)")
	flags.StringVar(&logger.LogFile, "log-file", logger.LogFile, "Log output file")
	flags.BoolVarP(&logger.QuietLogging, "quiet", "q", false, "Only log errors")
	flags.BoolVarP(&logger.VerboseLogging, "verbose", "v", false, "Enable debug logging")
}
