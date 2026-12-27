package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// UnescapeLiteral removes the backslashes that escape a character.  In a double
// quoted string only some characters can be escaped, a backslash before any
// other is kept.
func UnescapeLiteral(s string, inString bool) string {
	ptn := literalEscapeSeqs
	if inString {
		ptn = stringEscapeSeqs
	}
	return ptn.ReplaceAllStringFunc(s, func(e string) string {
		if e[1] == '\n' {
			return ""
		}
		return e[1:]
	})
}

var stringEscapeSeqs = regexp.MustCompile("\\\\[$`\"\\\\\n]")

var literalEscapeSeqs = regexp.MustCompile(`\\.`)

//
// The following is lifted and slightly adapted from the go package exec
// (lp_unix.go).  I can't reuse it as is because of the use of os.Getenv("PATH")
// in the original code.
//

func findExecutable(file string) error {
	d, err := os.Stat(file)
	if err != nil {
		return err
	}
	if m := d.Mode(); !m.IsDir() && m&0111 != 0 {
		return nil
	}
	return fs.ErrPermission
}

// LookPath searches for an executable named file in the
// directories named by the path.
// If file contains a slash, it is tried directly and path is not consulted.
// The result may be an absolute path or a path relative to the current directory.
func LookPath(path, wd, file string) (string, error) {
	if strings.HasPrefix(file, "/") {
		err := findExecutable(file)
		if err == nil {
			return file, nil
		}
		return "", &exec.Error{Name: file, Err: err}
	}
	if strings.Contains(file, "/") {
		path := filepath.Join(wd, file)
		err := findExecutable(path)
		if err == nil {
			return path, nil
		}
		return "", &exec.Error{Name: file, Err: err}
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			// Unix shell semantics: path element "" means "."
			dir = wd
		}
		path := filepath.Join(dir, file)
		if err := findExecutable(path); err == nil {
			return path, nil
		}
	}
	return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
}

//
// End of lifting
//

var ErrNotADirectory = errors.New("file is not a directory")

func findDirectory(file string) error {
	d, err := os.Stat(file)
	if err != nil {
		return err
	}
	if m := d.Mode(); m.IsDir() {
		return nil
	}
	return ErrNotADirectory
}

func LookDir(wd, file string) (string, error) {
	path := file
	if !strings.HasPrefix(file, "/") {
		path = filepath.Join(wd, file)
	}
	if err := findDirectory(path); err != nil {
		return "", err
	}
	return path, nil
}

// withoutPath returns the cause of an error about a file, so that it can be
// reported with the path that the user gave.
func withoutPath(err error) error {
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		err = execErr.Err
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return err
}

// dirFS gives access to files by their path relative to a directory.  Unlike
// os.DirFS it accepts any path, including absolute ones and those with "..".
type dirFS string

var _ fs.StatFS = dirFS("")

func (d dirFS) resolve(path string) string {
	if path == "" || strings.HasPrefix(path, "/") {
		return path
	}
	return string(d) + "/" + path
}

func (d dirFS) Open(name string) (fs.File, error) {
	return os.Open(d.resolve(name))
}

func (d dirFS) Stat(name string) (fs.FileInfo, error) {
	return os.Stat(d.resolve(name))
}
