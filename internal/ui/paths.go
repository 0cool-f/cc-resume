package ui

import (
	"os"
	"strings"
)

// isWinPath reports whether p is written as a Windows path: a drive letter
// followed by a colon, or a UNC prefix. Such paths use backslashes, accept
// slashes too, and compare without regard to letter case.
func isWinPath(p string) bool {
	if len(p) >= 2 && p[1] == ':' && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') {
		return true
	}
	return strings.HasPrefix(p, `\\`)
}

// pathSep is the separator that p is written with.
func pathSep(p string) string {
	if isWinPath(p) {
		return `\`
	}
	return "/"
}

// dirRest returns what follows the directory dir in p ("" when p is dir
// itself, the part after the separator when p lies below it) and whether p is
// dir or below it. Windows paths ignore letter case and accept either
// separator after the directory.
func dirRest(p, dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	if !isWinPath(dir) {
		switch {
		case p == dir:
			return "", true
		case strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/"):
			return p[len(strings.TrimSuffix(dir, "/"))+1:], true
		}
		return "", false
	}
	dir = strings.TrimRight(strings.ReplaceAll(dir, "/", `\`), `\`)
	p = strings.ReplaceAll(p, "/", `\`)
	if len(p) < len(dir) || !strings.EqualFold(p[:len(dir)], dir) {
		return "", false
	}
	rest := p[len(dir):]
	switch {
	case rest == "":
		return "", true
	case rest[0] == '\\' || rest[0] == '/':
		return rest[1:], true
	}
	return "", false
}

// TildePath replaces the home directory prefix with ~.
func TildePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return tildePath(p, home)
}

func tildePath(p, home string) string {
	if home == "" || strings.TrimRight(home, `\/`) == "" {
		return p
	}
	rest, ok := dirRest(p, home)
	switch {
	case !ok:
		return p
	case rest == "":
		return "~"
	}
	return "~" + pathSep(home) + rest
}
