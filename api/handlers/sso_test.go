package handlers

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/utils/oidc"
	"callsign/utils/totp"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

// fakeIdP is a stand-in OpenID Connect provider with its own keys.
type fakeIdP struct {
	srv    *httptest.Server
	mu     sync.Mutex
	keys   map[string]*rsa.PrivateKey
	signer string // kid that signs
	codes  map[string]fakeCode
	// tamper changes a token's claims after the test set them.
	tamper func(jwt.MapClaims)
	// postOnly makes the provider list only client_secret_post.
	postOnly bool
}

type fakeCode struct {
	challenge string
	claims    jwt.MapClaims
}

const (
	fakeClientID = "callsign-app"
	fakeSecret   = "s3cret-value"
)

func newFakeIdP(t *testing.T) *fakeIdP {
	f := &fakeIdP{keys: map[string]*rsa.PrivateKey{}, codes: map[string]fakeCode{}}
	f.rotate(t)
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		methods := []string{"client_secret_basic", "client_secret_post"}
		if f.postOnly {
			methods = []string{"client_secret_post"}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/keys",
			"token_endpoint_auth_methods_supported": methods,
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var keys []map[string]string
		for kid, k := range f.keys {
			keys = append(keys, map[string]string{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256",
				"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes())})
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"keys": keys})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		id, secret, ok := r.BasicAuth()
		if f.postOnly {
			id, secret, ok = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret"), true
		}
		f.mu.Lock()
		fc, found := f.codes[r.PostForm.Get("code")]
		delete(f.codes, r.PostForm.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		switch {
		case !ok || id != fakeClientID || secret != fakeSecret:
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
			return
		case !found || base64.RawURLEncoding.EncodeToString(sum[:]) != fc.challenge:
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id_token": f.sign(t, fc.claims), "token_type": "Bearer"})
	})
	return f
}

func (f *fakeIdP) rotate(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	kid := "k" + jsonNum(float64(len(f.keys)+1))
	f.keys[kid], f.signer = k, kid
	f.mu.Unlock()
}

func (f *fakeIdP) sign(t *testing.T, c jwt.MapClaims) string {
	f.mu.Lock()
	k, kid := f.keys[f.signer], f.signer
	f.mu.Unlock()
	if f.tamper != nil {
		f.tamper(c)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ssoApp is the sign-in app with the SSO routes and a provider stand-in.
func ssoApp(t *testing.T) (*fiber.App, *Handler, *fakeIdP) { return ssoAppWith(t, nil) }

// ssoAppWith also mounts more signed-in routes.
func ssoAppWith(t *testing.T, more func(h *Handler, p fiber.Router)) (*fiber.App, *Handler, *fakeIdP) {
	t.Helper()
	idp := newFakeIdP(t)
	prevDo, prevHTTP := oidc.Do, oidcHTTPAllowed
	oidc.Do = idp.srv.Client().Do
	oidcHTTPAllowed = true
	t.Cleanup(func() { oidc.Do, oidcHTTPAllowed = prevDo, prevHTTP; oidc.Forget(idp.srv.URL) })

	app, h := signInAppWith(t, func(h *Handler, api fiber.Router) {
		api.Post("/auth/mfa/verify", h.VerifyMFA)
		api.Get("/auth/sso/options", h.SSOOptions)
		api.Get("/auth/sso/callback", h.SSOCallback)
		api.Get("/auth/sso/:id/start", h.StartSSO)
		api.Post("/auth/sso/exchange", h.ExchangeSSO)
		api.Get("/auth/password/reset", h.PasswordResetOptions)
		api.Post("/auth/password/reset", h.RequestPasswordReset)
		api.Post("/auth/password/reset/confirm", h.ConfirmPasswordReset)
	}, func(h *Handler, p fiber.Router) {
		p.Get("/tenant/sign-in-policy", h.GetSignInPolicy)
		p.Put("/tenant/sign-in-policy", h.UpdateSignInPolicy)
		p.Get("/tenant/sso-providers", h.ListIdentityProviders)
		p.Post("/tenant/sso-providers", h.CreateIdentityProvider)
		p.Put("/tenant/sso-providers/:id", h.UpdateIdentityProvider)
		p.Delete("/tenant/sso-providers/:id", h.DeleteIdentityProvider)
		p.Post("/system/sso-providers", h.CreateIdentityProvider)
		p.Post("/auth/mfa/totp", h.StartTOTP)
		p.Post("/auth/mfa/totp/:id/confirm", h.ConfirmTOTP)
		if more != nil {
			more(h, p)
		}
	})
	h.DB.AutoMigrate(&models.PermissionGroup{}, &models.IdentityProvider{}, &models.UserIdentity{}, &models.SSOSignIn{},
		&models.MFAFactor{}, &models.MFARecoveryCode{}, &models.PasswordResetToken{})
	return app, h, idp
}

// addProvider sets the stand-in up as the tenant's provider and returns its id.
func addProvider(t *testing.T, app *fiber.App, tok, path string, extra map[string]interface{}, idp *fakeIdP) string {
	t.Helper()
	body := map[string]interface{}{"name": "Acme ID", "type": "oidc", "issuer": idp.srv.URL,
		"client_id": fakeClientID, "client_secret": fakeSecret}
	for k, v := range extra {
		body[k] = v
	}
	b, _ := json.Marshal(body)
	code, out := call(t, app, "POST", path, tok, string(b))
	if code != 201 {
		t.Fatalf("add provider: %d %v", code, out)
	}
	return jsonNum(out["data"].(map[string]interface{})["id"].(float64))
}

// ssoResult is where the callback sent the browser.
type ssoResult struct {
	code, err string
	status    int
}

// ssoSignIn runs the browser's part of a sign-in: start, the provider
// (claims for the token, with the nonce from the start unless set), and
// the callback.
func ssoSignIn(t *testing.T, app *fiber.App, idp *fakeIdP, id string, claims jwt.MapClaims) ssoResult {
	t.Helper()
	res, err := app.Test(httptest.NewRequest("GET", "/api/auth/sso/"+id+"/start", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != 302 || !strings.HasPrefix(loc.String(), idp.srv.URL+"/authorize") {
		return parseReturn(t, res)
	}
	q := loc.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != fakeClientID || !strings.HasSuffix(q.Get("redirect_uri"), "/api/auth/sso/callback") {
		t.Fatalf("authorize request: %v", q)
	}
	base := jwt.MapClaims{"iss": idp.srv.URL, "aud": fakeClientID, "sub": "person-1", "nonce": q.Get("nonce"),
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}
	for k, v := range claims {
		if v == nil {
			delete(base, k)
		} else {
			base[k] = v
		}
	}
	code := oidc.Random(16)
	idp.mu.Lock()
	idp.codes[code] = fakeCode{challenge: q.Get("code_challenge"), claims: base}
	idp.mu.Unlock()
	return callback(t, app, url.Values{"state": {q.Get("state")}, "code": {code}})
}

func callback(t *testing.T, app *fiber.App, q url.Values) ssoResult {
	t.Helper()
	res, err := app.Test(httptest.NewRequest("GET", "/api/auth/sso/callback?"+q.Encode(), nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	return parseReturn(t, res)
}

func parseReturn(t *testing.T, res *http.Response) ssoResult {
	t.Helper()
	loc := res.Header.Get("Location")
	if !strings.HasPrefix(loc, "/admin/login#") {
		t.Fatalf("returned to %q (%d)", loc, res.StatusCode)
	}
	frag, _ := url.ParseQuery(strings.SplitN(loc, "#", 2)[1])
	return ssoResult{code: frag.Get("sso"), err: frag.Get("sso_error"), status: res.StatusCode}
}

func exchange(t *testing.T, app *fiber.App, code string) (int, map[string]interface{}) {
	t.Helper()
	return call(t, app, "POST", "/api/auth/sso/exchange", "", `{"code":"`+code+`"}`)
}

func TestSSOSignsInAnAdmin(t *testing.T) {
	app, h, idp := ssoApp(t)
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	id := addProvider(t, app, admin, "/api/tenant/sso-providers", map[string]interface{}{"allowed_domains": "acme.test"}, idp)

	// The secret is never sent back.
	code, out := call(t, app, "GET", "/api/tenant/sso-providers", admin, "")
	list := out["data"].([]interface{})
	p := list[0].(map[string]interface{})
	if code != 200 || len(list) != 1 || p["has_secret"] != true || p["client_secret"] != nil || !strings.HasSuffix(out["callback_url"].(string), "/api/auth/sso/callback") {
		t.Fatalf("list: %d %v", code, out)
	}
	var stored models.IdentityProvider
	h.DB.First(&stored)
	if strings.Contains(stored.ClientSecretEncrypted, fakeSecret) && models.SealSecret("x") != "x" {
		t.Fatal("secret stored in the clear")
	}
	// The sign-in page lists it for the tenant's domain.
	code, out = call(t, app, "GET", "/api/auth/sso/options?domain=acme.test", "", "")
	if opts := out["data"].([]interface{}); code != 200 || len(opts) != 1 || opts[0].(map[string]interface{})["name"] != "Acme ID" {
		t.Fatalf("options: %d %v", code, out)
	}

	// The admin's email matches; the account is linked by subject.
	r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"email": "ADMIN@acme.test", "email_verified": true})
	if r.err != "" || r.code == "" {
		t.Fatalf("callback: %+v", r)
	}
	code, out = exchange(t, app, r.code)
	tok, _ := out["token"].(string)
	if code != 200 || tok == "" {
		t.Fatalf("exchange: %d %v", code, out)
	}
	// The code works once.
	if code, _ := exchange(t, app, r.code); code != 401 {
		t.Fatalf("second exchange: %d", code)
	}
	var s models.AuthSession
	h.DB.Order("id desc").First(&s)
	if s.Method != models.SessionSSO {
		t.Fatalf("method %q", s.Method)
	}
	var link models.UserIdentity
	if h.DB.First(&link).Error != nil || link.Subject != "person-1" {
		t.Fatalf("link: %+v", link)
	}

	// A changed email still signs in the same account, by subject.
	r = ssoSignIn(t, app, idp, id, jwt.MapClaims{"email": "renamed@acme.test", "amr": []string{"pwd", "mfa"}})
	if code, _ := exchange(t, app, r.code); r.err != "" || code != 200 {
		t.Fatalf("by subject: %+v %d", r, code)
	}
	s = models.AuthSession{}
	h.DB.Order("id desc").First(&s)
	if s.Method != models.SessionSSOMFA {
		t.Fatalf("amr mfa: method %q", s.Method)
	}

	// A plain user isn't signed in: they have nothing to open.
	r = ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "person-2", "email": "pat@acme.test"})
	if r.code != "" || !strings.Contains(r.err, "No administrator account") {
		t.Fatalf("plain user: %+v", r)
	}
	// Nobody with that email: not created (match only).
	r = ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "person-3", "email": "new@acme.test"})
	if r.code != "" {
		t.Fatalf("unknown person: %+v", r)
	}
	// Refused: an unconfirmed email, another domain, no email.
	for name, c := range map[string]jwt.MapClaims{
		"unverified":   {"sub": "p4", "email": "admin@acme.test", "email_verified": false},
		"other domain": {"sub": "p5", "email": "admin@evil.test"},
		"no email":     {"sub": "p6"},
	} {
		if r := ssoSignIn(t, app, idp, id, c); r.code != "" || r.err == "" {
			t.Fatalf("%s: %+v", name, r)
		}
	}
	// Someone else at the provider with the linked admin's email.
	if r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "intruder", "email": "admin@acme.test"}); r.code != "" || !strings.Contains(r.err, "linked to someone else") {
		t.Fatalf("second subject: %+v", r)
	}
	// A turned-off account.
	h.DB.Model(&models.User{}).Where("username = ?", "admin").Update("enabled", false)
	if r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"email": "admin@acme.test"}); r.code != "" || !strings.Contains(r.err, "turned off") {
		t.Fatalf("turned off: %+v", r)
	}
}

func TestSSORefusesBadTokens(t *testing.T) {
	app, _, idp := ssoApp(t)
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	id := addProvider(t, app, admin, "/api/tenant/sso-providers", nil, idp)
	ok := jwt.MapClaims{"email": "admin@acme.test"}

	for name, c := range map[string]jwt.MapClaims{
		"wrong nonce":    {"email": "admin@acme.test", "nonce": "not-it"},
		"wrong audience": {"email": "admin@acme.test", "aud": "another-app"},
		"wrong issuer":   {"email": "admin@acme.test", "iss": "https://evil.test"},
		"expired":        {"email": "admin@acme.test", "exp": time.Now().Add(-10 * time.Minute).Unix()},
		"no expiry":      {"email": "admin@acme.test", "exp": nil},
		"other azp":      {"email": "admin@acme.test", "aud": []string{fakeClientID, "other"}, "azp": "other"},
		"no subject":     {"email": "admin@acme.test", "sub": ""},
	} {
		if r := ssoSignIn(t, app, idp, id, c); r.code != "" || r.err == "" {
			t.Fatalf("%s accepted: %+v", name, r)
		}
	}

	// Signed with a key the provider doesn't publish.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	idp.tamper = func(c jwt.MapClaims) {}
	idp.mu.Lock()
	real := idp.keys[idp.signer]
	idp.keys[idp.signer] = other
	idp.mu.Unlock()
	if r := ssoSignIn(t, app, idp, id, ok); r.code != "" {
		t.Fatal("forged signature accepted")
	}
	idp.mu.Lock()
	idp.keys[idp.signer] = real
	idp.mu.Unlock()

	// A key the provider rotated in after the keys were cached is fetched
	// (no sooner than KeyRefetch after the last fetch).
	prev := oidc.KeyRefetch
	oidc.KeyRefetch = 0
	defer func() { oidc.KeyRefetch = prev }()
	idp.rotate(t)
	if r := ssoSignIn(t, app, idp, id, ok); r.code == "" {
		t.Fatalf("rotated key: %+v", r)
	}

	// A state is used once, and an unknown one is refused.
	if r := callback(t, app, url.Values{"state": {"made-up"}, "code": {"x"}}); r.code != "" || r.err == "" {
		t.Fatal("unknown state accepted")
	}
	// The provider's refusal comes back as a message.
	res, _ := app.Test(httptest.NewRequest("GET", "/api/auth/sso/"+id+"/start", nil), -1)
	loc, _ := url.Parse(res.Header.Get("Location"))
	state := loc.Query().Get("state")
	if r := callback(t, app, url.Values{"state": {state}, "error": {"access_denied"}}); !strings.Contains(r.err, "cancelled") {
		t.Fatalf("refusal: %+v", r)
	}
	if r := callback(t, app, url.Values{"state": {state}, "code": {"x"}}); !strings.Contains(r.err, "timed out") {
		t.Fatalf("reused state: %+v", r)
	}
}

func TestSSOGroupsAndNewAccounts(t *testing.T) {
	app, h, idp := ssoApp(t)
	idp.postOnly = true // and the client_secret_post path
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	// Creating accounts needs the admin groups.
	b := `{"name":"G","type":"oidc","issuer":"` + idp.srv.URL + `","client_id":"x","client_secret":"y","new_users":"create"}`
	if code, _ := call(t, app, "POST", "/api/tenant/sso-providers", admin, b); code != 400 {
		t.Fatalf("create without groups: %d", code)
	}
	id := addProvider(t, app, admin, "/api/tenant/sso-providers", map[string]interface{}{
		"new_users": "create", "admin_groups": "pbx-admins"}, idp)

	// A member of the admin group with no account is created as an admin.
	r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "n1", "email": "newadmin@acme.test", "groups": []string{"staff", "PBX-Admins"}, "given_name": "Nia"})
	if code, out := exchange(t, app, r.code); r.err != "" || code != 200 {
		t.Fatalf("new admin: %+v %d %v", r, code, out)
	}
	var u models.User
	h.DB.Where("email = ?", "newadmin@acme.test").First(&u)
	if u.Role != models.RoleTenantAdmin || u.TenantID == nil || u.FirstName != "Nia" {
		t.Fatalf("created: %+v", u)
	}
	// Someone outside it isn't created.
	if r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "n2", "email": "staff@acme.test", "groups": []string{"staff"}}); r.code != "" {
		t.Fatal("non-admin created")
	}
	// Leaving the group makes the admin a user, ends their sessions, and
	// refuses the sign-in.
	if r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "n1", "email": "newadmin@acme.test", "groups": []string{"staff"}}); r.code != "" {
		t.Fatal("demoted admin signed in")
	}
	h.DB.First(&u, u.ID)
	var live int64
	h.DB.Model(&models.AuthSession{}).Where("user_id = ? AND revoked_at IS NULL", u.ID).Count(&live)
	if u.Role != models.RoleUser || live != 0 {
		t.Fatalf("after leaving the group: role %s, %d live sessions", u.Role, live)
	}

	// Once deleted, signing in doesn't bring the account back; an
	// administrator adding it again does, as a new account.
	again := jwt.MapClaims{"sub": "n1", "email": "newadmin@acme.test", "groups": []string{"pbx-admins"}}
	h.DB.Delete(&u)
	if r := ssoSignIn(t, app, idp, id, again); r.code != "" || !strings.Contains(r.err, "deleted") {
		t.Fatalf("a deleted admin signed in: %+v", r)
	}
	back := models.User{Username: "newadmin@acme.test", Email: "newadmin@acme.test", Password: "x", Role: models.RoleTenantAdmin, TenantID: u.TenantID, Enabled: true}
	if err := h.DB.Create(&back).Error; err != nil {
		t.Fatalf("adding them again: %v", err)
	}
	if r := ssoSignIn(t, app, idp, id, again); r.code == "" {
		t.Fatalf("added again, but can't sign in: %+v", r)
	}
}

func TestSSOThenTwoStepCode(t *testing.T) {
	app, _, idp := ssoApp(t)
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	id := addProvider(t, app, admin, "/api/tenant/sso-providers", nil, idp)
	secret, _ := setUpTOTP(t, app, admin, "correct horse")

	// The provider checked no second factor: CallSign's code comes next.
	r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"email": "admin@acme.test"})
	code, out := exchange(t, app, r.code)
	ch, _ := out["challenge"].(string)
	if code != 200 || out["mfa_required"] != true || ch == "" || out["token"] != nil {
		t.Fatalf("exchange: %d %v", code, out)
	}
	// Setup spent this step's code; the next step's works.
	next, _ := totp.Code(secret, totp.Step(time.Now())+1)
	code, out = call(t, app, "POST", "/api/auth/mfa/verify", "", `{"challenge":"`+ch+`","code":"`+next+`"}`)
	if code != 200 || out["token"] == nil {
		t.Fatalf("verify: %d %v", code, out)
	}
	// It did (amr): straight in.
	time.Sleep(10 * time.Millisecond)
	r = ssoSignIn(t, app, idp, id, jwt.MapClaims{"email": "admin@acme.test", "amr": []string{"mfa"}})
	if code, out := exchange(t, app, r.code); code != 200 || out["token"] == nil {
		t.Fatalf("amr mfa: %d %v", code, out)
	}
}

func TestSSOSystemProviderAndTenants(t *testing.T) {
	app, h, idp := ssoApp(t)
	sys := models.User{Username: "root", Email: "root@ops.test", Role: models.RoleSystemAdmin, Enabled: true}
	sys.SetPassword("correct horse")
	h.DB.Create(&sys)
	other := models.Tenant{Name: "Other", Domain: "other.test", Enabled: true}
	h.DB.Create(&other)
	otherAdmin := models.User{Username: "oa", Email: "oa@other.test", Role: models.RoleTenantAdmin, TenantID: &other.ID, Enabled: true}
	otherAdmin.SetPassword("correct horse")
	h.DB.Create(&otherAdmin)

	root := signIn(t, app, "/api/auth/admin/login", "root")
	sysID := addProvider(t, app, root, "/api/system/sso-providers", map[string]interface{}{"name": "Ops", "new_users": "create", "admin_groups": "x"}, idp)
	var sp models.IdentityProvider
	h.DB.First(&sp, sysID)
	if sp.TenantID != nil || sp.NewUsers != models.IdPMatchOnly || sp.AdminGroups != "" {
		t.Fatalf("system provider: %+v", sp)
	}
	// It signs in system admins only.
	if r := ssoSignIn(t, app, idp, sysID, jwt.MapClaims{"sub": "r", "email": "root@ops.test"}); r.code == "" {
		t.Fatalf("system admin: %+v", r)
	}
	if r := ssoSignIn(t, app, idp, sysID, jwt.MapClaims{"sub": "a", "email": "admin@acme.test"}); r.code != "" {
		t.Fatal("tenant admin through the system provider")
	}

	// A tenant's provider reaches only its own admins, not another tenant's
	// or a system admin with the same email.
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	id := addProvider(t, app, admin, "/api/tenant/sso-providers", nil, idp)
	for _, email := range []string{"oa@other.test", "root@ops.test"} {
		if r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": email, "email": email}); r.code != "" {
			t.Fatalf("%s through Acme's provider", email)
		}
	}
	// Another tenant's admin can't see or change Acme's provider.
	_, out := call(t, app, "POST", "/api/auth/admin/login", "", `{"username":"oa","password":"correct horse","domain":"other.test"}`)
	oa, _ := out["token"].(string)
	if code, _ := call(t, app, "PUT", "/api/tenant/sso-providers/"+id, oa, `{"name":"x"}`); code != 404 {
		t.Fatalf("other tenant changed it: %d", code)
	}
	// Options: other.test sees only the system's.
	_, out = call(t, app, "GET", "/api/auth/sso/options?domain=other.test", "", "")
	if opts := out["data"].([]interface{}); len(opts) != 1 || opts[0].(map[string]interface{})["system"] != true {
		t.Fatalf("other.test options: %v", opts)
	}
	// A turned-off provider can't start.
	h.DB.Model(&models.IdentityProvider{}).Where("id = ?", id).Update("enabled", false)
	if r := ssoSignIn(t, app, idp, id, nil); r.err == "" {
		t.Fatal("turned-off provider started")
	}
}

func TestSSORefusesSharedIssuer(t *testing.T) {
	app, _, _ := ssoApp(t)
	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	b := `{"name":"MS","type":"entra","issuer":"https://login.microsoftonline.com/{tenantid}/v2.0","client_id":"x","client_secret":"y"}`
	code, out := call(t, app, "POST", "/api/tenant/sso-providers", admin, b)
	if code != 400 || !strings.Contains(out["error"].(string), "shared issuer") {
		t.Fatalf("placeholder issuer: %d %v", code, out)
	}
}

func TestSSOOnly(t *testing.T) {
	app, h, idp := ssoApp(t)
	var tenant models.Tenant
	h.DB.Where("domain = ?", "acme.test").First(&tenant)
	tid := tenant.ID
	second := models.User{Username: "admin2", Email: "admin2@acme.test", Role: models.RoleTenantAdmin, TenantID: &tid, Enabled: true}
	second.SetPassword("correct horse")
	h.DB.Create(&second)
	var first models.User
	h.DB.Where("username = ?", "admin").First(&first)

	admin := signIn(t, app, "/api/auth/admin/login", "admin")
	other := signIn(t, app, "/api/auth/admin/login", "admin2")
	pw := func(name string) (int, map[string]interface{}) {
		return call(t, app, "POST", "/api/auth/admin/login", "", `{"username":"`+name+`","password":"correct horse","domain":"acme.test"}`)
	}
	put := func(body string) (int, map[string]interface{}) {
		return call(t, app, "PUT", "/api/tenant/sign-in-policy", admin, body)
	}

	// Not without a provider, or without an emergency access admin.
	if code, out := put(`{"password_sign_in":"sso_only","break_glass_user_ids":[` + uitoa(first.ID) + `]}`); code != 400 {
		t.Fatalf("without a provider: %d %v", code, out)
	}
	id := addProvider(t, app, admin, "/api/tenant/sso-providers", nil, idp)
	if code, _ := put(`{"password_sign_in":"sso_only","break_glass_user_ids":[]}`); code != 400 {
		t.Fatalf("without an emergency admin: %d", code)
	}
	// Only the tenant's own admins can be chosen.
	var pat models.User
	h.DB.Where("username = ?", "pat").First(&pat)
	if code, _ := put(`{"password_sign_in":"sso_only","break_glass_user_ids":[` + uitoa(pat.ID) + `]}`); code != 400 {
		t.Fatalf("a plain user as emergency admin: %d", code)
	}

	// admin is the emergency admin; admin2's password sign-in ends.
	code, out := put(`{"password_sign_in":"sso_only","break_glass_user_ids":[` + uitoa(first.ID) + `]}`)
	if code != 200 || out["sessions_ended"] != float64(1) {
		t.Fatalf("turn on: %d %v", code, out)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", other, ""); code != 401 {
		t.Fatalf("admin2's password session lives on: %d", code)
	}
	if code, _ := call(t, app, "GET", "/api/auth/me", admin, ""); code != 200 {
		t.Fatalf("the emergency admin was signed out: %d", code)
	}
	code, out = call(t, app, "GET", "/api/tenant/sign-in-policy", admin, "")
	if d := out["data"].(map[string]interface{}); code != 200 || d["in_effect"] != true {
		t.Fatalf("policy: %d %v", code, out)
	}

	// Passwords: refused for admin2 (after the password check), fine for the
	// emergency admin. A wrong password still says only that.
	if code, out := pw("admin2"); code != 403 || out["code"] != "sso_only" {
		t.Fatalf("admin2 by password: %d %v", code, out)
	}
	if code, out := call(t, app, "POST", "/api/auth/admin/login", "", `{"username":"admin2","password":"wrong","domain":"acme.test"}`); code != 401 || out["code"] != nil {
		t.Fatalf("wrong password: %d %v", code, out)
	}
	if code, _ := pw("admin"); code != 200 {
		t.Fatalf("emergency admin by password: %d", code)
	}
	// SSO still works for admin2.
	if r := ssoSignIn(t, app, idp, id, jwt.MapClaims{"sub": "a2", "email": "admin2@acme.test"}); r.code == "" {
		t.Fatalf("admin2 by SSO: %+v", r)
	}

	canMail(t, h)
	// No reset token for admin2; the emergency admin still gets one. The
	// answer is the same.
	reset := func(email string) int64 {
		code, out := call(t, app, "POST", "/api/auth/password/reset", "", `{"email":"`+email+`"}`)
		if code != 200 || out["message"] == nil {
			t.Fatalf("reset %s: %d %v", email, code, out)
		}
		var n int64
		h.DB.Model(&models.PasswordResetToken{}).Count(&n)
		return n
	}
	if n := reset("admin2@acme.test"); n != 0 {
		t.Fatal("reset token for an SSO-only admin")
	}
	if n := reset("admin@acme.test"); n != 1 {
		t.Fatal("no reset token for the emergency admin")
	}

	// Turning the provider off lets passwords work again, so nobody is
	// locked out.
	h.DB.Model(&models.IdentityProvider{}).Where("tenant_id = ?", tid).Update("enabled", false)
	if code, _ := pw("admin2"); code != 200 {
		t.Fatalf("provider off: %d", code)
	}
	h.DB.Model(&models.IdentityProvider{}).Where("tenant_id = ?", tid).Update("enabled", true)

	// Back to passwords.
	if code, _ := put(`{"password_sign_in":"allowed","break_glass_user_ids":[]}`); code != 200 {
		t.Fatal("turn off")
	}
	if code, _ := pw("admin2"); code != 200 {
		t.Fatal("password after turning SSO only off")
	}
}
