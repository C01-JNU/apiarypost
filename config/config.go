// Package config holds the native HTTP server and account database settings.
package config

import (
	"errors"
	"path"
	"regexp"
	"strings"
)

var (
	Version = "dev"

	HTTPListen = "127.0.0.1:8025"
	Webroot    = "/"
	UITLSCert  string
	UITLSKey   string

	APDatabase      string
	APAdminEmail    string
	APAdminPassword string
)

var invalidWebroot = regexp.MustCompile(`[^a-zA-Z0-9/_\-.@]`)

// VerifyConfig validates settings and normalizes the webroot for route registration.
func VerifyConfig() error {
	if invalidWebroot.MatchString(Webroot) {
		return errors.New("webroot may contain only letters, digits, /, _, -, ., and @")
	}
	if (UITLSCert == "") != (UITLSKey == "") {
		return errors.New("ui-tls-cert and ui-tls-key must be set together")
	}
	Webroot = strings.TrimRight(path.Join("/", Webroot), "/") + "/"
	return nil
}
