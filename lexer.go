package main

import (
	"regexp"

	"github.com/arnodel/grammar"
)

type Token = grammar.SimpleToken

// Patterns for tokens in "cmd" mode which could also be the start of a literal.
const (
	assignPtn    = `[a-zA-Z_][a-zA-Z0-9_-]*=`
	redirectPtn  = `\d?>>|\d?>&?|<`
	openbracePtn = `{\s*`
	litstrPtn    = `'[^']*'`
	kwPtn        = `(?:if|then|elif|else|fi|while|do|done|function)\b`
)

var (
	notLitPtn = regexp.MustCompile(`^(?:` + assignPtn + `|` + redirectPtn + `|` + openbracePtn + `|` + litstrPtn + `|` + kwPtn + `)`)
	litPtn    = regexp.MustCompile(`^(?:[^\\"\s();&\$|}]|\\.)+`)
)

// scanLit returns the length of the literal at the start of s.  The tokeniser
// picks the longest match, so without the check for other tokens "a=1" or
// ">file" would be literals rather than an assignment or a redirect.
func scanLit(s string) int {
	if notLitPtn.MatchString(s) {
		return 0
	}
	return len(litPtn.FindString(s))
}

var tokeniseCommand = grammar.SimpleTokeniser([]grammar.TokenDef{
	//
	// Command
	//
	{
		Mode: "cmd",
		Name: "spc",
		Ptn:  `[ \t]+`,
	},
	{
		Mode: "cmd",
		Ptn:  `\\\n[ \t]*`,
	},
	{
		Mode: "cmd",
		Name: "logical",
		Ptn:  `(?:&&|\|\|)\s*`,
	},
	{
		Mode: "cmd",
		Ptn:  `\n\s*`,
		Name: "nl",
	},
	{
		Mode: "cmd",
		Ptn:  `[;&]\s*`,
		Name: "term",
	},

	{
		Mode: "cmd",
		Name: "envvar",
		Ptn:  `\$[a-zA-Z_][a-zA-Z0-9_-]*`,
	},
	{
		Mode: "cmd",
		Name: "specialvar",
		Ptn:  `\$(?:[0-9]+|[?#@$])`,
	},
	{
		Mode: "cmd",
		Name: "assign",
		Ptn:  assignPtn,
	},
	{
		Mode:     "cmd",
		Name:     "dollarbkt",
		Ptn:      `\$\(\s*`,
		PushMode: "cmd",
	},
	{
		Mode:     "cmd",
		Name:     "dollarbrace",
		Ptn:      `\$\{`,
		PushMode: "param",
	},
	{
		Mode: "cmd",
		Name: "pipe",
		Ptn:  `\|\s*`,
	},
	{
		Mode:     "cmd",
		Name:     "openbkt",
		Ptn:      `\(\s*`,
		PushMode: "cmd",
	},
	{
		Mode:    "cmd",
		Name:    "closebkt",
		Ptn:     `\)`,
		PopMode: true,
	},
	{
		Mode: "cmd",
		Name: "redirect",
		Ptn:  redirectPtn,
	},
	{
		Mode: "cmd",
		Name: "openbrace",
		Ptn:  openbracePtn,
	},
	{
		Mode: "cmd",
		Name: "closebrace",
		Ptn:  `\}`,
	},
	{
		Mode:     "cmd",
		Name:     "startquote",
		Ptn:      `"`,
		PushMode: "str",
	},
	{
		Mode: "cmd",
		Name: "litstr",
		Ptn:  litstrPtn,
	},
	{
		Mode: "cmd",
		Name: "kw",
		Ptn:  kwPtn,
	},
	{
		Mode: "cmd",
		Name: "lit",
		Scan: scanLit,
	},
	//
	// String
	//
	{
		Mode:    "str",
		Name:    "endquote",
		Ptn:     `"`,
		PopMode: true,
	},
	{
		Mode: "str",
		Name: "envvar",
		Ptn:  `\$[a-zA-Z_][a-zA-Z0-9_-]*`,
	},
	{
		Mode: "str",
		Name: "specialvar",
		Ptn:  `\$(?:[0-9]+|[?#@$])`,
	},
	{
		Mode:     "str",
		Name:     "dollarbkt",
		Ptn:      `\$\(\s*`,
		PushMode: "cmd",
	},
	{
		Mode:     "str",
		Name:     "dollarbrace",
		Ptn:      `\$\{`,
		PushMode: "param",
	},
	{
		Mode: "str",
		Name: "lit",
		Ptn:  `(?:[^\\$"]|\\.)+`,
	},
	//
	// Parameter
	//
	{
		Mode:    "param",
		Name:    "closebrace",
		Ptn:     `}`,
		PopMode: true,
	},
	{
		Mode: "param",
		Name: "name",
		Ptn:  `[a-zA-Z_][a-zA-Z0-9_-]*`,
	},
	{
		Mode: "param",
		Name: "argnum",
		Ptn:  `[0-9]+`,
	},
	{
		Mode: "param",
		Name: "special",
		Ptn:  `[?#@$]`,
	},
})
