package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This file runs the script tests in testdata/*.txt.  Each file is a list of
// cases, which look like this:
//
//	=== name of the test (posix, broken #3)
//	echo hello $1
//	nosuchcommand
//	--- args world
//	--- stdout
//	hello world
//	--- stderr ~not found
//	--- exit 127
//
// The sections after the script are all optional:
//   - args: arguments for the script
//   - stdout: expected output (default: none).  Trailing newlines are ignored.
//   - stderr: regular expression that stderr must match (default: no output)
//   - exit: expected exit code (default: 0)
//
// There can be marks in brackets after the name:
//   - posix: any POSIX shell should give the same result.  With the -posix flag
//     the test is also run with sh.
//   - broken #N: the test is known to fail because of issue N.  It is reported
//     as an error if it passes, so that the mark is removed.

var posix = flag.Bool("posix", false, "also run the tests marked posix with sh")

// When this is set in the environment, the test binary behaves as meshell.
const runShellEnv = "MESHELL_TEST_RUN_SHELL"

const scriptTimeout = 10 * time.Second

func TestMain(m *testing.M) {
	if os.Getenv(runShellEnv) != "" {
		os.Unsetenv(runShellEnv)
		os.Exit(run())
	}
	os.Exit(m.Run())
}

type scriptTest struct {
	name   string
	line   int
	posix  bool
	broken string // issue, e.g. "#3"
	script string
	args   []string
	stdout string
	stderr *regexp.Regexp
	exit   int
}

type scriptResult struct {
	stdout, stderr string
	exit           int
}

func TestScripts(t *testing.T) {
	files, err := filepath.Glob("testdata/*.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no test files")
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		tests, err := parseScriptTests(string(content))
		if err != nil {
			t.Fatalf("%s:%s", file, err)
		}
		t.Run(strings.TrimSuffix(filepath.Base(file), ".txt"), func(t *testing.T) {
			for _, test := range tests {
				t.Run(test.name, func(t *testing.T) {
					t.Parallel()
					runScriptTest(t, file, test)
				})
			}
		})
	}
}

func runScriptTest(t *testing.T, file string, test scriptTest) {
	if *posix && test.posix {
		res, err := runScript(t, "sh", test)
		if err == nil {
			err = test.check(res, false)
		}
		if err != nil {
			t.Errorf("%s:%d: with sh: %s", file, test.line, err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	res, err := runScript(t, self, test)
	if err == nil {
		err = test.check(res, true)
	}
	switch {
	case test.broken == "" && err != nil:
		t.Errorf("%s:%d: %s", file, test.line, err)
	case test.broken != "" && err == nil:
		t.Errorf("%s:%d: passes, remove the \"broken %s\" mark", file, test.line, test.broken)
	case test.broken != "" && !t.Failed():
		t.Skipf("broken %s: %s", test.broken, err)
	}
}

// runScript runs the test in a new empty directory.
func runScript(t *testing.T, shell string, test scriptTest) (scriptResult, error) {
	script := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(script, []byte(test.script), 0666); err != nil {
		t.Fatal(err)
	}
	return runShell(t, shell, "", append([]string{script}, test.args...)...)
}

func runShell(t *testing.T, shell, stdin string, args ...string) (scriptResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), scriptTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), runShellEnv+"=1", "LC_ALL=C")
	if os.Getenv("GORACE") == "" {
		// With -race a process sleeps for 1s by default when it exits.
		cmd.Env = append(cmd.Env, "GORACE=atexit_sleep_ms=100")
	}
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second // in case a child process keeps the output open
	err := cmd.Run()
	res := scriptResult{
		stdout: stdout.String(),
		stderr: stderr.String(),
		exit:   cmd.ProcessState.ExitCode(),
	}
	if ctx.Err() != nil {
		return res, fmt.Errorf("timed out, stdout: %q, stderr: %q", res.stdout, res.stderr)
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return res, err
	}
	return res, nil
}

// check returns an error describing how the result differs from what is
// expected.  Shells word their errors differently, so unless matchStderr is true
// it only checks if there is something in stderr.
func (test *scriptTest) check(res scriptResult, matchStderr bool) error {
	var errs []error
	if got, want := trimNewlines(res.stdout), trimNewlines(test.stdout); got != want {
		errs = append(errs, fmt.Errorf("stdout is %q, expected %q", got, want))
	}
	switch {
	case test.stderr == nil:
		if res.stderr != "" {
			errs = append(errs, fmt.Errorf("unexpected stderr: %q", res.stderr))
		}
	case res.stderr == "", matchStderr && !test.stderr.MatchString(trimNewlines(res.stderr)):
		errs = append(errs, fmt.Errorf("stderr is %q, expected a match for %q", res.stderr, test.stderr))
	}
	if res.exit != test.exit {
		errs = append(errs, fmt.Errorf("exit code is %d, expected %d", res.exit, test.exit))
	}
	return errors.Join(errs...)
}

func trimNewlines(s string) string {
	return strings.TrimRight(s, "\n")
}

var (
	testNamePtn = regexp.MustCompile(`^(.*?)(?:\s+\(([^()]*)\))?$`)
	brokenPtn   = regexp.MustCompile(`^broken (#\d+)$`)
)

func parseScriptTests(content string) ([]scriptTest, error) {
	var (
		tests   []scriptTest
		section *string // Where to add lines, nil if they are not allowed
		names   = map[string]bool{}
	)
	for i, line := range strings.Split(content, "\n") {
		fail := func(format string, args ...any) ([]scriptTest, error) {
			return nil, fmt.Errorf("%d: %s", i+1, fmt.Sprintf(format, args...))
		}
		if title, ok := strings.CutPrefix(line, "=== "); ok {
			m := testNamePtn.FindStringSubmatch(title)
			test := scriptTest{name: m[1], line: i + 1}
			if m[2] != "" {
				for _, mark := range strings.Split(m[2], ",") {
					mark = strings.TrimSpace(mark)
					if b := brokenPtn.FindStringSubmatch(mark); b != nil {
						test.broken = b[1]
					} else if mark == "posix" {
						test.posix = true
					} else {
						return fail("unknown mark %q", mark)
					}
				}
			}
			if names[test.name] {
				return fail("duplicate test name %q", test.name)
			}
			names[test.name] = true
			tests = append(tests, test)
			section = &tests[len(tests)-1].script
			continue
		}
		if header, ok := strings.CutPrefix(line, "--- "); ok {
			if len(tests) == 0 {
				return fail("section outside a test")
			}
			test := &tests[len(tests)-1]
			section = nil
			kind, value, _ := strings.Cut(header, " ")
			switch kind {
			case "args":
				test.args = strings.Fields(value)
			case "stdout":
				section = &test.stdout
			case "stderr":
				ptn, ok := strings.CutPrefix(value, "~")
				if !ok {
					return fail("stderr must be followed by ~ and a regular expression")
				}
				re, err := regexp.Compile(ptn)
				if err != nil {
					return fail("%s", err)
				}
				test.stderr = re
			case "exit":
				code, err := strconv.Atoi(value)
				if err != nil {
					return fail("invalid exit code %q", value)
				}
				test.exit = code
			default:
				return fail("unknown section %q", kind)
			}
			continue
		}
		if section != nil {
			*section += line + "\n"
		} else if line != "" {
			return fail("unexpected text: %q", line)
		}
	}
	return tests, nil
}

func TestScriptFromStdin(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	res, err := runShell(t, self, "echo hello\necho $#\n")
	if err != nil {
		t.Fatal(err)
	}
	test := scriptTest{stdout: "hello\n0"}
	if err := test.check(res, true); err != nil {
		t.Error(err)
	}
}

func TestParseScriptTestsErrors(t *testing.T) {
	for _, content := range []string{
		"text before the first test",
		"--- stdout",
		"=== a (unknown)",
		"=== a\n=== a",
		"=== a\n--- unknown",
		"=== a\n--- exit x",
		"=== a\n--- exit 1\ntext",
		"=== a\n--- stderr text",
		"=== a\n--- stderr ~(",
	} {
		if _, err := parseScriptTests(content); err == nil {
			t.Errorf("no error for %q", content)
		}
	}
}
