package huawei

import "testing"

func TestRemoteRestoresHuaweiReturnURL(t *testing.T) {
	s := SignIn{Origin: "http://localhost:8000"}
	in := []byte("service=http%3A%2F%2Flocalhost%3A8000%2F__h%2Foauth-login5.cloud.huawei.com%2Foauth2%2Fv3%2FloginCallback&loginUrl=http://localhost:8000/__h/id7.cloud.huawei.com/CAS/mobile/standard/welcome.html")
	got := string(s.remote(in, "id7.cloud.huawei.com"))
	want := "service=https%3A%2F%2Foauth-login5.cloud.huawei.com%2Foauth2%2Fv3%2FloginCallback&loginUrl=https://id7.cloud.huawei.com/CAS/mobile/standard/welcome.html"
	if got != want {
		t.Fatalf("got %s", got)
	}
}

func TestLocalThenRemoteRoundTrip(t *testing.T) {
	s := SignIn{Origin: "http://localhost:8000"}
	orig := []byte(`{"service":"https://oauth-login5.cloud.huawei.com/oauth2/v3/loginCallback"}`)
	back := s.remote(s.local(orig), "id7.cloud.huawei.com")
	if string(back) != string(orig) {
		t.Fatalf("got %s", back)
	}
}

func TestAuthorizeQueryKeepsHuaweiScopes(t *testing.T) {
	s := SignIn{Origin: "http://localhost:8000"}
	orig := []byte(AuthorizeURL("s1"))
	back := s.remote(s.local(orig), "oauth-login.cloud.huawei.com")
	if string(back) != string(orig) {
		t.Fatalf("got %s", back)
	}
}

func TestCodeFromAnHmsAddress(t *testing.T) {
	code, err := CodeFrom("hms://redirect_url?code=a+b%2Fc%3D&state=s1")
	if err != nil || code != "a+b/c=" {
		t.Fatalf("got %q, %v", code, err)
	}
	if _, err := CodeFrom("https://id.example/?errorcode=5"); err == nil {
		t.Error("an address without a code was accepted")
	}
}
