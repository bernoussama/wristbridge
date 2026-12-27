package huawei

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// answers replies to each request with the next answer and records the paths.
type answers struct {
	bodies   []string
	requests []*http.Request
}

func (a *answers) RoundTrip(r *http.Request) (*http.Response, error) {
	body := a.bodies[len(a.requests)]
	a.requests = append(a.requests, r)

	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (a *answers) paths() []string {
	var paths []string
	for _, r := range a.requests {
		paths = append(paths, r.URL.Path)
	}

	return paths
}

func testClient(tokens Tokens, bodies ...string) (*Client, *answers, *[]Tokens) {
	transport, saved := &answers{bodies: bodies}, &[]Tokens{}
	save := func(_ context.Context, tokens Tokens) error {
		*saved = append(*saved, tokens)

		return nil
	}

	return NewClient(tokens, save, transport, 0), transport, saved
}

func validTokens() Tokens {
	return Tokens{
		Region: "dra", AccessToken: "old", RefreshToken: "r1", UID: "u1", SiteID: json.Number("7"),
		ExpiresAt: float64(time.Now().Add(time.Hour).Unix()), RefreshExpiresAt: float64(time.Now().Add(100 * 24 * time.Hour).Unix()),
	}
}

func TestExpiredAccessTokenIsRefreshedFirst(t *testing.T) {
	tokens := validTokens()
	tokens.ExpiresAt = float64(time.Now().Add(time.Minute).Unix())
	client, sent, saved := testClient(tokens, `{"resultCode": 0, "accessToken": "new", "refreshToken": "r1"}`, `{"resultCode": 0}`)

	if _, err := client.BindDevices(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{refreshPath, pathBindDevices}; !slices.Equal(sent.paths(), want) {
		t.Errorf("sent %v, want %v", sent.paths(), want)
	}
	if got := sent.requests[1]; got.Header.Get("x-token") != "new" || got.URL.Host != "sportdata-dre.things.dbankcloud.com" {
		t.Errorf("queried %s with token %q", got.URL.Host, got.Header.Get("x-token"))
	}
	if len(*saved) != 1 || (*saved)[0].AccessToken != "new" || (*saved)[0].RefreshExpiresAt != tokens.RefreshExpiresAt {
		t.Errorf("saved %+v, want the new token with the old refresh expiry", *saved)
	}
}

func TestRejectedTokenAndUserIDAreRetried(t *testing.T) {
	client, sent, _ := testClient(validTokens(),
		`{"resultCode": 1004}`, `{"resultCode": 0, "accessToken": "new", "refreshToken": "r2"}`, `{"resultCode": 20010004}`, `{"resultCode": 0}`)

	if _, err := client.BindDevices(t.Context()); err != nil {
		t.Fatal(err)
	}
	if last := sent.requests[3]; last.Header.Get("x-huid") != "" || last.Header.Get("x-token") != "new" {
		t.Errorf("last headers = %v", last.Header)
	}
}

func TestErrorsSayWhetherToSignInAgain(t *testing.T) {
	client, _, _ := testClient(validTokens(), `{"resultCode": 1004}`, `{"resultCode": 20020003}`, `{"resultCode": 1001}`)

	if _, err := client.BindDevices(t.Context()); !errors.Is(err, ErrAuth) {
		t.Errorf("got %v, want ErrAuth", err)
	}
	if _, err := client.BindDevices(t.Context()); errors.Is(err, ErrAuth) || err == nil {
		t.Errorf("got %v, want a cloud error", err)
	}
}

func TestSeriesStopsAtTheTargetVersion(t *testing.T) {
	client, sent, _ := testClient(validTokens(),
		`{"resultCode": 0, "currentVersion": 150, "detailInfos": [{"a": 1}]}`, `{"resultCode": 0, "currentVersion": 200, "detailInfos": [{"a": 2}]}`)

	records, version, err := client.Series(t.Context(), Series{ID: 7}, 100, 200)
	if err != nil || version != 200 || len(records) != 2 || len(sent.requests) != 2 {
		t.Errorf("got %v at %d after %d requests, %v", records, version, len(sent.requests), err)
	}
}
