package huawei

import (
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"testing"
)

func TestAuthorizeURLSkipsTheBrokenConsentPage(t *testing.T) {
	address, err := url.Parse(AuthorizeURL("s1"))
	if err != nil {
		t.Fatal(err)
	}
	query := address.Query()
	if address.Host != "oauth-login.cloud.huawei.com" || query.Get("state") != "s1" || query.Get("redirect_uri") != "hms://redirect_url" || query.Has("prompt") {
		t.Errorf("got %s", address)
	}
}

func TestExchangeCodeFindsTheDataRegion(t *testing.T) {
	const obtained = `{"resultCode": 0, "accessToken": "a", "refreshToken": "r", "uid": "u1", "accessTokenExpireTime": 1900000000000}`
	for _, test := range []struct {
		name, account string
		want          Region
	}{
		{"home", `{"resultCode": 0, "siteId": 5, "nationalCode": "MA"}`, "dra"},
		{"europe", `{"resultCode": 0, "siteId": 7}`, "dre"},
		{"unknown site", `{"resultCode": 0, "siteId": 99}`, "dra"},
		{"failed lookup", `{"resultCode": 1001}`, "dra"},
	} {
		t.Run(test.name, func(t *testing.T) {
			transport := &answers{bodies: []string{obtained, test.account}}
			tokens, err := ExchangeCode(t.Context(), "code-1", HomeRegion, transport)
			if err != nil {
				t.Fatal(err)
			}
			if tokens.DataRegion != test.want || tokens.dataHost() != regions[test.want].data || tokens.RefreshExpiresAt == 0 || tokens.ExpiresAt != 1.9e9 {
				t.Errorf("got %+v, want region %s", tokens, test.want)
			}
			if want := []string{obtainPath, queryPath}; !slices.Equal(transport.paths(), want) {
				t.Errorf("sent %v, want %v", transport.paths(), want)
			}
			var sent map[string]string
			body, _ := io.ReadAll(transport.requests[0].Body)
			if err := json.Unmarshal(body, &sent); err != nil || sent["authorizationCode"] != "code-1" || sent["appId"] != hmsAppID {
				t.Errorf("sent %s", body)
			}
			if _, err := ParseTokens([]byte(JSON(tokens))); err != nil {
				t.Errorf("the saved tokens can't be read back: %v", err)
			}
		})
	}
}

func TestExchangeCodeReportsARejectedCode(t *testing.T) {
	_, err := ExchangeCode(t.Context(), "used", HomeRegion, &answers{bodies: []string{`{"resultCode": 20020001}`}})
	if !errors.Is(err, ErrAuth) {
		t.Errorf("got %v, want ErrAuth", err)
	}
}
