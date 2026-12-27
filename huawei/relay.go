package huawei

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	firstLoginHost = "oauth-login.cloud.huawei.com"
	caughtPath     = "/huawei/caught"
)

var (
	huaweiHost = regexp.MustCompile(`^[a-z0-9.-]+\.(huawei\.com|huawei\.ru|hicloud\.com|dbankcloud\.(com|cn|ru)|dbankcdn\.(com|cn|ru))$`)
	absolute   = regexp.MustCompile(`(https?:)(//|\\/\\/)([a-z0-9.-]+\.(?:huawei\.com|huawei\.ru|hicloud\.com|dbankcloud\.(?:com|cn|ru)|dbankcdn\.(?:com|cn|ru)))(:443)?`)
	encoded    = regexp.MustCompile(`(?i)https?%3A%2F%2F([a-z0-9.-]+\.(?:huawei\.com|huawei\.ru|hicloud\.com|dbankcloud\.(?:com|cn|ru)|dbankcdn\.(?:com|cn|ru)))(?:%3A443)?`)
	hmsLink    = regexp.MustCompile(`hms:(?:/|\\/){2}redirect_url\?[^"'\\\s]*`)
	pastedCode = regexp.MustCompile(`[?&]code=([^&#'"\s]+)`)
)

// SignIn is one Huawei login relayed through this server, so the browser never
// has to catch the hms:// redirect itself.
type SignIn struct {
	Origin    string
	Host      string
	Hits      int
	Secure    bool
	Transport http.RoundTripper
	Code      string
	State     string
	Left      bool
}

// CodeFrom finds the sign-in code in an hms:// address or a page that names one.
func CodeFrom(text string) (string, error) {
	found := pastedCode.FindStringSubmatch(text)
	if found == nil {
		return "", errors.New("there is no sign-in code in that")
	}

	return url.PathUnescape(found[1])
}

func stateFrom(text string) string {
	u, err := url.Parse(strings.ReplaceAll(text, `\/`, `/`))
	if err != nil {
		return ""
	}

	return u.Query().Get("state")
}

// Serve relays one browser request to Huawei and records a code or a leave.
func (s *SignIn) Serve(w http.ResponseWriter, r *http.Request, skipCookies []string) {
	if s.Host == "" {
		s.Host = firstLoginHost
	}
	host, path := s.upstream(r)
	if !huaweiHost.MatchString(host) {
		http.Error(w, "not a Huawei host", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(path, "/AMW/") {
		s.Left = true
		http.Redirect(w, r, "/huawei", http.StatusFound)
		return
	}
	if path == "/CAS/remoteLogin" && !strings.HasPrefix(r.URL.Path, "/__h/") && document(r) {
		s.Hits++
		if s.Hits > 2 {
			s.Left = true
			http.Redirect(w, r, "/huawei", http.StatusFound)
			return
		}
	}
	if strings.HasPrefix(r.URL.Path, "/__h/") && r.Method == http.MethodGet && document(r) {
		s.Host = host
		if r.URL.RawQuery != "" {
			path += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, "/"+strings.TrimLeft(path, "/"), http.StatusTemporaryRedirect)
		return
	}
	s.proxy(skipCookies).ServeHTTP(w, r)
}

func (s *SignIn) upstream(r *http.Request) (host, path string) {
	if rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/__h/"); ok {
		host, path, _ = strings.Cut(rest, "/")
		return host, "/" + path
	}

	return s.Host, r.URL.EscapedPath()
}

func document(r *http.Request) bool {
	dest := r.Header.Get("Sec-Fetch-Dest")
	if dest != "" {
		return dest == "document"
	}

	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func (s *SignIn) proxy(skipCookies []string) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport: s.transport(),
		Rewrite: func(p *httputil.ProxyRequest) {
			host, path := s.upstream(p.In)
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "https", host, host
			p.Out.URL.RawPath = path
			p.Out.URL.Path, _ = url.PathUnescape(path)
			p.Out.URL.RawQuery = string(s.remote([]byte(p.In.URL.RawQuery), host))
			p.Out.Header.Del("Accept-Encoding")
			p.Out.Header.Set("Cookie", huaweiCookies(p.In.Header.Get("Cookie"), skipCookies))
			if p.Out.Header.Get("Origin") != "" {
				p.Out.Header.Set("Origin", "https://"+host)
			}
			if ref, err := url.Parse(p.Out.Header.Get("Referer")); err == nil && ref.Host != "" {
				from, rest := s.Host, ref.EscapedPath()
				if after, ok := strings.CutPrefix(rest, "/__h/"); ok {
					from, rest, _ = strings.Cut(after, "/")
					rest = "/" + rest
				}
				refOut := "https://" + from + rest
				if ref.RawQuery != "" {
					refOut += "?" + string(s.remote([]byte(ref.RawQuery), from))
				}
				p.Out.Header.Set("Referer", refOut)
			}
			if p.Out.Body != nil {
				body, err := io.ReadAll(p.Out.Body)
				p.Out.Body.Close()
				if err != nil {
					p.Out.Body = io.NopCloser(bytes.NewReader(nil))
					return
				}
				body = s.remote(body, host)
				p.Out.Body = io.NopCloser(bytes.NewReader(body))
				p.Out.ContentLength = int64(len(body))
				p.Out.Header.Set("Content-Length", strconv.Itoa(len(body)))
			}
		},
		ModifyResponse: func(res *http.Response) error {
			for _, h := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only", "X-Frame-Options", "Strict-Transport-Security"} {
				res.Header.Del(h)
			}
			cookies := res.Header.Values("Set-Cookie")
			res.Header.Del("Set-Cookie")
			for _, line := range cookies {
				if c, err := http.ParseSetCookie(line); err == nil {
					c.Domain, c.Path, c.Secure, c.SameSite = "", "/", s.Secure, http.SameSiteLaxMode
					res.Header.Add("Set-Cookie", c.String())
				}
			}
			if allow := res.Header.Get("Access-Control-Allow-Origin"); allow != "" {
				res.Header.Set("Access-Control-Allow-Origin", s.Origin)
			}
			if to := res.Header.Get("Location"); strings.HasPrefix(to, "hms:") {
				s.take(to)
				res.Header.Set("Location", s.Origin+caughtPath)
			} else if to != "" {
				if strings.Contains(to, "/AMW/") {
					s.Left = true
					res.Header.Set("Location", s.Origin+"/huawei")
				} else {
					res.Header.Set("Location", string(s.local([]byte(to))))
				}
			}
			kind := strings.ToLower(res.Header.Get("Content-Type"))
			if kind != "" && !strings.Contains(kind, "html") && !strings.Contains(kind, "json") && !strings.Contains(kind, "javascript") && !strings.Contains(kind, "text") && !strings.Contains(kind, "xml") {
				return nil
			}
			body, err := io.ReadAll(res.Body)
			if err != nil {
				return err
			}
			res.Body.Close()
			if found := hmsLink.Find(body); found != nil {
				s.take(string(found))
				body = hmsLink.ReplaceAll(body, []byte(s.Origin+caughtPath))
			}
			body = s.local(body)
			res.Body = io.NopCloser(bytes.NewReader(body))
			res.ContentLength = int64(len(body))
			res.Header.Set("Content-Length", strconv.Itoa(len(body)))
			res.Header.Del("Etag")
			res.Header.Set("Cache-Control", "no-store")

			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "Wristbridge could not reach Huawei", http.StatusBadGateway)
		},
	}
}

func (s *SignIn) take(text string) {
	code, err := CodeFrom(text)
	if err != nil {
		return
	}
	s.Code, s.State = code, stateFrom(text)
}

func (s *SignIn) transport() http.RoundTripper {
	if s.Transport != nil {
		return s.Transport
	}

	return http.DefaultTransport
}

// Local turns a Huawei address into one that goes through this server.
func (s *SignIn) Local(address string) string {
	return string(s.local([]byte(address)))
}

func (s *SignIn) local(text []byte) []byte {
	text = absolute.ReplaceAllFunc(text, func(found []byte) []byte {
		host := absolute.FindSubmatch(found)[3]
		to := s.Origin + "/__h/" + string(host)
		if bytes.Contains(found, []byte(`\/`)) {
			to = strings.ReplaceAll(to, "/", `\/`)
		}

		return []byte(to)
	})
	encodedOrigin := url.QueryEscape(s.Origin)

	return encoded.ReplaceAllFunc(text, func(found []byte) []byte {
		host := encoded.FindSubmatch(found)[1]

		return []byte(encodedOrigin + "%2F__h%2F" + string(host))
	})
}

func (s *SignIn) remote(text []byte, host string) []byte {
	plain := regexp.QuoteMeta(s.Origin)
	text = regexp.MustCompile(plain+`/__h/([a-z0-9.-]+)`).ReplaceAll(text, []byte("https://$1"))
	text = regexp.MustCompile(regexp.QuoteMeta(strings.ReplaceAll(s.Origin, "/", `\/`))+`\\/__h\\/([a-z0-9.-]+)`).ReplaceAll(text, []byte(`https:\/\/$1`))
	text = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(url.QueryEscape(s.Origin))+`%2F__h%2F([a-z0-9.-]+)`).ReplaceAll(text, []byte("https%3A%2F%2F$1"))
	text = bytes.ReplaceAll(text, []byte(s.Origin), []byte("https://"+host))
	text = bytes.ReplaceAll(text, []byte(strings.ReplaceAll(s.Origin, "/", `\/`)), []byte(`https:\/\/`+host))
	text = bytes.ReplaceAll(text, []byte(url.QueryEscape(s.Origin)), []byte("https%3A%2F%2F"+host))
	text = bytes.ReplaceAll(text, []byte(strings.ToLower(url.QueryEscape(s.Origin))), []byte("https%3A%2F%2F"+host))

	return text
}

func huaweiCookies(header string, skip []string) string {
	if header == "" {
		return ""
	}
	skipping := map[string]bool{}
	for _, name := range skip {
		skipping[name] = true
	}
	var kept []string
	for _, part := range strings.Split(header, ";") {
		name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
		if name == "" || skipping[name] {
			continue
		}
		kept = append(kept, strings.TrimSpace(part))
	}

	return strings.Join(kept, "; ")
}
