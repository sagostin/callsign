package email

import "testing"

// configure.sh and .env.example write SMTP_PASSWORD and SMTP_FROM; the
// server used to read only SMTP_PASS and SMTP_FROM_ADDRESS.
func TestLoadFromEnvNames(t *testing.T) {
	for _, k := range []string{"SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASS", "SMTP_PASSWORD", "SMTP_FROM_ADDRESS", "SMTP_FROM", "SMTP_FROM_NAME"} {
		t.Setenv(k, "")
	}
	t.Setenv("SMTP_HOST", "mail.test")
	t.Setenv("SMTP_PASSWORD", "p1")
	t.Setenv("SMTP_FROM", "a@mail.test")
	if c := LoadFromEnv(); !c.Enabled || c.SMTPPass != "p1" || c.FromAddress != "a@mail.test" || c.SMTPPort != "587" || c.Encryption != "" {
		t.Fatal("the documented names aren't read")
	}
	t.Setenv("SMTP_PASS", "p2")
	t.Setenv("SMTP_FROM_ADDRESS", "b@mail.test")
	t.Setenv("SMTP_PORT", "465")
	if c := LoadFromEnv(); c.SMTPPass != "p2" || c.FromAddress != "b@mail.test" || c.Encryption != "ssl" {
		t.Fatal("the older names, or port 465, aren't honoured")
	}
	t.Setenv("SMTP_HOST", "smtp.example.com")
	if LoadFromEnv().Enabled {
		t.Fatal("the placeholder host counts as a server")
	}
}
