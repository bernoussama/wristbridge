package huawei

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// SignInWithBrowser opens Huawei's sign-in page in a Chrome window with a
// throwaway profile and returns the code it ends on. The password is only ever
// typed into Huawei's own page.
func SignInWithBrowser(ctx context.Context) (string, error) {
	state := NewState()

	return browse(ctx, AuthorizeURL(state), state)
}

func browse(ctx context.Context, address, state string, options ...chromedp.ExecAllocatorOption) (string, error) {
	options = append([]chromedp.ExecAllocatorOption{
		chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck,
	}, options...)
	ctx, stop := chromedp.NewExecAllocator(ctx, options...)
	ctx, cancel := chromedp.NewContext(ctx)
	defer func() {
		cancel()
		stop()
		// The profile holds the Huawei session, so don't exit before it is deleted.
		chromedp.FromContext(ctx).Allocator.Wait()
	}()

	redirects := make(chan string, 1)
	closed := make(chan struct{}, 1)
	// No program handles hms://, and Chrome reports the attempt in different ways
	// depending on how the page made it.
	found := func(text string) {
		start := strings.Index(text, RedirectURI)
		if start < 0 {
			return
		}
		redirect, _, _ := strings.Cut(text[start:], "'")
		select {
		case redirects <- redirect:
		default:
		}
	}
	listen := func(event any) {
		switch event := event.(type) {
		case *log.EventEntryAdded:
			found(event.Entry.Text)
		case *page.EventFrameRequestedNavigation:
			if strings.HasPrefix(event.URL, RedirectURI) {
				found(event.URL)
			}
		case *network.EventRequestWillBeSent:
			if strings.HasPrefix(event.Request.URL, RedirectURI) {
				found(event.Request.URL)
			}
		}
	}
	var tabID target.ID
	gone := func(event any) {
		if destroyed, ok := event.(*target.EventTargetDestroyed); ok && destroyed.TargetID == tabID {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}

	// The first call starts the browser.
	err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		tabID = tab.TargetID
		if err := errors.Join(chromedp.Listen(ctx, listen), chromedp.ListenBrowser(ctx, gone)); err != nil {
			return err
		}
		if _, err := cdp.Call(ctx, tab, log.Enable, cdp.Empty{}); err != nil {
			return err
		}
		if _, err := cdp.Call(ctx, tab, network.Enable, network.EnableParams{}); err != nil {
			return err
		}
		// A page that ends outside the web counts as a failed navigation.
		_, err := cdp.Call(ctx, tab, page.Navigate, page.NavigateParams{URL: address})

		return err
	}))
	if err != nil {
		return "", fmt.Errorf("can't open a browser; this needs Chrome or Chromium on this computer: %w", err)
	}

	select {
	case redirect := <-redirects:
		return codeFrom(redirect, state)
	case <-closed:
		return "", errors.New("the browser window was closed before the sign-in finished")
	case <-ctx.Done():
		return "", errors.New("the sign-in didn't finish in time")
	}
}

// codeFrom reads hms://redirect_url?code=...&state=...
func codeFrom(redirect, state string) (string, error) {
	_, query, _ := strings.Cut(redirect, "?")
	query, _, _ = strings.Cut(query, "#")
	// A plus in a code is a plus, not a space.
	values, err := url.ParseQuery(strings.ReplaceAll(query, "+", "%2B"))
	if err != nil {
		return "", errors.New("Huawei's answer can't be read")
	}
	if values.Get("state") != state {
		return "", errors.New("Huawei's answer belongs to another sign-in")
	}
	if values.Get("code") == "" {
		return "", errors.New("the sign-in was refused")
	}

	return values.Get("code"), nil
}
