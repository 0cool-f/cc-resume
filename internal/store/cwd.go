package store

import "strings"

// EncodeProjectDir maps a working directory to its projects/ directory name by
// replacing every character outside [A-Za-z0-9] with '-'.
func EncodeProjectDir(cwd string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, cwd)
}

// resolveCwd picks the session's working directory: the first recorded cwd
// whose encoding equals projectDir, else the first recorded cwd, else the
// decoded directory name.
func resolveCwd(cwds []string, projectDir string) string {
	for _, c := range cwds {
		if EncodeProjectDir(c) == projectDir {
			return c
		}
	}
	if len(cwds) > 0 {
		return cwds[0]
	}
	if strings.HasPrefix(projectDir, "-") {
		return DecodeProjectDir(projectDir)
	}
	return ""
}
