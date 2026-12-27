package oauth

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"go.laravel.com/db"
)

func TestClientAllowsOnlyItsRedirectURIs(t *testing.T) {
	client := Client{RedirectURIs: db.NewJSON([]string{"https://app.example/cb?x=1", "http://127.0.0.1/cb", "http://localhost:9000/cb"})}

	for uri, want := range map[string]bool{
		"https://app.example/cb?x=1":           true,
		"https://app.example/cb":               false,
		"https://app.example/cb/?x=1":          false,
		"https://app.example:444/cb?x=1":       false,
		"https://APP.example/cb?x=1":           false,
		"https://app.example.evil.test/cb?x=1": false,
		"http://127.0.0.1:51234/cb":            true,
		"http://localhost:51234/cb":            true,
		"http://127.0.0.1:51234/other":         false,
		"http://127.0.0.1:51234/cb?x=1":        false,
		"http://[::1]:51234/cb":                false,
		"https://127.0.0.1:51234/cb":           false,
		"http://127.0.0.1:51234@evil.test/cb":  false,
		"http://127.0.0.1.evil.test:51234/cb":  false,
		"http://127.0.0.1:51234/cb#fragment":   false,
		"":                                     false,
	} {
		if got := client.Allows(uri); got != want {
			t.Errorf("Allows(%q) = %v, want %v", uri, got, want)
		}
	}
}

func TestRegistrationRefusesUnsafeRedirectURIs(t *testing.T) {
	for _, uri := range []string{
		"http://app.example/cb", "javascript:alert(1)", "cursor://cb", "//app.example/cb", "https://", "https:///cb",
		"https://user@app.example/cb", "https://app.example/cb#f", "https://app.example\\@evil.test/", "https://app.example/\r\nX: y",
		"https://app.example/\"x", "https://аpp.example/cb", "https://app.example/" + strings.Repeat("a", maxURILength),
	} {
		if (&Registration{RedirectURIs: []string{uri}}).validate() == nil {
			t.Errorf("%q was accepted", uri)
		}
	}
}

func TestDisplayNameDropsHiddenCharacters(t *testing.T) {
	for name, want := range map[string]string{
		"  Gem\u202eini\u200b \n App\x00 ": "Gemini App",
		"\u2066\u00ad":                     "Unnamed app",
		strings.Repeat("é", 200):           strings.Repeat("é", maxName) + "…",
	} {
		if got := displayName(name); got != want {
			t.Errorf("displayName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestDocumentsAreOnlyFetchedFromPublicAddresses(t *testing.T) {
	for address, want := range map[string]bool{
		"1.1.1.1": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.0.0.1": false, "172.17.0.1": false, "192.168.1.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "224.0.0.1": false, "255.255.255.255": false,
		"::1": false, "::": false, "fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "64:ff9b::7f00:1": false, "2002:7f00:1::": false,
	} {
		if got := isPublic(netip.MustParseAddr(address)); got != want {
			t.Errorf("isPublic(%s) = %v, want %v", address, got, want)
		}
	}

	reached := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer server.Close()
	request, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	if _, err := PublicOnly().RoundTrip(request); err == nil || !strings.Contains(err.Error(), "not a public address") || reached {
		t.Errorf("a local server was reached: %v, %v", reached, err)
	}
}
