package models

import (
	"strings"
	"testing"
	"time"
)

// A phone on TLS connects to the PBX's name, whose certificate it's shown, on
// the TLS port, and signs in to its tenant's domain.
func TestDeviceOverTLS(t *testing.T) {
	const tmpl = `{{with index .Lines 1}}{{.Server}} {{.OutboundProxy}} {{.Port}} {{.Transport}}{{end}}`
	for name, c := range map[string]struct {
		dev  Device
		want string
	}{
		"udp":          {Device{SIPTransport: "udp", SIPPort: 5060}, "acme.test  5060 udp"},
		"tls":          {Device{SIPTransport: "tls", SIPPort: 5060}, "acme.test pbx.test 5061 tls"},
		"own port":     {Device{SIPTransport: "tls", SIPPort: 6061}, "acme.test pbx.test 6061 tls"},
		"own proxy":    {Device{SIPTransport: "TLS", SIPProxy: "sbc.test"}, "acme.test sbc.test 5061 tls"},
		"other server": {Device{SIPTransport: "tls", SIPServer: "sip.test"}, "sip.test  5061 tls"},
	} {
		dev := c.dev
		dev.Lines = []DeviceLine{{LineNumber: 1, Enabled: true, Extension: &Extension{Extension: "1001"}}}
		vars := BuildProvisioningVariables(dev.ConnectingVia("pbx.test"), &DeviceTemplate{Name: "T"}, &Tenant{Domain: "acme.test"}, time.Now())
		got, err := RenderDeviceTemplate(tmpl, vars)
		if err != nil || strings.TrimSpace(got) != c.want {
			t.Errorf("%s: %q %v, want %q", name, got, err, c.want)
		}
		if dev.SIPProxy != c.dev.SIPProxy {
			t.Errorf("%s: the device itself was changed", name)
		}
	}
}
