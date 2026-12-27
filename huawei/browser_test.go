package huawei

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

// The browser must notice hms:// however the sign-in page sends it there.
func TestBrowserCatchesTheRedirect(t *testing.T) {
	if _, err := exec.LookPath("chromium"); err != nil {
		if _, err := exec.LookPath("google-chrome"); err != nil {
			t.Skip("needs Chrome or Chromium")
		}
	}
	const redirect = "hms://redirect_url?code=a+b%2Fc%3D&state=s1"
	for name, serve := range map[string]http.HandlerFunc{
		"HTTP redirect": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", redirect)
			w.WriteHeader(http.StatusFound)
		},
		"script": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<script>setTimeout(() => { location.href = "` + redirect + `" }, 300)</script>`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(serve)
			defer server.Close()
			code, err := browse(t.Context(), server.URL, "s1", chromedp.Headless, chromedp.NoSandbox)
			if err != nil || code != "a+b/c=" {
				t.Errorf("got %q, %v", code, err)
			}
		})
	}
}

func TestBrowserGivesUpWhenItsWindowCloses(t *testing.T) {
	if _, err := exec.LookPath("chromium"); err != nil {
		t.Skip("needs Chromium")
	}
	loaded := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		select {
		case loaded <- struct{}{}:
		default:
		}
	}))
	defer server.Close()
	profile, err := os.MkdirTemp("", "browser-test")
	if err != nil {
		t.Fatal(err)
	}
	// Chrome can still be writing here for a moment after it stops.
	t.Cleanup(func() { _ = os.RemoveAll(profile) })
	// Close the tab from outside the page, as a person would.
	go func() {
		<-loaded
		time.Sleep(time.Second)
		closeTabs(t, profile)
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	_, err = browse(ctx, server.URL, "s1", chromedp.Headless, chromedp.NoSandbox,
		chromedp.UserDataDir(profile), chromedp.Flag("remote-debugging-port", "0"), remote.WebSocket)
	if err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("got %v, want the window to count as closed", err)
	}
}

func closeTabs(t *testing.T, profile string) {
	active, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		t.Error(err)

		return
	}
	port, _, _ := strings.Cut(string(active), "\n")
	list, err := http.Get("http://127.0.0.1:" + port + "/json/list")
	if err != nil {
		t.Error(err)

		return
	}
	defer list.Body.Close()
	var tabs []struct{ ID, Type string }
	if err := json.NewDecoder(list.Body).Decode(&tabs); err != nil {
		t.Error(err)
	}
	for _, tab := range tabs {
		if tab.Type == "page" {
			t.Log("closing a tab")
			if response, err := http.Get("http://127.0.0.1:" + port + "/json/close/" + tab.ID); err == nil {
				response.Body.Close()
			}
		}
	}
}
