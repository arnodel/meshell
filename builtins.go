package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

// A builtinFunc returns the exit code of the builtin.  If there is an error, it is
// reported and the exit code is 1.
type builtinFunc func(sh *Shell, args []string) (int, error)

var errArgCount = errors.New("wrong number of arguments")

var builtins map[string]builtinFunc

func init() {
	builtins = map[string]builtinFunc{
		"cd":     builtinCd,
		"exit":   builtinExit,
		"return": builtinReturn,
		"shift":  builtinShift,
	}
}

func builtinCd(sh *Shell, args []string) (int, error) {
	var (
		dir string
		err error
	)
	switch len(args) {
	case 0:
		dir, err = os.UserHomeDir()
		if err != nil {
			return 0, err
		}
	case 1:
		dir = args[0]
	default:
		return 0, errArgCount
	}
	if err := sh.SetCwd(dir); err != nil {
		return 0, fmt.Errorf("%s: %w", dir, withoutPath(err))
	}
	return 0, nil
}

func builtinExit(sh *Shell, args []string) (int, error) {
	code, err := exitCodeArg(sh, args)
	if err != nil {
		return 0, err
	}
	sh.Exit(code)
	return sh.ExitCode(), nil
}

func builtinReturn(sh *Shell, args []string) (int, error) {
	code, err := exitCodeArg(sh, args)
	if err != nil {
		return 0, err
	}
	return code, sh.Return(code)
}

// exitCodeArg returns the exit code given as an argument to a builtin, which
// defaults to that of the last command.
func exitCodeArg(sh *Shell, args []string) (int, error) {
	switch len(args) {
	case 0:
		return sh.LastExitCode(), nil
	case 1:
		code, err := strconv.Atoi(args[0])
		if err != nil {
			return 0, fmt.Errorf("invalid number: %s", args[0])
		}
		return code, nil
	default:
		return 0, errArgCount
	}
}

func builtinShift(sh *Shell, args []string) (int, error) {
	shift := 1
	switch len(args) {
	case 0:
	case 1:
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid number: %s", args[0])
		}
		shift = n
	default:
		return 0, errArgCount
	}
	if sh.ArgCount() < shift {
		return 0, errors.New("shift count must be at most $#")
	}
	sh.ShiftArgs(shift)
	return 0, nil
}
