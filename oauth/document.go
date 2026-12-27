package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"syscall"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

const (
	maxDocument     = 16 << 10
	documentTimeout = 5 * time.Second
)

var documentPattern = regexp.MustCompile(`^https://[a-z0-9-]+(\.[a-z0-9-]+)*\.[a-z][a-z0-9-]*/[!$-;=?-Z_a-z~]+$`)

// fromDocument reads the app's details from the URL that is its ID. They are only
// stored once the owner allows the app.
func (s Service) fromDocument(ctx context.Context, id string) (Client, error) {
	unusable := &Error{"invalid_client", "The app's details could not be read from its address."}
	parsed, err := url.Parse(id)
	if err != nil || len(id) > maxURILength || !documentPattern.MatchString(id) || parsed.EscapedPath() != parsed.JoinPath().EscapedPath() {
		return Client{}, unusable
	}

	ctx, cancel := context.WithTimeout(ctx, documentTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return Client{}, unusable
	}
	request.Header.Set("Accept", "application/json")
	// RoundTrip never follows redirects.
	response, err := s.Documents.RoundTrip(request)
	if err != nil {
		return Client{}, unusable
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDocument+1))
	if err != nil || response.StatusCode != http.StatusOK || len(body) > maxDocument {
		return Client{}, unusable
	}

	var document struct {
		ID string `json:"client_id"`
		Registration
	}
	if json.Unmarshal(body, &document) != nil || document.ID != id {
		return Client{}, unusable
	}
	if document.AuthMethod != "" && document.AuthMethod != "none" {
		return Client{}, &Error{"invalid_client", "The app identifies itself in a way this server doesn't support."}
	}
	if err := document.validate(); err != nil {
		return Client{}, err
	}

	return Client{ID: id, Name: document.Name, RedirectURIs: db.NewJSON(document.RedirectURIs), CreatedAt: date.Now(ctx)}, nil
}

// PublicOnly returns a transport that connects only to public addresses. Anyone
// can name a document to fetch, so it must not reach this server's own network.
// The check runs on the address being dialed, after DNS.
func PublicOnly() http.RoundTripper {
	dialer := &net.Dialer{Timeout: documentTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		target, err := netip.ParseAddrPort(address)
		if err != nil || target.Port() != 443 || !isPublic(target.Addr()) {
			return errors.New("oauth: not a public address")
		}

		return nil
	}}

	return &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: maxDocument, TLSHandshakeTimeout: documentTimeout}
}

// reserved holds the special-purpose networks that netip has no method for.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

var publicIPv6 = netip.MustParsePrefix("2000::/3")

func isPublic(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.Is6() && !publicIPv6.Contains(address) {
		return false
	}
	for _, network := range reserved {
		if network.Contains(address) {
			return false
		}
	}

	return true
}
