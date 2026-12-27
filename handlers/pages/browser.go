package pages

import (
	"context"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"go.laravel.com/config"
)

var opened sync.Once

// openBrowser shows the setup on the computer that runs the server, so there is
// no link to find. It does nothing on a server, in a container or with BROWSER=none.
func openBrowser(ctx context.Context, link string) {
	u, err := url.Parse(link)
	if err != nil || !isLocal(u.Hostname()) || config.From(ctx).App.Env == "testing" || os.Getenv("BROWSER") == "none" {
		return
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return
	}
	command := []string{"xdg-open", link}
	switch runtime.GOOS {
	case "darwin":
		command = []string{"open", link}
	case "windows":
		command = []string{"rundll32", "url.dll,FileProtocolHandler", link}
	default:
		// Without a desktop, xdg-open may start a browser inside the terminal.
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return
		}
	}
	opened.Do(func() {
		go func() {
			// The server may not be listening yet.
			for range 50 {
				if connection, err := net.DialTimeout("tcp", u.Host, time.Second); err == nil {
					_ = connection.Close()
					// The link is logged too, so a failure here needs no message.
					_ = exec.Command(command[0], command[1:]...).Run()

					return
				}
				time.Sleep(100 * time.Millisecond)
			}
		}()
	})
}
