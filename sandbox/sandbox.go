// Package sandbox runs untrusted JavaScript in a separate process that has no
// environment, and whose only way out is the functions the caller passes in.
package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"modernc.org/quickjs"
)

const (
	// Argument makes the program run Child instead of the application.
	Argument = "sandbox"

	scriptTimeout  = 2 * time.Second
	processTimeout = 5 * time.Second
	memoryLimit    = 64 << 20
	maxCalls       = 1000
	MaxOutput      = 40_000
)

// Call answers a function call from a script. args holds the call's options object.
type Call func(name string, args json.RawMessage) (any, error)

type start struct {
	Code      string   `json:"code"`
	Functions []string `json:"functions"`
}

type message struct {
	Call  string          `json:"call,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
	Error string          `json:"error,omitempty"`
}

var slots = make(chan struct{}, 4)

// Run executes code, an async arrow function, and returns its result as JSON.
func Run(ctx context.Context, code string, functions []string, call Call) (string, error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	ctx, cancel := context.WithTimeout(ctx, processTimeout)
	defer cancel()
	program, err := os.Executable()
	if err != nil {
		return "", err
	}
	child := exec.CommandContext(ctx, program, Argument)
	child.Env = []string{}
	child.Dir = "/"
	var stderr bytes.Buffer
	child.Stderr = &stderr
	stdin, err := child.StdinPipe()
	if err != nil {
		return "", err
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := child.Start(); err != nil {
		return "", err
	}
	defer func() {
		cancel()
		_ = child.Wait()
	}()

	in, out := json.NewEncoder(stdin), json.NewDecoder(stdout)
	if err := in.Encode(start{code, functions}); err != nil {
		return "", err
	}
	calls := 0
	for {
		var next message
		if err := out.Decode(&next); err != nil {
			if ctx.Err() != nil {
				return "", errors.New("the script took too long")
			}

			return "", fmt.Errorf("the script crashed the sandbox: %w %.300s", err, stderr.String())
		}
		if next.Call == "" {
			return finish(next)
		}
		calls++
		if calls > maxCalls {
			return "", fmt.Errorf("the script called huawei functions %d times and the limit is %d; ask for more in each call, such as a wider range of days", calls, maxCalls)
		}
		if err := in.Encode(answer(call, next)); err != nil {
			return "", err
		}
	}
}

func answer(call Call, request message) message {
	value, err := call(request.Call, request.Value)
	if err != nil {
		return message{Error: err.Error()}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return message{Error: err.Error()}
	}

	return message{Value: encoded}
}

func finish(result message) (string, error) {
	if result.Error != "" {
		return "", errors.New(result.Error)
	}
	if len(result.Value) > MaxOutput {
		return "", fmt.Errorf("the result is %d characters and the limit is %d; aggregate, filter, or round it in the script", len(result.Value), MaxOutput)
	}

	return string(result.Value), nil
}

const prelude = `(names => {
	const call = globalThis.__call
	delete globalThis.__call
	const huawei = {}
	for (const name of names) {
		huawei[name] = async (options = {}) => {
			const answer = JSON.parse(call(name, JSON.stringify(options)))
			if (answer.error) throw new Error(name + ': ' + answer.error)
			return answer.value
		}
	}
	Object.defineProperty(globalThis, 'huawei', { value: new Proxy(Object.freeze(huawei), {
		get(target, name) {
			// Awaiting an object reads "then".
			if (name in target || typeof name !== 'string' || name === 'then') return target[name]
			throw new Error('there is no huawei.' + name + '; use one of ' + names.join(', '))
		},
	}) })
})(%s)`

const shape = "code must be one async arrow function in plain JavaScript, such as async () => { return 1 }"

const wrapper = `globalThis.__out = { error: 'the script never finished; a promise it awaits never settles' };
(async () => {
	const script = (%s
	)
	if (typeof script !== 'function') throw new Error(%q)
	return script()
})().then(
	value => { globalThis.__out = value === undefined ? { error: 'the script returned nothing; return a value' } : { value } },
	error => { globalThis.__out = { error: String(error) } },
); 0`

// unfence removes the Markdown code fence that models often put around code.
func unfence(code string) string {
	code = strings.TrimSpace(code)
	if rest, fenced := strings.CutPrefix(code, "```"); fenced {
		_, code, _ = strings.Cut(rest, "\n")
		code = strings.TrimSuffix(strings.TrimSpace(code), "```")
	}

	return strings.TrimRight(strings.TrimSpace(code), "; \n\t")
}

// Child is the sandboxed process. It reads one script from in and writes its calls and result to out.
func Child(in io.Reader, out io.Writer) error {
	decoder, encoder := json.NewDecoder(in), json.NewEncoder(out)
	var script start
	if err := decoder.Decode(&script); err != nil {
		return err
	}
	result, err := evaluate(script, func(name, args string) string {
		if err := encoder.Encode(message{Call: name, Value: json.RawMessage(args)}); err != nil {
			return `{"error":"the sandbox lost its connection"}`
		}
		var reply json.RawMessage
		if err := decoder.Decode(&reply); err != nil {
			return `{"error":"the sandbox lost its connection"}`
		}

		return string(reply)
	})
	if err != nil {
		result = message{Error: err.Error()}
	}
	result.Error = explain(result.Error)

	return encoder.Encode(result)
}

func evaluate(script start, call func(name, args string) string) (message, error) {
	vm, err := quickjs.NewVM()
	if err != nil {
		return message{}, err
	}
	defer vm.Close()
	vm.SetMemoryLimit(memoryLimit)
	if err := vm.SetEvalTimeout(scriptTimeout); err != nil {
		return message{}, err
	}
	if err := vm.RegisterFunc("__call", call, false); err != nil {
		return message{}, err
	}

	names, err := json.Marshal(script.Functions)
	if err != nil {
		return message{}, err
	}
	for _, source := range []string{fmt.Sprintf(prelude, names), fmt.Sprintf(wrapper, unfence(script.Code), shape)} {
		if _, err := vm.Eval(source, quickjs.EvalGlobal); err != nil {
			return message{}, err
		}
	}
	if _, err := vm.ExecutePendingJobs(); err != nil {
		return message{}, err
	}
	encoded, err := vm.Eval("JSON.stringify(globalThis.__out)", quickjs.EvalGlobal)
	if err != nil {
		return message{}, err
	}
	var result message
	if err := json.Unmarshal([]byte(fmt.Sprint(encoded)), &result); err != nil {
		return message{}, errors.New("the script's result can't be written as JSON")
	}

	return result, nil
}

// explain rewrites the engine's limit errors so an agent knows what to change.
func explain(failure string) string {
	switch {
	case strings.Contains(failure, "interrupted"), strings.Contains(failure, "aborted draining"):
		return fmt.Sprintf("the script ran longer than %s", scriptTimeout)
	case strings.HasPrefix(failure, "SyntaxError"):
		return failure + "; " + shape
	case strings.Contains(failure, "out of memory"):
		return "the script used more than 64 MB; ask for fewer days or keep less in memory"
	}

	return failure
}
