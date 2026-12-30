package email

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"callsign/models"
)

// tenantSMTP is the SMTP part of a tenant's settings JSON (tenants.settings,
// written by the tenant settings page).
type tenantSMTP struct {
	Override   bool   `json:"smtp_override"`
	Host       string `json:"smtp_host"`
	Port       string `json:"smtp_port"`
	Username   string `json:"smtp_username"`
	Password   string `json:"smtp_password"`
	FromEmail  string `json:"smtp_from_email"`
	Encryption string `json:"smtp_encryption"`
}

// TenantConfig reads a tenant's own SMTP server from its settings JSON. It
// is enabled only when the tenant turned it on ("SMTP override") and gave a
// host and a sender address (the from email, else the username).
func TenantConfig(settingsJSON string) *Config {
	var t tenantSMTP
	if settingsJSON == "" || json.Unmarshal([]byte(settingsJSON), &t) != nil {
		return &Config{}
	}
	cfg := &Config{
		SMTPHost:    strings.TrimSpace(t.Host),
		SMTPPort:    strings.TrimSpace(t.Port),
		SMTPUser:    t.Username,
		SMTPPass:    models.OpenSecret(t.Password),
		FromAddress: strings.TrimSpace(t.FromEmail),
		FromName:    "CallSign PBX",
		Encryption:  strings.ToLower(strings.TrimSpace(t.Encryption)),
	}
	if cfg.FromAddress == "" && strings.Contains(cfg.SMTPUser, "@") {
		cfg.FromAddress = cfg.SMTPUser
	}
	if cfg.SMTPPort == "" {
		cfg.SMTPPort = "587"
		if cfg.Encryption == "ssl" {
			cfg.SMTPPort = "465"
		}
	}
	cfg.Enabled = t.Override && cfg.SMTPHost != "" && cfg.FromAddress != ""
	return cfg
}

// ForTenant picks the server for a tenant's mail: the global one when it is
// configured (SMTP_HOST and SMTP_FROM_ADDRESS), otherwise the tenant's own
// when the tenant enabled it. Returns nil when neither is usable. s may be
// nil (no global service).
func (s *Service) ForTenant(settingsJSON string) *Service {
	if s.IsEnabled() {
		return s
	}
	if cfg := TenantConfig(settingsJSON); cfg.Enabled {
		return New(cfg)
	}
	return nil
}

// Source says which server a service sends through, for logs.
func (s *Service) Source() string {
	if s == nil || s.config.Load() == nil {
		return "none"
	}
	return s.config.Load().SMTPHost
}

// deliver sends one message, honouring the configured encryption:
//
//	"tls"  STARTTLS, required (the tenant page's default)
//	"ssl"  TLS from the first byte (usually port 465)
//	"none" plain; credentials are then refused except to localhost (net/smtp)
//	""     STARTTLS when the server offers it (global SMTP_* behaviour)
func deliver(cfg *Config, from string, to []string, msg []byte) error {
	addr := net.JoinHostPort(cfg.SMTPHost, cfg.SMTPPort)
	tlsCfg := &tls.Config{ServerName: cfg.SMTPHost, MinVersion: tls.VersionTLS12}

	var c *smtp.Client
	if cfg.Encryption == "ssl" {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, tlsCfg)
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, cfg.SMTPHost); err != nil {
			conn.Close()
			return err
		}
	} else {
		conn, err := net.DialTimeout("tcp", addr, 15*time.Second)
		if err != nil {
			return err
		}
		if c, err = smtp.NewClient(conn, cfg.SMTPHost); err != nil {
			conn.Close()
			return err
		}
		if cfg.Encryption != "none" {
			if ok, _ := c.Extension("STARTTLS"); ok {
				if err := c.StartTLS(tlsCfg); err != nil {
					c.Close()
					return err
				}
			} else if cfg.Encryption == "tls" {
				c.Close()
				return fmt.Errorf("%s does not offer STARTTLS (encryption is set to TLS)", addr)
			}
		}
	}
	defer c.Close()

	if cfg.SMTPUser != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.SMTPUser, cfg.SMTPPass, cfg.SMTPHost)); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// SendTest sends a short test message through this service's server.
func (s *Service) SendTest(to string) error {
	return s.send(to, "CallSign SMTP Test",
		"This is a test email from CallSign PBX.\nYour SMTP settings are working correctly.\n")
}
