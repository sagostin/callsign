package models

import "testing"

// A webhook code can't be saved pointing at the server's own network, and
// placeholders don't get in the way of a valid URL.
func TestWebhookURLChecked(t *testing.T) {
	fn, ok := LookupFeatureFunction(FnWebhook)
	if !ok {
		t.Fatal("webhook function not registered")
	}
	for _, u := range []string{
		"http://127.0.0.1:3000/api/admin",
		"http://localhost/x",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5/hook",
		"http://[::1]/",
		"file:///etc/passwd",
	} {
		if _, err := fn.NormalizeParams(FeatureParams{"url": u, "method": "GET"}); err == nil {
			t.Errorf("%q should be refused", u)
		}
	}
	for _, u := range []string{
		"https://hooks.example.com/fc?from=${caller_id}&d=${domain}",
		"https://${domain}.hooks.example.com/${1}",
	} {
		if _, err := fn.NormalizeParams(FeatureParams{"url": u, "method": "POST"}); err != nil {
			t.Errorf("%q should be accepted: %v", u, err)
		}
	}
}
