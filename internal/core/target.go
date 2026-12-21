package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// RestoreOutcome is what running the restore itself produced.
type RestoreOutcome struct {
	ExitCode int
	Stderr   []byte
	Duration time.Duration
	Command  []string
	TimedOut bool
}

// Engine is one place a restore can land: a throwaway Docker container, or an
// existing server given by DSN. Everything above this interface is the same
// drill, whichever it is.
// ErrCreateDatabase marks a target that answered and refused to create the
// scratch database. A wrapper can reword the message without the drill losing
// the difference between a refusal and a timeout.
var ErrCreateDatabase = errors.New("could not create the scratch database")

type Engine interface {
	Kind() string
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Query(ctx context.Context, sql string) (string, error)
	Restore(ctx context.Context, dumpRef, format string, pgRestoreArgs []string) (RestoreOutcome, error)
	SQLStream(ctx context.Context, dumpRef, format string) (io.ReadCloser, error)
	CopyOut(ctx context.Context, table string) (io.ReadCloser, error)
	ServerVersion(ctx context.Context) (string, error)
	ListTOC(ctx context.Context, dumpRef, format string) (string, error)
	Info() *TargetInfo
}

// --- helpers ------------------------------------------------------------

type capWriter struct {
	buf []byte
	max int
}

func (c *capWriter) Write(p []byte) (int, error) {
	if room := c.max - len(c.buf); room > 0 {
		if len(p) <= room {
			c.buf = append(c.buf, p...)
		} else {
			c.buf = append(c.buf, p[:room]...)
		}
	}
	return len(p), nil
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func runCaptured(ctx context.Context, argv []string, env []string, stdout, stderr io.Writer) (int, error) {
	if len(argv) == 0 {
		return -1, fmt.Errorf("empty command")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), env...)
	if stdout != nil {
		cmd.Stdout = stdout
	}
	if stderr != nil {
		cmd.Stderr = stderr
	}
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), nil
	}
	return -1, err
}

// --- Docker engine ------------------------------------------------------

type DockerEngine struct {
	Image       string
	RunID       string
	Keep        bool
	DumpPath    string
	DumpFormat  string
	Database    string
	info        TargetInfo
	containerID string
	password    string
	pgVersion   string
	dockerVer   string
}

func NewDockerEngine(image, runID, dumpPath, format string, keep bool) *DockerEngine {
	return &DockerEngine{
		Image:      image,
		RunID:      runID,
		Keep:       keep,
		DumpPath:   dumpPath,
		DumpFormat: format,
		Database:   "sparekeydb",
		password:   randomToken(16),
	}
}

func (d *DockerEngine) Kind() string { return "docker" }

func (d *DockerEngine) containerName() string {
	return "sparekeydb-" + d.RunID
}

func (d *DockerEngine) Start(ctx context.Context) error {
	var out bytes.Buffer
	code, err := runCaptured(ctx, []string{"docker", "version", "--format", "{{.Server.Version}}"}, nil, &out, &out)
	if err != nil || code != 0 {
		return fmt.Errorf("docker daemon is not reachable: %s", firstLine(out.String(), err))
	}
	d.dockerVer = strings.TrimSpace(out.String())

	if o, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", d.Image).Output(); err == nil {
		d.info.ImageID = strings.TrimSpace(string(o))
	}

	name := d.containerName()
	_ = exec.CommandContext(ctx, "docker", "rm", "-f", name).Run()

	// Mount the dump read only, so every format works and nothing is copied.
	abs, err := filepath.Abs(d.DumpPath)
	if err != nil {
		return err
	}
	mountDir := filepath.Dir(abs)

	argv := []string{
		"docker", "run", "-d",
		"--name", name,
		"--label", "sparekeydb.run=" + d.RunID,
		// No network at all. The drill talks to the container only through
		// docker exec and the read-only dump mount, so the restored data cannot
		// leave the machine even by accident, and the image cannot phone home.
		"--network", "none",
		"-e", "POSTGRES_PASSWORD=" + d.password,
		"-e", "POSTGRES_DB=postgres",
		"-v", mountDir + ":/dump:ro",
		d.Image,
	}
	var runOut, runErr bytes.Buffer
	code, err = runCaptured(ctx, argv, nil, &runOut, &runErr)
	if err != nil || code != 0 {
		// docker prints the container id on stdout and the reason on stderr. The
		// id alone says nothing about what went wrong, and the container it
		// names can exist even though this call failed: remove it by label here,
		// because nothing downstream has a name to remove it by.
		d.containerID = strings.TrimSpace(runOut.String())
		d.removeByLabel(ctx)
		detail := lastLines(strings.TrimSpace(runErr.String()), 5)
		if detail == "" {
			detail = lastLines(strings.TrimSpace(runOut.String()), 5)
		}
		if detail == "" && err != nil {
			detail = err.Error()
		}
		return fmt.Errorf("could not start container from %s (docker run exited %d): %s", d.Image, code, detail)
	}
	d.containerID = strings.TrimSpace(runOut.String())
	d.info = TargetInfo{
		Engine:        "docker",
		Image:         d.Image,
		ImageID:       d.info.ImageID,
		ContainerName: name,
		ContainerID:   d.containerID,
		Host:          "127.0.0.1",
		Database:      d.Database,
	}

	start := time.Now()
	deadline := time.Now().Add(90 * time.Second)
	if err := d.waitReady(ctx, name, deadline); err != nil {
		return err
	}
	d.info.StartupMS = time.Since(start).Milliseconds()

	if _, err := d.queryDB(ctx, "postgres", `CREATE DATABASE "`+d.Database+`"`); err != nil {
		return fmt.Errorf("%w: %v", ErrCreateDatabase, err)
	}
	return nil
}

// waitReady decides that the container's database is the real one, not the
// temporary server initdb runs.
//
// pg_isready is not enough: the official postgres image answers it from a
// temporary server that listens only on the unix socket, and that server is
// shut down before the real one starts. A drill that took that answer for
// readiness then ran CREATE DATABASE against a server that was going away,
// which is why the same suite started every case in one run and none in the
// next. Readiness here comes from the entrypoint's own announcement that init
// finished, then from a query that still answers a moment later.
func (d *DockerEngine) waitReady(ctx context.Context, name string, deadline time.Time) error {
	const initDone = "PostgreSQL init process complete"

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logs, _ := exec.CommandContext(ctx, "docker", "logs", name).CombinedOutput()
		text := string(logs)
		if strings.Contains(text, initDone) {
			break
		}
		var st bytes.Buffer
		ins := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.State.Running}}", name)
		ins.Stdout = &st
		if err := ins.Run(); err == nil && strings.TrimSpace(st.String()) == "false" {
			return fmt.Errorf("container exited before the server was ready: %s", lastLines(text, 20))
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the database server did not finish starting within 90s: %s", lastLines(text, 20))
		}
		time.Sleep(200 * time.Millisecond)
	}

	// The announcement and a server that accepts work are two different events:
	// require a query now and again after a pause, so a server that is still
	// shutting down or restarting cannot pass for ready.
	if err := d.waitQuery(ctx, deadline); err != nil {
		return err
	}
	time.Sleep(750 * time.Millisecond)
	return d.waitQuery(ctx, deadline)
}

func (d *DockerEngine) waitQuery(ctx context.Context, deadline time.Time) error {
	var last error
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := d.queryDB(ctx, "postgres", "SELECT 1"); err == nil {
			return nil
		} else {
			last = err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the database server did not answer a query: %v", last)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (d *DockerEngine) Stop(ctx context.Context) error {
	if d.Keep {
		d.info.Kept = true
		return nil
	}
	c, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if d.info.ContainerName != "" {
		var out bytes.Buffer
		runCaptured(c, []string{"docker", "rm", "-f", d.info.ContainerName}, nil, &out, &out)
	}
	// Then by label, so a container this run created but never recorded (docker
	// run failed after the container existed) is removed too. The label is set
	// on the run command line, so it is there whether or not Start got a name.
	d.removeByLabel(c)
	return nil
}

// removeByLabel removes every container carrying this run's label. Cleanup must
// not depend on state the engine holds in memory: the one container most likely
// to be left behind is the one from a start that failed before it was recorded.
func (d *DockerEngine) removeByLabel(ctx context.Context) {
	if d.RunID == "" {
		return
	}
	out, err := exec.CommandContext(ctx, "docker", "ps", "-aq", "--filter", "label=sparekeydb.run="+d.RunID).Output()
	if err != nil {
		return
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return
	}
	argv := append([]string{"docker", "rm", "-f"}, ids...)
	var buf bytes.Buffer
	runCaptured(ctx, argv, nil, &buf, &buf)
}

func (d *DockerEngine) execArgs(args ...string) []string {
	return append([]string{"docker", "exec", d.info.ContainerName}, args...)
}

func (d *DockerEngine) Query(ctx context.Context, sql string) (string, error) {
	return d.queryDB(ctx, d.Database, sql)
}

func (d *DockerEngine) queryDB(ctx context.Context, db, sql string) (string, error) {
	argv := d.execArgs("psql", "-U", "postgres", "-d", db, "-X", "-q", "-tA", "-v", "ON_ERROR_STOP=1", "-c", sql)
	var out, errb bytes.Buffer
	code, err := runCaptured(ctx, argv, nil, &out, &errb)
	if err != nil {
		return "", err
	}
	if code != 0 {
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return "", fmt.Errorf("psql failed: %s", msg)
		}
		if cerr := ctx.Err(); cerr != nil {
			return "", cerr
		}
		return "", fmt.Errorf("psql exited with status %d and printed nothing", code)
	}
	return strings.TrimSpace(out.String()), nil
}

func (d *DockerEngine) dumpRef() string {
	abs, _ := filepath.Abs(d.DumpPath)
	return "/dump/" + filepath.Base(abs)
}

func (d *DockerEngine) Restore(ctx context.Context, _ string, format string, pgRestoreArgs []string) (RestoreOutcome, error) {
	var argv []string
	if format == "plain" {
		argv = d.execArgs("psql", "-U", "postgres", "-d", d.Database, "-X", "-q", "-v", "ON_ERROR_STOP=0", "-f", d.dumpRef())
	} else {
		base := []string{"pg_restore", "-U", "postgres", "-d", d.Database}
		base = append(base, pgRestoreArgs...)
		base = append(base, d.dumpRef())
		argv = d.execArgs(base...)
	}
	start := time.Now()
	errb := &capWriter{max: 4 << 20}
	code, err := runCaptured(ctx, argv, nil, io.Discard, errb)
	dur := time.Since(start)
	out := RestoreOutcome{ExitCode: code, Stderr: errb.buf, Duration: dur, Command: redactArgv(argv)}
	if ctx.Err() == context.DeadlineExceeded {
		out.TimedOut = true
	}
	if err != nil {
		return out, err
	}
	return out, nil
}

func (d *DockerEngine) SQLStream(ctx context.Context, _ string, format string) (io.ReadCloser, error) {
	if format == "plain" {
		return os.Open(d.DumpPath)
	}
	return startPipe(ctx, d.execArgs("pg_restore", "-f", "-", d.dumpRef()), nil)
}

func (d *DockerEngine) CopyOut(ctx context.Context, table string) (io.ReadCloser, error) {
	return startPipe(ctx, d.execArgs("psql", "-U", "postgres", "-d", d.Database, "-X", "-q", "-tA",
		"-c", "SET TIME ZONE '"+copyTimezone+"'",
		"-c", "COPY "+table+" TO STDOUT"), nil)
}

func (d *DockerEngine) ServerVersion(ctx context.Context) (string, error) {
	v, err := d.Query(ctx, "SHOW server_version")
	if err != nil {
		return "", err
	}
	d.pgVersion = strings.TrimSpace(v)
	return d.pgVersion, nil
}

func (d *DockerEngine) ListTOC(ctx context.Context, _ string, format string) (string, error) {
	if format == "plain" {
		return "", nil
	}
	argv := d.execArgs("pg_restore", "-l", d.dumpRef())
	var out, errb bytes.Buffer
	code, err := runCaptured(ctx, argv, nil, &out, &errb)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("%s", strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func (d *DockerEngine) Info() *TargetInfo {
	d.info.ServerVersion = d.pgVersion
	return &d.info
}

// --- Local engine -------------------------------------------------------

// LocalEngine restores into a scratch database on an existing server. It exists
// so the same drill can run in CI or on a machine without Docker.
type LocalEngine struct {
	AdminDSN   string
	DumpPath   string
	DumpFormat string
	Database   string
	info       TargetInfo
	password   string
}

func NewLocalEngine(dsn, dumpPath, format string) (*LocalEngine, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, fmt.Errorf("bad dsn: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return nil, fmt.Errorf("dsn must start with postgres:// or postgresql://")
	}
	pass, _ := u.User.Password()
	return &LocalEngine{
		AdminDSN:   dsn,
		DumpPath:   dumpPath,
		DumpFormat: format,
		Database:   "sparekeydb_" + randomToken(4),
		password:   pass,
	}, nil
}

func (l *LocalEngine) Kind() string { return "local" }

func (l *LocalEngine) dsnFor(db string) string {
	u, err := url.Parse(l.AdminDSN)
	if err != nil {
		return l.AdminDSN
	}
	u.Path = "/" + db
	return u.String()
}

func (l *LocalEngine) Start(ctx context.Context) error {
	start := time.Now()
	if _, err := l.queryDSN(ctx, l.AdminDSN, "SELECT 1"); err != nil {
		return fmt.Errorf("cannot connect to %s: %w", redactDSN(l.AdminDSN), err)
	}
	if _, err := l.queryDSN(ctx, l.AdminDSN, `CREATE DATABASE "`+l.Database+`"`); err != nil {
		return fmt.Errorf("%w: %v", ErrCreateDatabase, err)
	}
	u, _ := url.Parse(l.AdminDSN)
	host := u.Hostname()
	port := u.Port()
	l.info = TargetInfo{
		Engine:   "local",
		Host:     host,
		Database: l.Database,
	}
	if port != "" {
		fmt.Sscanf(port, "%d", &l.info.Port)
	}
	l.info.StartupMS = time.Since(start).Milliseconds()
	return nil
}

func (l *LocalEngine) Stop(ctx context.Context) error {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if l.Database == "" {
		return nil
	}
	// A cancelled drill can leave its own sessions open for a moment, and DROP
	// DATABASE refuses while any session is connected. Disconnect them, then
	// retry: cleanup that gives up on the first busy moment leaves a database
	// behind on the user's server.
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		_, _ = l.queryDSN(c, l.AdminDSN, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '`+l.Database+`' AND pid <> pg_backend_pid()`)
		if _, err := l.queryDSN(c, l.AdminDSN, `DROP DATABASE IF EXISTS "`+l.Database+`"`); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-c.Done():
			return lastErr
		case <-time.After(300 * time.Millisecond):
		}
	}
	return lastErr
}

func (l *LocalEngine) env() []string {
	if l.password == "" {
		return nil
	}
	return []string{"PGPASSWORD=" + l.password}
}

func (l *LocalEngine) queryDSN(ctx context.Context, dsn, sql string) (string, error) {
	argv := []string{"psql", dsn, "-X", "-q", "-tA", "-v", "ON_ERROR_STOP=1", "-c", sql}
	var out, errb bytes.Buffer
	code, err := runCaptured(ctx, argv, l.env(), &out, &errb)
	if err != nil {
		return "", err
	}
	if code != 0 {
		// Never hand back an empty message: a killed client prints nothing, and
		// "cannot connect to ...: " with nothing after it tells the reader
		// nothing at all.
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return "", fmt.Errorf("%s", msg)
		}
		if cerr := ctx.Err(); cerr != nil {
			return "", cerr
		}
		return "", fmt.Errorf("psql exited with status %d and printed nothing", code)
	}
	return strings.TrimSpace(out.String()), nil
}

func (l *LocalEngine) Query(ctx context.Context, sql string) (string, error) {
	return l.queryDSN(ctx, l.dsnFor(l.Database), sql)
}

func (l *LocalEngine) Restore(ctx context.Context, _ string, format string, pgRestoreArgs []string) (RestoreOutcome, error) {
	var argv []string
	if format == "plain" {
		argv = []string{"psql", l.dsnFor(l.Database), "-X", "-q", "-v", "ON_ERROR_STOP=0", "-f", l.DumpPath}
	} else {
		argv = []string{"pg_restore", "-d", l.dsnFor(l.Database)}
		argv = append(argv, pgRestoreArgs...)
		argv = append(argv, l.DumpPath)
	}
	start := time.Now()
	errb := &capWriter{max: 4 << 20}
	code, err := runCaptured(ctx, argv, l.env(), io.Discard, errb)
	dur := time.Since(start)
	out := RestoreOutcome{ExitCode: code, Stderr: errb.buf, Duration: dur, Command: redactArgv(argv)}
	if ctx.Err() == context.DeadlineExceeded {
		out.TimedOut = true
	}
	if err != nil {
		return out, err
	}
	return out, nil
}

func (l *LocalEngine) SQLStream(ctx context.Context, _ string, format string) (io.ReadCloser, error) {
	if format == "plain" {
		return os.Open(l.DumpPath)
	}
	return startPipe(ctx, []string{"pg_restore", "-f", "-", l.DumpPath}, l.env())
}

func (l *LocalEngine) CopyOut(ctx context.Context, table string) (io.ReadCloser, error) {
	return psqlCopyOut(ctx, l.dsnFor(l.Database), l.env(), table)
}

func (l *LocalEngine) ServerVersion(ctx context.Context) (string, error) {
	v, err := l.Query(ctx, "SHOW server_version")
	if err != nil {
		return "", err
	}
	l.info.ServerVersion = strings.TrimSpace(v)
	return l.info.ServerVersion, nil
}

func (l *LocalEngine) ListTOC(ctx context.Context, _ string, format string) (string, error) {
	if format == "plain" {
		return "", nil
	}
	argv := []string{"pg_restore", "-l", l.DumpPath}
	var out, errb bytes.Buffer
	code, err := runCaptured(ctx, argv, l.env(), &out, &errb)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("%s", strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func (l *LocalEngine) Info() *TargetInfo { return &l.info }

// --- small utilities ----------------------------------------------------

// startPipe runs a client process and hands back its stdout. Closing the
// returned reader waits for the process and reports its failure.
func startPipe(ctx context.Context, argv []string, env []string) (io.ReadCloser, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), env...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &pipeCloser{rc: stdout, cmd: cmd, stderr: &errb}, nil
}

type pipeCloser struct {
	rc     io.ReadCloser
	cmd    *exec.Cmd
	stderr *bytes.Buffer
}

func (p *pipeCloser) Read(b []byte) (int, error) { return p.rc.Read(b) }

func (p *pipeCloser) Close() error {
	err := p.rc.Close()
	werr := p.cmd.Wait()
	if werr != nil {
		msg := strings.TrimSpace(p.stderr.String())
		if msg != "" {
			return fmt.Errorf("%v: %s", werr, msg)
		}
		return werr
	}
	return err
}

func firstLine(s string, err error) string {
	s = strings.TrimSpace(s)
	if s == "" && err != nil {
		return err.Error()
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func redactArgv(argv []string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = redactDSN(a)
	}
	return out
}

// redactDSN removes the password from a connection string, in both of the
// forms libpq accepts. A string that cannot be parsed still has to be redacted:
// a password with a stray @ or : in it is exactly the kind that breaks a parser,
// and writing it into a manifest or a report would leak it.
func redactDSN(s string) string {
	if strings.Contains(s, "://") {
		return redactURI(s)
	}
	return redactKeywordDSN(s)
}

// redactURI masks the password in a connection URI, in the userinfo and in a
// password query parameter. It does not use net/url: a password with an @, a /
// or a stray % in it makes url.Parse fail or misread where the password ends.
// libpq reads the userinfo up to the last @ before the path, so this does the
// same.
func redactURI(s string) string {
	i := strings.Index(s, "://")
	if i < 0 {
		return s
	}
	head, rest := s[:i+3], s[i+3:]

	// Split the query off first: a password= there is a parameter, not part of
	// the host.
	query := ""
	if q := strings.IndexByte(rest, '?'); q >= 0 {
		rest, query = rest[:q], rest[q:]
	}

	if at := strings.LastIndex(rest, "@"); at >= 0 {
		userinfo := rest[:at]
		if colon := strings.IndexByte(userinfo, ':'); colon >= 0 {
			rest = userinfo[:colon+1] + "****" + rest[at:]
		}
	}

	if query != "" {
		query = redactQuery(query)
	}
	return head + rest + query
}

// redactQuery masks every password= parameter in a query string and leaves the
// rest of it alone.
func redactQuery(q string) string {
	parts := strings.Split(q, "&")
	for i, part := range parts {
		lead := ""
		if strings.HasPrefix(part, "?") {
			lead, part = "?", part[1:]
		}
		key, _, found := strings.Cut(part, "=")
		if found && strings.EqualFold(key, "password") {
			parts[i] = lead + key + "=****"
		} else {
			parts[i] = lead + part
		}
	}
	return strings.Join(parts, "&")
}

// redactKeywordDSN masks the password in a libpq keyword/value string. It reads
// the string as libpq does, one keyword=value at a time, so a key that merely
// starts with the word (password_ro) is left alone, and a value that mentions a
// password inside quotes (options='-c password=x') is a value, not a keyword.
func redactKeywordDSN(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		// Whitespace between pairs, copied as it is.
		start := i
		for i < len(s) && isDSNSpace(s[i]) {
			i++
		}
		b.WriteString(s[start:i])
		if i >= len(s) {
			break
		}
		// Keyword.
		keyStart := i
		for i < len(s) && s[i] != '=' && !isDSNSpace(s[i]) {
			i++
		}
		key := s[keyStart:i]
		b.WriteString(key)
		// libpq allows space on either side of the '=', and a password written
		// that way is still a password: host=db password = s3cret.
		gap := i
		for i < len(s) && isDSNSpace(s[i]) {
			i++
		}
		if i >= len(s) || s[i] != '=' {
			// Not a keyword/value pair; copy the rest as it is.
			b.WriteString(s[gap:])
			break
		}
		b.WriteString(s[gap : i+1]) // the spaces and the '='
		i++
		gap = i
		for i < len(s) && isDSNSpace(s[i]) {
			i++
		}
		b.WriteString(s[gap:i])
		masked := strings.EqualFold(key, "password")
		if i < len(s) && s[i] == '\'' {
			// A quoted literal: one value, however it is spaced inside.
			end := i + 1
			for end < len(s) {
				if s[end] == '\\' {
					end += 2
					continue
				}
				if s[end] == '\'' {
					end++
					break
				}
				end++
			}
			if masked {
				// Mask the whole literal, quotes included.
				b.WriteString("****")
			} else {
				b.WriteString(s[i:end])
			}
			i = end
			continue
		}
		valStart := i
		for i < len(s) && !isDSNSpace(s[i]) {
			i++
		}
		if masked {
			b.WriteString("****")
		} else {
			b.WriteString(s[valStart:i])
		}
	}
	return b.String()
}

func isDSNSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
