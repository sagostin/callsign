package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestFaxPolicyHandlers(t *testing.T) {
	db := newTestDB(t, &models.FaxPolicyRule{}, &models.FaxPairState{}, &models.FaxNumberHealth{})
	fh := &FaxHandler{Handler: &Handler{DB: db}}
	app := func(role models.UserRole, tenant uint) *fiber.App {
		a := fiber.New()
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{UserID: 1})
			c.Locals("user_id", uint(1))
			c.Locals("role", role)
			c.Locals("tenant_id", tenant)
			return c.Next()
		})
		a.Get("/policy", fh.GetFaxPolicy)
		a.Post("/policy/rules", fh.CreateFaxPolicyRule)
		a.Put("/policy/rules/:id", fh.UpdateFaxPolicyRule)
		a.Delete("/policy/rules/:id", fh.DeleteFaxPolicyRule)
		a.Delete("/policy/learning/:id", fh.ForgetFaxNumber)
		a.Post("/policy/dry-run", fh.DryRunFaxPolicy)
		return a
	}
	admin := app(models.RoleTenantAdmin, 1)
	other := app(models.RoleTenantAdmin, 2)
	sys := app(models.RoleSystemAdmin, 1)

	for _, bad := range []string{
		`{"scope":"pair","dst":"5555550200","effect":"t38_off"}`,
		`{"scope":"dst","dst":"5555550200","effect":"t38_maybe"}`,
		`{"scope":"dst","dst":"5555550200","effect":"set_var","var":"origination_uuid","value":"x"}`,
		`{"scope":"dst","dst":"5555550200","effect":"t38_off","applies_to":"everything"}`,
	} {
		if st, raw := doJSON(t, admin, "POST", "/policy/rules", bad); st != 400 {
			t.Errorf("%s: %d %s", bad, st, raw)
		}
	}
	if st, _ := doJSON(t, admin, "POST", "/policy/rules", `{"scope":"dst","dst":"1","effect":"t38_off","system":true}`); st != 403 {
		t.Errorf("tenant admin made a system rule: %d", st)
	}

	st, raw := doJSON(t, admin, "POST", "/policy/rules", `{"scope":"dst","dst":"(555) 555-0200","effect":"t38_off","note":"carrier T.38 is broken"}`)
	if st != 201 {
		t.Fatalf("create: %d %s", st, raw)
	}
	var created struct {
		ID  uint   `json:"id"`
		Dst string `json:"dst"`
	}
	json.Unmarshal(raw, &created)
	if created.Dst != "+15555550200" {
		t.Errorf("number not normalised: %q", created.Dst)
	}
	if st, _ := doJSON(t, sys, "POST", "/policy/rules", `{"scope":"src","src":"+15555550100","effect":"set_var","var":"jitterbuffer_msec","value":"80:160","system":true}`); st != 201 {
		t.Errorf("system rule: %d", st)
	}

	// The dry run uses both rules.
	st, raw = doJSON(t, admin, "POST", "/policy/dry-run", `{"from":"+15555550100","to":"5555550200"}`)
	if st != 200 || !strings.Contains(string(raw), `"summary":"t38 off (rule 1), ecm on, v17 on, jitterbuffer_msec 80:160 (rule 2)"`) {
		t.Errorf("dry run: %d %s", st, raw)
	}
	st, raw = doJSON(t, admin, "POST", "/policy/dry-run", `{"from":"+15555550100","to":"5555550200","failed_attempts":2}`)
	if st != 200 || !strings.Contains(string(raw), "v17 off (retry)") {
		t.Errorf("dry run with retries: %d %s", st, raw)
	}

	// Another tenant can't see or change the rule, but sees the system one read-only.
	if st, _ := doJSON(t, other, "PUT", "/policy/rules/1", `{"scope":"dst","dst":"1","effect":"t38_on"}`); st != 404 {
		t.Errorf("other tenant edited: %d", st)
	}
	if st, _ := doJSON(t, other, "DELETE", "/policy/rules/2", ""); st != 404 {
		t.Errorf("tenant deleted a system rule: %d", st)
	}
	_, raw = doJSON(t, other, "GET", "/policy", "")
	if strings.Contains(string(raw), "carrier T.38") || !strings.Contains(string(raw), `"system":true`) || !strings.Contains(string(raw), `"editable":false`) {
		t.Errorf("other tenant's view: %s", raw)
	}

	// Editing a learned rule makes it manual.
	tid := uint(1)
	auto := models.FaxPolicyRule{TenantID: &tid, Scope: models.FaxScopeDst, Dst: "+15555550300", Effect: models.FaxEffectECMOff,
		AppliesTo: models.FaxAppliesSoftmodem, Origin: models.FaxOriginAuto, FailureCount: 2, Enabled: true}
	db.Create(&auto)
	if st, raw := doJSON(t, admin, "PUT", "/policy/rules/3", `{"scope":"dst","dst":"+15555550300","effect":"ecm_off","applies_to":"softmodem"}`); st != 200 ||
		!strings.Contains(string(raw), `"origin":"manual"`) {
		t.Errorf("edit learned rule: %d %s", st, raw)
	}

	// Forgetting a number removes its learned rules.
	db.Create(&models.FaxNumberHealth{TenantID: 1, Number: "+15555550400", Failures: 1})
	db.Create(&models.FaxPolicyRule{TenantID: &tid, Scope: models.FaxScopeDst, Dst: "+15555550400", Effect: models.FaxEffectT38Off,
		AppliesTo: models.FaxAppliesSoftmodem, Origin: models.FaxOriginAuto, Enabled: true})
	var h models.FaxNumberHealth
	db.Where("number = ?", "+15555550400").First(&h)
	if st, _ := doJSON(t, other, "DELETE", "/policy/learning/"+itoa(h.ID), ""); st != 404 {
		t.Errorf("other tenant forgot a number: %d", st)
	}
	if st, _ := doJSON(t, admin, "DELETE", "/policy/learning/"+itoa(h.ID), ""); st != 200 {
		t.Errorf("forget: %d", st)
	}
	var n int64
	db.Model(&models.FaxPolicyRule{}).Where("dst = ?", "+15555550400").Count(&n)
	if n != 0 {
		t.Error("learned rule kept after forgetting")
	}

	if st, _ := doJSON(t, admin, "DELETE", "/policy/rules/1", ""); st != 200 {
		t.Errorf("delete: %d", st)
	}
}

func itoa(n uint) string {
	b, _ := json.Marshal(n)
	return string(b)
}
