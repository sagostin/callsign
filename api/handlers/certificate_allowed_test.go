package handlers

import (
	"io"
	"net"
	"net/http/httptest"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The proxy on this server may get certificates for tenants' domains and no
// others, and nobody else can ask which those are.
func TestCertificateAllowed(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}); err != nil {
		t.Fatal(err)
	}
	for _, ten := range []models.Tenant{{Name: "On", Domain: "On.example", Enabled: true}, {Name: "Off", Domain: "off.example", Enabled: true}, {Name: "Gone", Domain: "gone.example", Enabled: true}} {
		if err := db.Create(&ten).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&models.Tenant{}).Where("name = ?", "Off").Update("enabled", false)
	db.Where("name = ?", "Gone").Delete(&models.Tenant{})

	peer := "127.0.0.1"
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Context().SetRemoteAddr(&net.TCPAddr{IP: net.ParseIP(peer)})
		return c.Next()
	})
	app.Get("/x", (&Handler{DB: db}).CertificateAllowed)
	ask := func(domain string) int {
		t.Helper()
		res, err := app.Test(httptest.NewRequest("GET", "/x?domain="+domain, nil))
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	for d, want := range map[string]int{"on.example": 200, "ON.EXAMPLE": 200, "off.example": 403, "gone.example": 403, "other.example": 403, "": 403} {
		if got := ask(d); got != want {
			t.Errorf("%q: %d, want %d", d, got, want)
		}
	}
	peer = "203.0.113.9"
	if got := ask("on.example"); got != 404 {
		t.Errorf("from outside: %d", got)
	}
}
