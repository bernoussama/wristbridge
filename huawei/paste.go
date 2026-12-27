package huawei

import (
	"errors"
	"net/url"
	"regexp"
)

var pastedCode = regexp.MustCompile(`[?&]code=([^&#'"\s]+)`)

// CodeFrom finds the sign-in code in what someone pasted: the address the
// sign-in ended on, or the line Chrome logs about the hms:// address.
func CodeFrom(pasted string) (string, error) {
	found := pastedCode.FindStringSubmatch(pasted)
	if found == nil {
		return "", errors.New("there is no sign-in code in that. Paste the whole address the sign-in ended on")
	}
	// A plus in a code is a plus, not a space.
	return url.PathUnescape(found[1])
}
