// Package oidc signs people in through an OpenID Connect provider: the
// authorization code flow with PKCE (RFC 7636), and the checks on the ID
// token that OpenID Connect Core 1.0 section 3.1.3.7 asks for.
//
// It uses the standard library and golang-jwt. Provider URLs are set by
// tenants, so every request goes through the egress guard.
package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"callsign/utils/egress"

	"github.com/golang-jwt/jwt/v5"
)

// Do sends a request to a provider. Tests replace it to reach a stand-in
// provider on localhost, which the egress guard refuses.
var Do = func(req *http.Request) (*http.Response, error) { return egress.Do(req, 15*time.Second) }

// Config is what a provider says about itself at
// /.well-known/openid-configuration.
type Config struct {
	Issuer                 string   `json:"issuer"`
	AuthorizationEndpoint  string   `json:"authorization_endpoint"`
	TokenEndpoint          string   `json:"token_endpoint"`
	JWKSURI                string   `json:"jwks_uri"`
	TokenAuthMethods       []string `json:"token_endpoint_auth_methods_supported"`
	IDTokenSigningAlgs     []string `json:"id_token_signing_alg_values_supported"`
	CodeChallengeMethods   []string `json:"code_challenge_methods_supported"`
	ResponseTypesSupported []string `json:"response_types_supported"`
}

// Provider is a discovered provider and its keys.
type Provider struct {
	Config  Config
	mu      sync.Mutex
	keys    map[string]interface{} // by kid; "" for a key without one
	fetched time.Time
}

const (
	discoveryTTL = time.Hour
	leeway       = time.Minute
)

// KeyRefetch is how soon after the last fetch the keys may be fetched again
// for a token naming a key that isn't known, so made-up key ids can't make
// the server fetch on every sign-in.
var KeyRefetch = 10 * time.Second

var (
	cacheMu sync.Mutex
	cache   = map[string]cached{}
)

type cached struct {
	p  *Provider
	at time.Time
}

// ErrPlaceholderIssuer is an issuer with {tenantid} in it: a "common"
// endpoint any directory can sign in through.
var ErrPlaceholderIssuer = errors.New("this is a shared issuer for any directory; use your own directory's issuer URL")

// Discover fetches (or returns the cached) configuration and keys of the
// provider at issuer. The configuration must name the same issuer.
func Discover(ctx context.Context, issuer string) (*Provider, error) {
	issuer = strings.TrimSpace(issuer)
	if strings.Contains(issuer, "{") {
		return nil, ErrPlaceholderIssuer
	}
	cacheMu.Lock()
	if c, ok := cache[issuer]; ok && time.Since(c.at) < discoveryTTL {
		cacheMu.Unlock()
		return c.p, nil
	}
	cacheMu.Unlock()

	var cfg Config
	if err := getJSON(ctx, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", &cfg); err != nil {
		return nil, fmt.Errorf("couldn't read the provider's configuration: %w", err)
	}
	if strings.Contains(cfg.Issuer, "{") {
		return nil, ErrPlaceholderIssuer
	}
	if cfg.Issuer != issuer {
		return nil, fmt.Errorf("the provider calls itself %q, not %q", cfg.Issuer, issuer)
	}
	if cfg.AuthorizationEndpoint == "" || cfg.TokenEndpoint == "" || cfg.JWKSURI == "" {
		return nil, errors.New("the provider's configuration is missing its endpoints")
	}
	p := &Provider{Config: cfg}
	if err := p.fetchKeys(ctx); err != nil {
		return nil, err
	}
	cacheMu.Lock()
	cache[issuer] = cached{p: p, at: time.Now()}
	cacheMu.Unlock()
	return p, nil
}

// Forget drops a cached provider (its settings changed).
func Forget(issuer string) {
	cacheMu.Lock()
	delete(cache, strings.TrimSpace(issuer))
	cacheMu.Unlock()
}

func getJSON(ctx context.Context, u string, v interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", req.URL.Host, res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v)
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (p *Provider) fetchKeys(ctx context.Context) error {
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := getJSON(ctx, p.Config.JWKSURI, &set); err != nil {
		return fmt.Errorf("couldn't read the provider's signing keys: %w", err)
	}
	keys := map[string]interface{}{}
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if key, err := k.public(); err == nil {
			keys[k.Kid] = key
		}
	}
	if len(keys) == 0 {
		return errors.New("the provider publishes no signing keys this server can use")
	}
	p.mu.Lock()
	p.keys, p.fetched = keys, time.Now()
	p.mu.Unlock()
	return nil
}

func b64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func (k jwk) public() (interface{}, error) {
	switch k.Kty {
	case "RSA":
		n, err := b64(k.N)
		if err != nil {
			return nil, err
		}
		e, err := b64(k.E)
		if err != nil || len(e) == 0 || len(e) > 4 {
			return nil, errors.New("bad exponent")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if pub.N.BitLen() < 2048 {
			return nil, errors.New("RSA key too short")
		}
		return pub, nil
	case "EC":
		if k.Crv != "P-256" {
			return nil, errors.New("unsupported curve")
		}
		x, err1 := b64(k.X)
		y, err2 := b64(k.Y)
		if err1 != nil || err2 != nil {
			return nil, errors.New("bad point")
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
			return nil, errors.New("point not on curve")
		}
		return pub, nil
	}
	return nil, errors.New("unsupported key type")
}

// key finds the key a token names, fetching the keys again (at most once a
// minute) when it's new: providers rotate them.
func (p *Provider) key(ctx context.Context, kid string) (interface{}, error) {
	p.mu.Lock()
	k, ok := p.keys[kid]
	if !ok && kid == "" && len(p.keys) == 1 {
		for _, only := range p.keys {
			k, ok = only, true
		}
	}
	stale := time.Since(p.fetched) >= KeyRefetch
	p.mu.Unlock()
	if ok {
		return k, nil
	}
	if !stale {
		return nil, errors.New("unknown signing key")
	}
	if err := p.fetchKeys(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if k, ok := p.keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("unknown signing key")
}

// Random returns a URL-safe random string of n bytes.
func Random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Challenge is the PKCE S256 challenge for a verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthURL is where to send the person to sign in.
func (p *Provider) AuthURL(clientID, redirectURI, state, nonce, verifier string, extra url.Values) string {
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {Challenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	for k, v := range extra {
		q[k] = v
	}
	sep := "?"
	if strings.Contains(p.Config.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return p.Config.AuthorizationEndpoint + sep + q.Encode()
}

// Exchange trades the code for the ID token, from the server, with the
// client secret.
func (p *Provider) Exchange(ctx context.Context, clientID, secret, code, verifier, redirectURI string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	// client_secret_basic is the default every provider must take; use
	// client_secret_post when that's all the provider lists.
	post := len(p.Config.TokenAuthMethods) > 0 && !has(p.Config.TokenAuthMethods, "client_secret_basic") &&
		has(p.Config.TokenAuthMethods, "client_secret_post")
	if post {
		form.Set("client_id", clientID)
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Config.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if !post {
		req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	}
	res, err := Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't reach the provider: %w", err)
	}
	defer res.Body.Close()
	var out struct {
		IDToken     string `json:"id_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out)
	if res.StatusCode != http.StatusOK || out.IDToken == "" {
		if out.Error != "" {
			return "", fmt.Errorf("the provider refused the sign-in: %s", out.Error)
		}
		return "", fmt.Errorf("the provider answered %d", res.StatusCode)
	}
	return out.IDToken, nil
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Claims are an ID token's claims, after its checks.
type Claims map[string]interface{}

// Verify checks an ID token: its signature against the provider's keys
// (RS256 or ES256), its issuer, audience, authorized party, expiry and
// nonce.
func (p *Provider) Verify(ctx context.Context, raw, clientID, nonce string) (Claims, error) {
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (interface{}, error) {
		kid, _ := t.Header["kid"].(string)
		return p.key(ctx, kid)
	},
		jwt.WithValidMethods([]string{"RS256", "ES256"}),
		jwt.WithIssuer(p.Config.Issuer),
		jwt.WithAudience(clientID),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(leeway),
	)
	if err != nil {
		return nil, fmt.Errorf("the provider's token didn't check out: %w", err)
	}
	aud, _ := claims.GetAudience()
	azp, _ := claims["azp"].(string)
	if (len(aud) > 1 || azp != "") && azp != clientID {
		return nil, errors.New("the provider's token was issued to another app")
	}
	if n, _ := claims["nonce"].(string); nonce == "" || n != nonce {
		return nil, errors.New("the provider's token is for another sign-in")
	}
	if sub, _ := claims["sub"].(string); sub == "" {
		return nil, errors.New("the provider's token names no one")
	}
	return Claims(claims), nil
}

// String is a claim as a string ("" if absent or not a string).
func (c Claims) String(name string) string {
	s, _ := c[name].(string)
	return s
}

// Strings is a claim as a list: an array of strings, or one string.
func (c Claims) Strings(name string) []string {
	switch v := c[name].(type) {
	case string:
		return []string{v}
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Bool is a claim that may be sent as true or "true". ok is false when the
// claim is absent.
func (c Claims) Bool(name string) (v, ok bool) {
	switch x := c[name].(type) {
	case bool:
		return x, true
	case string:
		return strings.EqualFold(x, "true"), true
	}
	return false, false
}
