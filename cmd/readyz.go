package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/C01-JNU/apiarypost/config"
	"github.com/C01-JNU/apiarypost/internal/healthcheck"
	"github.com/spf13/cobra"
)

var (
	useHTTPS      bool
	readyzWait    bool
	readyzTimeout time.Duration
)

// readyzCmd represents the healthcheck command
var readyzCmd = &cobra.Command{
	Use:   "readyz",
	Short: "Run a healthcheck to test if ApiaryPost is running",
	Long: `This command connects to the /readyz endpoint of a running ApiaryPost server
and exits with status 0 when ready or status 1 otherwise.
`,
	Run: func(_ *cobra.Command, _ []string) {
		uri := healthcheck.URI(config.HTTPListen, config.Webroot, useHTTPS)
		client := healthcheck.NewClient()

		var err error
		if readyzWait {
			err = healthcheck.Wait(client, uri, readyzTimeout)
		} else {
			err = healthcheck.Check(client, uri)
		}

		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	},
}

func init() {
	rootCmd.AddCommand(readyzCmd)

	useHTTPS = os.Getenv("MP_UI_TLS_CERT") != ""

	readyzCmd.Flags().StringVarP(&config.HTTPListen, "listen", "l", config.HTTPListen, "Set the HTTP bind interface & port")
	readyzCmd.Flags().StringVar(&config.Webroot, "webroot", config.Webroot, "Set the webroot for web UI & API")
	readyzCmd.Flags().BoolVar(&useHTTPS, "https", useHTTPS, "Connect via HTTPS (ignores HTTPS validation)")
	readyzCmd.Flags().BoolVar(&readyzWait, "wait", readyzWait, "Wait until ApiaryPost is ready instead of checking once")
	readyzCmd.Flags().DurationVar(&readyzTimeout, "timeout", 30*time.Second, "Maximum time to wait when --wait is set")
}
