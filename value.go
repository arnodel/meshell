package main

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
)

type ValueDef interface {
	Values(*Shell, StdStreams) ([]string, error)
	Value(*Shell, StdStreams) (string, error)
}

type LiteralValueDef struct {
	Val    string
	Expand bool
}

var _ ValueDef = LiteralValueDef{}

func (d LiteralValueDef) Values(sh *Shell, std StdStreams) ([]string, error) {
	if d.Expand {
		if exp := sh.Glob(d.Val); exp != nil {
			return exp, nil
		}
	}
	return []string{d.Val}, nil
}

func (d LiteralValueDef) Value(sh *Shell, std StdStreams) (string, error) {
	return d.Val, nil
}

func ParamValueDef(param string) (ValueDef, error) {
	if len(param) == 0 {
		return nil, errors.New("invalid empty param")
	}
	switch p0 := param[0]; {
	case p0 >= '0' && p0 <= '9':
		argnum, err := strconv.ParseInt(param, 10, 64)
		if err != nil {
			return nil, err
		}
		return ArgValueDef{Number: int(argnum)}, nil
	case strings.IndexByte("?#@$", p0) != -1:
		return SpecialVarValueDef{Name: p0}, nil
	default:
		return VarValueDef{Name: param}, nil
	}
}

type VarValueDef struct {
	Name string
}

func (d VarValueDef) Values(sh *Shell, std StdStreams) ([]string, error) {
	return []string{sh.GetVar(d.Name)}, nil
}

func (d VarValueDef) Value(sh *Shell, std StdStreams) (string, error) {
	return sh.GetVar(d.Name), nil
}

type ArgValueDef struct {
	Number int
}

func (d ArgValueDef) Values(sh *Shell, std StdStreams) ([]string, error) {
	return []string{sh.GetArg(d.Number)}, nil
}

func (d ArgValueDef) Value(sh *Shell, std StdStreams) (string, error) {
	return sh.GetArg(d.Number), nil
}

type SpecialVarValueDef struct {
	Name byte
}

func (d SpecialVarValueDef) Values(sh *Shell, std StdStreams) ([]string, error) {
	switch d.Name {
	case '?':
		return []string{strconv.Itoa(sh.LastExitCode())}, nil
	case '#':
		return []string{strconv.Itoa(sh.ArgCount())}, nil
	case '@':
		return sh.GetArgs(), nil
	case '$':
		return []string{strconv.Itoa(os.Getpid())}, nil
	default:
		panic("bug!")
	}
}

func (d SpecialVarValueDef) Value(sh *Shell, std StdStreams) (string, error) {
	switch d.Name {
	case '?':
		return strconv.Itoa(sh.LastExitCode()), nil
	case '#':
		return strconv.Itoa(sh.ArgCount()), nil
	case '@':
		return strings.Join(sh.GetArgs(), " "), nil
	case '$':
		return strconv.Itoa(os.Getpid()), nil
	default:
		panic("bug!")
	}
}

type CommandValueDef struct {
	Cmd Command
}

func (d CommandValueDef) Values(sh *Shell, std StdStreams) ([]string, error) {
	v, err := d.Value(sh, std)
	if err != nil {
		return nil, err
	}
	return []string{v}, nil
}

// The command runs in a subshell.  It doesn't matter if it fails, but its exit code
// is recorded in the shell.
func (d CommandValueDef) Value(sh *Shell, std StdStreams) (string, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer r.Close()
	std.Out = w
	job := startSubshell(d.Cmd, sh, std)
	resCh := make(chan JobOutcome)
	go func() {
		res := job.Wait()
		w.Close()
		resCh <- res
	}()
	output, err := io.ReadAll(r)
	sh.substitutionExitCode = (<-resCh).ExitCode
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(output), "\n"), nil
}

type CompositeValueDef struct {
	Parts []ValueDef
}

func (d CompositeValueDef) Values(sh *Shell, std StdStreams) ([]string, error) {
	v, err := d.Value(sh, std)
	if err != nil {
		return nil, err
	}
	return []string{v}, nil
}

func (d CompositeValueDef) Value(sh *Shell, std StdStreams) (string, error) {
	var b strings.Builder
	for _, part := range d.Parts {
		s, err := part.Value(sh, std)
		if err != nil {
			return "", err
		}
		b.WriteString(s)
	}
	return b.String(), nil
}
