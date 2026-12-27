package huawei

import "testing"

func TestCodeFromWhatSomeonePasted(t *testing.T) {
	for name, pasted := range map[string]string{
		"the address":    "hms://redirect_url?code=a+b%2Fc%3D&state=s1",
		"a console line": "Failed to launch 'hms://redirect_url?code=a+b%2Fc%3D' because the scheme does not have a registered handler.",
		"a web page":     " https://id.example/blank?state=s1&code=a+b%2Fc%3D#x\n",
	} {
		if code, err := CodeFrom(pasted); err != nil || code != "a+b/c=" {
			t.Errorf("%s: got %q, %v", name, code, err)
		}
	}
	if _, err := CodeFrom("https://id.example/?errorcode=5"); err == nil {
		t.Error("an address without a code was accepted")
	}
}
