package custom

import (
	"encoding/json"
	"testing"
	"time"

	basistheory "github.com/Basis-Theory/go-sdk/v9"
)

func TestSettersKeepOtherFields(t *testing.T) {
	id := "resource-id"
	name := "name"
	createdAt := time.Date(2026, 12, 28, 1, 2, 3, 0, time.UTC)
	entries := []*basistheory.IPAllowlistEntry{{Cidr: "203.0.113.0/24"}}

	application := func(set func(*basistheory.Application)) *basistheory.Application {
		a := &basistheory.Application{ID: &id, CreatedAt: &createdAt}
		set(a)
		return a
	}
	proxy := func(set func(*basistheory.Proxy)) *basistheory.Proxy {
		p := &basistheory.Proxy{ID: &id, CreatedAt: &createdAt}
		set(p)
		return p
	}

	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{
			"application name",
			application(func(a *basistheory.Application) { a.SetName(&name) }),
			`{"id":"resource-id","name":"name","created_at":"2026-12-28T01:02:03Z"}`,
		},
		{
			"application allowlist",
			application(func(a *basistheory.Application) { a.SetIPAllowlist(entries) }),
			`{"id":"resource-id","created_at":"2026-12-28T01:02:03Z","ip_allowlist":[{"cidr":"203.0.113.0/24"}]}`,
		},
		{
			"application empty allowlist",
			application(func(a *basistheory.Application) { a.SetIPAllowlist([]*basistheory.IPAllowlistEntry{}) }),
			`{"id":"resource-id","created_at":"2026-12-28T01:02:03Z","ip_allowlist":[]}`,
		},
		{
			"application nil allowlist",
			application(func(a *basistheory.Application) { a.SetIPAllowlist(nil) }),
			`{"id":"resource-id","created_at":"2026-12-28T01:02:03Z","ip_allowlist":null}`,
		},
		{
			"application nil date",
			application(func(a *basistheory.Application) { a.SetCreatedAt(nil) }),
			`{"id":"resource-id","created_at":null}`,
		},
		{
			"application inside a proxy request",
			&basistheory.PatchProxyRequest{
				Application: application(func(a *basistheory.Application) { a.SetIPAllowlist(entries) }),
			},
			`{"application":{"id":"resource-id","created_at":"2026-12-28T01:02:03Z","ip_allowlist":[{"cidr":"203.0.113.0/24"}]}}`,
		},
		{
			"proxy allowlist",
			proxy(func(p *basistheory.Proxy) { p.SetUnauthenticatedIPAllowlist(entries) }),
			`{"id":"resource-id","unauthenticated_ip_allowlist":[{"cidr":"203.0.113.0/24"}],"created_at":"2026-12-28T01:02:03Z"}`,
		},
		{
			"proxy empty allowlist",
			proxy(func(p *basistheory.Proxy) { p.SetUnauthenticatedIPAllowlist([]*basistheory.IPAllowlistEntry{}) }),
			`{"id":"resource-id","unauthenticated_ip_allowlist":[],"created_at":"2026-12-28T01:02:03Z"}`,
		},
		{
			"proxy nil allowlist",
			proxy(func(p *basistheory.Proxy) { p.SetUnauthenticatedIPAllowlist(nil) }),
			`{"id":"resource-id","unauthenticated_ip_allowlist":null,"created_at":"2026-12-28T01:02:03Z"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertJSON(t, tc.value, tc.want)
		})
	}
}

func TestSettersKeepConstantFields(t *testing.T) {
	key := &basistheory.EncryptionJwk{N: "n", E: "e"}
	key.SetKid("key-id")
	assertJSON(t, key, `{"kid":"key-id","n":"n","e":"e","kty":"RSA","use":"enc","alg":"RSA-OAEP-256"}`)
}

func assertJSON(t *testing.T, value any, want string) {
	t.Helper()
	got, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
