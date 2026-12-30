package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

// Classes of service: a tenant's own, assigned on the extension page,
// can't be deleted while used. Tags are cleaned on save.
func TestClassesOfServiceAndTags(t *testing.T) {
	db, app := newIVRFixture(t)
	if err := db.AutoMigrate(&models.ExtensionProfile{}, &models.ClassOfService{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app.Put("/extensions/:ext", h.UpdateExtension)
	app.Get("/cos", h.ListClassesOfService)
	app.Post("/cos", h.CreateClassOfService)
	app.Put("/cos/:id", h.UpdateClassOfService)
	app.Delete("/cos/:id", h.DeleteClassOfService)

	st, body := ivrRequest(t, app, "POST", "/cos", map[string]interface{}{"name": "Internal only", "key": "internal_only", "toll_allow": "none"})
	if st != 201 {
		t.Fatalf("create: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "POST", "/cos", map[string]interface{}{"name": "Again", "key": "INTERNAL_ONLY"}); st != 409 {
		t.Fatalf("duplicate key: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "POST", "/cos", map[string]interface{}{"name": "Unsaid", "key": "unsaid"}); st != 400 {
		t.Errorf("a class that doesn't say what it allows: %d %v", st, body)
	}
	if st, body = ivrRequest(t, app, "POST", "/cos", map[string]interface{}{"name": "Everything", "key": "everything", "toll_allow": ""}); st != 201 {
		t.Errorf("a class that allows every call: %d %v", st, body)
	}
	if st, body = ivrRequest(t, app, "POST", "/cos", map[string]interface{}{"name": "Bad", "key": "bad", "toll_allow": "a;b"}); st != 400 {
		t.Fatalf("bad classes: %d %s", st, body)
	}
	var cos models.ClassOfService
	db.Where("key = ?", "internal_only").First(&cos)
	theirs := models.ClassOfService{TenantID: 2, Key: "all", Name: "All"}
	db.Create(&theirs)

	var ext models.Extension
	db.Where("extension = ?", "1001").First(&ext)
	path := fmt.Sprintf("/extensions/%d", ext.ID)
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"class_of_service_id": theirs.ID}); st != 400 {
		t.Fatalf("other tenant's class: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"class_of_service_id": cos.ID, "tags": []string{"Room", " room ", "floor 2"}}); st != 200 {
		t.Fatalf("assign: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if ext.ClassOfServiceID == nil || *ext.ClassOfServiceID != cos.ID || strings.Join(ext.Tags, ",") != "floor-2,room" {
		t.Fatalf("stored: %v %v", ext.ClassOfServiceID, ext.Tags)
	}
	if models.EffectivePermissionsOf(db, &ext).TollAllow != models.TollNone {
		t.Fatal("the class should decide toll_allow")
	}
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"tags": []string{"a\"b"}}); st != 400 {
		t.Fatalf("bad tag: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "GET", "/cos", nil); st != 200 || !strings.Contains(body, `"extensions":1`) || !strings.Contains(body, `"call_classes"`) {
		t.Fatalf("list: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "DELETE", fmt.Sprintf("/cos/%d", cos.ID), nil); st != 409 || !strings.Contains(body, "1001") {
		t.Fatalf("delete in use: %d %s", st, body)
	}
	if st, body = ivrRequest(t, app, "DELETE", fmt.Sprintf("/cos/%d", theirs.ID), nil); st != 404 {
		t.Fatalf("delete another tenant's: %d %s", st, body)
	}
	// null removes it; other fields are kept.
	if st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"class_of_service_id": nil}); st != 200 {
		t.Fatalf("remove: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if ext.ClassOfServiceID != nil || len(ext.Tags) != 2 {
		t.Fatalf("after removing: %v %v", ext.ClassOfServiceID, ext.Tags)
	}
	if st, body = ivrRequest(t, app, "DELETE", fmt.Sprintf("/cos/%d", cos.ID), nil); st != 200 {
		t.Fatalf("delete unused: %d %s", st, body)
	}
}
