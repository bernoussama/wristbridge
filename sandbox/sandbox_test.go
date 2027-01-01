package sandbox

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == Argument {
		if err := Child(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}

		return
	}
	os.Exit(m.Run())
}

func call(name string, args json.RawMessage) (any, error) {
	if name == "broken" {
		return nil, errors.New("no such day")
	}

	return map[string]any{"name": name, "args": args}, nil
}

func TestRun(t *testing.T) {
	for name, test := range map[string]struct{ code, want, fails string }{
		"calls functions":    {code: `async () => { const r = await huawei.sleep({ days: 2 }); return [r.name, r.args.days] };`, want: `["sleep",2]`},
		"trailing comment":   {code: "async () => 1 // done", want: `1`},
		"function error":     {code: `async () => huawei.broken()`, fails: "broken: no such day"},
		"error is catchable": {code: `async () => { try { await huawei.broken() } catch (e) { return e.message } }`, want: `"broken: no such day"`},
		"syntax error":       {code: `async () => {`, fails: "SyntaxError"},
		"not a function":     {code: `42`, fails: "must be one async arrow function"},
		"returns nothing":    {code: `async () => {}`, fails: "returned nothing"},
		"never settles":      {code: `() => new Promise(() => {})`, fails: "never finished"},
		"endless loop":       {code: `async () => { while (true) {} }`, fails: "ran longer"},
		"endless regex":      {code: `async () => /^(a+)+$/.test('a'.repeat(40) + '!')`, fails: "ran longer"},
		"endless microtasks": {code: `async () => { while (true) await 0 }`, fails: "ran longer"},
		"memory bomb":        {code: `async () => { const a = []; while (true) a.push(new Array(1e5).fill(1.5)) }`, fails: "64 MB"},
		"deep recursion":     {code: `async () => { const f = () => f() + 1; return f() }`, fails: "stack"},
		"module import":      {code: `async () => { await import('/etc/hostname') }`, fails: "hostname"},
		"output too big":     {code: `async () => 'x'.repeat(50000)`, fails: "limit is 40000"},
		"too many calls":     {code: `async () => { while (true) await huawei.sleep({}) }`, fails: "limit is 1000"},
		"no way out":         {code: `async () => ['process', 'require', 'fetch', 'std', 'os', '__call'].filter(k => k in globalThis)`, want: `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := Run(t.Context(), test.code, []string{"sleep", "broken"}, call)
			if test.fails != "" {
				if err == nil || !strings.Contains(err.Error(), test.fails) {
					t.Fatalf("got %q, %v; want an error with %q", got, err, test.fails)
				}
			} else if err != nil || got != test.want {
				t.Fatalf("got %q, %v; want %q", got, err, test.want)
			}
		})
	}
}
