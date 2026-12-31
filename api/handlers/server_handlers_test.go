package handlers

import (
	"callsign/models"
	"testing"

	"github.com/google/uuid"
)

// The dashboard and the Servers page count who is signed in, whichever tenant.
func TestSignedInCounts(t *testing.T) {
	h := &Handler{DB: newTestDB(t, &models.ClientRegistration{})}
	for user, kind := range map[string]models.EndpointType{"d_1": models.EndpointTypeDevice, "web_1": models.EndpointTypeWebClient, "web_2": models.EndpointTypeWebClient} {
		if err := h.DB.Create(&models.ClientRegistration{UUID: uuid.New(), TenantID: 1, RegistrationUser: user, EndpointType: kind, Enabled: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	conn, api := fsConnected, fsAPIFunc
	t.Cleanup(func() { fsConnected, fsAPIFunc = conn, api })
	fsConnected = func(*Handler) bool { return true }
	reg := func(user, left string) string {
		return "<registration><user>" + user + "</user><status>Registered(UDP)(unknown) exp(2026-12-30 10:06:57) expsecs(" + left + ")</status></registration>"
	}
	fsAPIFunc = func(*Handler, string) (string, error) {
		return `<?xml version="1.0" encoding="ISO-8859-1"?><profile><registrations>` +
			reg("d_1@a.test", "40") + reg("web_1@b.test", "50") + reg("1001@b.test", "50") + reg("web_2@b.test", "-9000") +
			"</registrations></profile>", nil
	}
	total, by := h.signedIn()
	if total != 3 || by[models.EndpointTypeDevice] != 1 || by[models.EndpointTypeWebClient] != 1 {
		t.Fatalf("%d %v", total, by)
	}
	fsConnected = func(*Handler) bool { return false }
	if total, _ := h.signedIn(); total != 0 {
		t.Fatal(total)
	}
}
