package core

import (
	"regexp"
	"strings"
)

var tocContextRe = regexp.MustCompile(`from TOC entry \d+; \d+ \d+ (.+?) (\S+) (\S+) (\S+)$`)

// missingRoleRe matches the one pg_restore message that says the target cannot
// resolve a role the dump names, in the shapes it prints them.
var missingRoleRe = regexp.MustCompile(`(?i)role "([^"]+)" does not exist`)

// MissingRoles lists the roles pg_restore said the target does not have. It is
// the only place the target's missing roles are named, so the report can say it
// in its own words instead of making the reader parse stderr.
func MissingRoles(errs []RestoreError) []string {
	var out []string
	for _, e := range errs {
		for _, m := range missingRoleRe.FindAllStringSubmatch(e.Message, -1) {
			out = appendUnique(out, m[1])
		}
	}
	return out
}

// ParseRestoreStderr turns the restore process's stderr into structured errors.
// pg_restore keeps going after an error, so the stderr stream, not the exit
// status alone, is what says whether the restore was complete.
func ParseRestoreStderr(data []byte, ignores []*regexp.Regexp) (errs []RestoreError, warnings int) {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	current := ""
	lastErr := -1
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := tocContextRe.FindStringSubmatch(line); m != nil {
			current = strings.TrimSpace(m[1] + " " + m[2] + " " + m[3])
			continue
		}
		// pg_restore prints the statement it could not run on the line after the
		// error. A pg_restore from PostgreSQL 10 on prints no "from TOC entry"
		// line at all, so without this the object field was empty on every error
		// any supported pg_restore produces.
		if strings.HasPrefix(line, "Command was:") {
			if lastErr >= 0 && errs[lastErr].Object == "" {
				cmd := strings.TrimSpace(strings.TrimPrefix(line, "Command was:"))
				if len(cmd) > maxObjectLen {
					cmd = cmd[:maxObjectLen] + "..."
				}
				errs[lastErr].Object = cmd
			}
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "warning:"):
			warnings++
			continue
		case strings.Contains(lower, "error:") || strings.HasPrefix(line, "ERROR:"):
		default:
			continue
		}

		code := "pg_restore.error"
		if strings.HasPrefix(line, "psql:") || strings.HasPrefix(line, "psql:/") {
			code = "psql.error"
		}
		e := RestoreError{
			LineNo:  i + 1,
			Code:    code,
			Object:  current,
			Message: errorMessage(line),
			Raw:     line,
		}
		for _, re := range ignores {
			if re.MatchString(line) {
				e.Ignored = true
				e.IgnoredBy = re.String()
				break
			}
		}
		errs = append(errs, e)
		lastErr = len(errs) - 1
	}
	return errs, warnings
}

// maxObjectLen keeps one long statement from filling a report line.
const maxObjectLen = 300

func errorMessage(line string) string {
	if i := strings.LastIndex(line, "ERROR:"); i >= 0 {
		return strings.TrimSpace(line[i+len("ERROR:"):])
	}
	if i := strings.Index(strings.ToLower(line), "error:"); i >= 0 {
		return strings.TrimSpace(line[i+len("error:"):])
	}
	return strings.TrimSpace(line)
}
