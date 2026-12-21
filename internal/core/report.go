package core

import "sort"

// Report is the whole drill result. Field order here is the order they appear
// in the JSON and the order the HTML page presents them in.

const SchemaVersion = "1.2"

const (
	// ResultPass means the restore worked and a manifest proved the dump was
	// complete. ResultPassUnverified means the restore worked and everything
	// the dump contained landed, but nothing proves the dump held everything
	// the source had.
	ResultPass           = "pass"
	ResultPassUnverified = "pass_unverified"
	ResultFail           = "fail"
	ResultError          = "error"

	SevFail  = "fail"
	SevError = "error"
	SevWarn  = "warn"

	StatusPass = "pass"
	StatusFail = "fail"
	StatusWarn = "warn"
	StatusSkip = "skip"

	RestoreClean         = "clean"
	RestoreErrorsIgnored = "errors_ignored"
	RestoreFailed        = "failed"
	RestoreTimeout       = "timeout"
	RestoreNotRun        = "not_run"

	CompletenessVerified   = "verified"
	CompletenessUnverified = "unverified"
	// CompletenessFailed is a comparison that ran and contradicted the manifest.
	// It used to be reported as "unverified", the same word as a comparison that
	// could not be made, so the console said "completeness failed" while the JSON
	// said "unverified" about the same run.
	CompletenessFailed = "failed"

	// The schema has one word for "not verified", and two opposite stories sit
	// under it: a comparison ran and contradicted the manifest, or a comparison
	// never ran. A sentence built from the enum alone tells one of them wrong,
	// so callers ask for the outcome instead.
	CompletenessOutcomeMatched    = "matched"
	CompletenessOutcomeMismatch   = "mismatch"
	CompletenessOutcomeNotRun     = "not_run"
	CompletenessOutcomeNoManifest = "no_manifest"
)

type Report struct {
	SchemaVersion string        `json:"schema_version"`
	Run           RunInfo       `json:"run"`
	Environment   Environment   `json:"environment"`
	Manifest      *ManifestInfo `json:"manifest,omitempty"`
	// ManifestPath is what the run was asked to compare against, recorded even
	// when the file never loaded. Without it a run that aborted before loading
	// cannot tell "you gave me no manifest" from "I never got to read yours".
	ManifestPath string       `json:"manifest_path,omitempty"`
	Dump         DumpSection  `json:"dump"`
	Target       TargetInfo   `json:"target"`
	Restore      Restore      `json:"restore"`
	Verification Verification `json:"verification"`
	Timing       Timing       `json:"timing"`
	Artifacts    Artifacts    `json:"artifacts"`
	Notes        []string     `json:"notes"`
}

type RunInfo struct {
	ID           string `json:"id"`
	StartedAt    string `json:"started_at"`
	FinishedAt   string `json:"finished_at"`
	DurationMS   int64  `json:"duration_ms"`
	Result       string `json:"result"`
	ExitCode     int    `json:"exit_code"`
	Completeness string `json:"completeness"`
	// CompletenessOutcome is the same enum read as a story: matched, mismatch,
	// not_run or no_manifest. The console sentence and the page's subline are
	// built from it, so a reader of the JSON can see which story "unverified"
	// means for this run without re-deriving it from the checks.
	CompletenessOutcome string   `json:"completeness_outcome"`
	FailureReasons      []Reason `json:"failure_reasons"`
}

// CompletenessOutcome says which of those stories this report tells.
func (r *Report) CompletenessOutcome() string {
	// One source: the enum in the report. The console, the page and the JSON all
	// read this, so they cannot disagree about the same run.
	switch r.Run.Completeness {
	case CompletenessVerified:
		return CompletenessOutcomeMatched
	case CompletenessFailed:
		return CompletenessOutcomeMismatch
	}
	if r.Manifest == nil && r.ManifestPath == "" {
		return CompletenessOutcomeNoManifest
	}
	return CompletenessOutcomeNotRun
}

// syncOutcome copies the computed outcome into the report. Every writer calls
// it before rendering, so the JSON and the page it is embedded in cannot
// disagree about the same run.
func (r *Report) syncOutcome() {
	r.Run.CompletenessOutcome = r.CompletenessOutcome()
}

type Reason struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Detail   string `json:"detail"`
	Check    string `json:"check,omitempty"`
	Object   string `json:"object,omitempty"`
}

// ManifestInfo describes the manifest a run compared against, without copying
// its whole contents into every report.
type ManifestInfo struct {
	Path          string `json:"path"`
	CapturedAt    string `json:"captured_at"`
	SourceVersion string `json:"source_version"`
	Database      string `json:"database"`
	Tables        int    `json:"tables"`
	RowsTotal     int64  `json:"rows_total"`
	HasDigests    bool   `json:"has_digests"`
	// DigestSkipped counts the tables the manifest could not hash, so the page
	// can say how many when a run steps down for that reason.
	DigestSkipped int `json:"digest_skipped,omitempty"`
}

type Environment struct {
	ToolVersion   string `json:"tool_version"`
	GoVersion     string `json:"go_version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	CPUs          int    `json:"cpus"`
	MemoryBytes   int64  `json:"memory_bytes"`
	DockerVersion string `json:"docker_version,omitempty"`
	PGClientVer   string `json:"pg_client_version,omitempty"`
	PGRestorePath string `json:"pg_restore_path,omitempty"`
}

type DumpSection struct {
	Path                 string `json:"path"`
	SizeBytes            int64  `json:"size_bytes"`
	SHA256               string `json:"sha256"`
	Format               string `json:"format"`
	Compression          string `json:"compression"`
	DumpedFromVersion    string `json:"dumped_from_version,omitempty"`
	DumpedByVersion      string `json:"dumped_by_version,omitempty"`
	DumpedFromVersionNum int    `json:"dumped_from_version_num,omitempty"`
	DumpDate             string `json:"dump_date,omitempty"`
	Encoding             string `json:"encoding,omitempty"`
	ArchiveVersion       string `json:"archive_version,omitempty"`
	// TOC is nil when the archive listing was never read. A zero would be a
	// measurement the run never took.
	TOC            *TOC     `json:"toc"`
	ExpectedSource string   `json:"expected_source"`
	Expected       Expected `json:"expected"`
}

type TOC struct {
	EntriesTotal int      `json:"entries_total"`
	Tables       int      `json:"tables"`
	Sequences    int      `json:"sequences"`
	Extensions   []string `json:"extensions"`
	Schemas      []string `json:"schemas"`
	LargeObjects int      `json:"large_objects"`
	Functions    int      `json:"functions"`
	Indexes      int      `json:"indexes"`
}

type Expected struct {
	Tables      int              `json:"tables"`
	RowsByTable map[string]int64 `json:"rows_by_table"`
	RowsTotal   int64            `json:"rows_total"`
}

type TargetInfo struct {
	Engine           string `json:"engine"`
	Image            string `json:"image,omitempty"`
	ImageID          string `json:"image_id,omitempty"`
	ContainerName    string `json:"container_name,omitempty"`
	ContainerID      string `json:"container_id,omitempty"`
	Host             string `json:"host"`
	Port             int    `json:"port,omitempty"`
	Database         string `json:"database"`
	ServerVersion    string `json:"server_version"`
	ServerVersionNum int    `json:"server_version_num,omitempty"`
	StartupMS        int64  `json:"startup_ms"`
	Kept             bool   `json:"kept"`
}

type Restore struct {
	StartedAt     string         `json:"started_at"`
	DurationMS    int64          `json:"duration_ms"`
	Command       []string       `json:"command"`
	ExitCode      int            `json:"exit_code"`
	Status        string         `json:"status"`
	Jobs          int            `json:"jobs"`
	StderrBytes   int            `json:"stderr_bytes"`
	ErrorsTotal   int            `json:"errors_total"`
	ErrorsIgnored int            `json:"errors_ignored"`
	WarningsTotal int            `json:"warnings_total"`
	Errors        []RestoreError `json:"errors"`
}

type RestoreError struct {
	LineNo    int    `json:"line_no"`
	Code      string `json:"code"`
	Object    string `json:"object,omitempty"`
	Message   string `json:"message"`
	Raw       string `json:"raw"`
	Ignored   bool   `json:"ignored"`
	IgnoredBy string `json:"ignored_by,omitempty"`
}

type Verification struct {
	StartedAt  string  `json:"started_at"`
	DurationMS int64   `json:"duration_ms"`
	Summary    Summary `json:"summary"`
	Checks     []Check `json:"checks"`
}

type Summary struct {
	Pass  int `json:"pass"`
	Warn  int `json:"warn"`
	Fail  int `json:"fail"`
	Skip  int `json:"skip"`
	Total int `json:"total"`
}

type Check struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Expected   any    `json:"expected"`
	Actual     any    `json:"actual"`
	Unit       string `json:"unit,omitempty"`
	Detail     string `json:"detail"`
	Items      []any  `json:"items"`
	DurationMS int64  `json:"duration_ms"`
	// FailedToRun marks a check that could not run at all, as opposed to one
	// skipped by configuration. The verdict cannot rest on either.
	FailedToRun bool `json:"failed_to_run,omitempty"`
}

// Timing holds the three numbers a reader compares. Target startup lives on
// target.startup_ms: one fact, one field.
// Timing breaks the run into the phases it actually spends time in. The total
// is the wall clock of the whole run, so the phases have to add up to it: a
// number that belongs to no row is a number the reader cannot account for.
type Timing struct {
	PreflightMS int64  `json:"preflight_ms"`
	StartupMS   int64  `json:"startup_ms"`
	RestoreMS   int64  `json:"restore_ms"`
	VerifyMS    int64  `json:"verify_ms"`
	CleanupMS   int64  `json:"cleanup_ms"`
	OverheadMS  int64  `json:"overhead_ms"`
	TotalMS     int64  `json:"total_ms"`
	Note        string `json:"note"`
}

type Artifacts struct {
	JSON string `json:"json"`
	HTML string `json:"html"`
}

// Item shapes for check items[].

type RowCountItem struct {
	Table    string `json:"table"`
	Expected int64  `json:"expected"`
	Actual   int64  `json:"actual"`
	Delta    int64  `json:"delta"`
	Status   string `json:"status"`
}

type SequenceItem struct {
	Sequence          string `json:"sequence"`
	Table             string `json:"table,omitempty"`
	ExpectedLastValue int64  `json:"expected_last_value"`
	ActualLastValue   int64  `json:"actual_last_value"`
	TableMax          *int64 `json:"table_max,omitempty"`
	Status            string `json:"status"`
}

type ExtensionItem struct {
	Extension string `json:"extension"`
	Status    string `json:"status"`
}

type TableItem struct {
	Table  string `json:"table"`
	Status string `json:"status"`
}

type ChecksumItem struct {
	Table     string `json:"table"`
	Algorithm string `json:"algorithm"`
	Expected  string `json:"expected"`
	Actual    string `json:"actual"`
	Rows      int64  `json:"rows"`
	Status    string `json:"status"`
}

func (r *Report) AddReason(code, severity, message, detail, check, object string) {
	r.Run.FailureReasons = append(r.Run.FailureReasons, Reason{
		Code: code, Severity: severity, Message: message, Detail: detail, Check: check, Object: object,
	})
}

// HasReason reports whether the report carries a reason with this code.
func (r *Report) HasReason(code string) bool {
	for _, f := range r.Run.FailureReasons {
		if f.Code == code {
			return true
		}
	}
	return false
}

func (r *Report) HasSeverity(sev string) bool {
	for _, f := range r.Run.FailureReasons {
		if f.Severity == sev {
			return true
		}
	}
	return false
}

// Finalize sets the verdict and the process exit code.
//
// A drill that ran clean but had no manifest is not a pass: the restore is
// proven, the backup's completeness is not. That state gets its own result and
// its own exit code so a pipeline can decide what to do with it.
func (r *Report) Finalize() {
	// Reported in the order the schema documents, which is detection order. The
	// sort is stable, so two reasons with the same rank keep the order they were
	// added in.
	sort.SliceStable(r.Run.FailureReasons, func(i, j int) bool {
		return reasonRank(r.Run.FailureReasons[i].Code) < reasonRank(r.Run.FailureReasons[j].Code)
	})
	switch {
	case r.HasSeverity(SevError):
		r.Run.Result = ResultError
		r.Run.ExitCode = 2
	case r.HasSeverity(SevFail):
		r.Run.Result = ResultFail
		r.Run.ExitCode = 1
	case r.HasReason("verify.checksum_unverified"),
		r.HasReason("verify.digest_skipped"),
		r.HasReason("verify.rowcounts_uncounted"),
		r.HasReason("verify.table_extra"),
		r.Run.Completeness == CompletenessUnverified,
		len(r.skippedCoreChecks()) > 0:
		// The data was compared and did not match across major versions, or
		// nothing proved the dump was complete, or a check the verdict rests on
		// could not run. All three are "restored, not proven", and none is
		// allowed to read as PASS.
		r.Run.Result = ResultPassUnverified
		r.Run.ExitCode = 3
	default:
		r.Run.Result = ResultPass
		r.Run.ExitCode = 0
	}
}

// coreCheckIDs are the checks that only skip when the tool could not read the
// restored database. The other checks skip by configuration -- no extensions in
// the source, no sequences to compare, checksums turned off -- and a skip there
// says nothing about whether the drill ran.
var coreCheckIDs = map[string]bool{
	"verify.connect":     true,
	"verify.tables":      true,
	"verify.rowcounts":   true,
	"verify.constraints": true,
}

// skippedCoreChecks names the core checks that did not run, with the reason each
// gave, so the report can say what is missing instead of printing a green light.
func (r *Report) skippedCoreChecks() []string {
	var out []string
	for _, c := range r.Verification.Checks {
		// A skip that could not run counts wherever it happened: FailedToRun is
		// set by the check itself when the database could not answer.
		if c.Status == StatusSkip && (coreCheckIDs[c.ID] || c.FailedToRun) {
			out = append(out, c.ID+": "+c.Detail)
		}
	}
	return out
}

// reasonOrder is the order failure_reasons are reported in: the order the
// schema doc lists them, which is the order the tool detects them. A report
// that carries two reasons must read the same way twice.
var reasonOrder = []string{
	"environment.docker_unavailable",
	"environment.image_pull_failed",
	"target.start",
	"environment.target_timeout",
	"environment.tool_missing",
	"dump.database_mismatch",
	"manifest.invalid",
	"verify.check_skipped",
	"verify.rowcounts_uncounted",
	"verify.digest_skipped",
	"verify.checksum_unverified",
	"dump.unreadable",
	"dump.unsupported_format",
	"dump.truncated",
	"dump.corrupt",
	"version.dump_newer_than_server",
	"version.pg_restore_too_old",
	"version.major_mismatch",
	"manifest.missing",
	"manifest.after_dump",
	"manifest.stale",
	"restore.interrupted",
	"restore.timeout",
	"verify.interrupted",
	"target.create_database",
	"restore.exit_nonzero",
	"restore.errors",
	"restore.missing_role",
	"restore.roles_missing",
	"verify.connect_failed",
	"verify.table_missing",
	"verify.table_count_mismatch",
	"verify.table_extra",
	"verify.rowcount_mismatch",
	"verify.sequence_mismatch",
	"verify.extension_missing",
	"verify.checksum_mismatch",
	"verify.constraints_invalid",
	"internal.error",
}

func reasonRank(code string) int {
	for i, c := range reasonOrder {
		if c == code {
			return i
		}
	}
	return len(reasonOrder)
}

// completenessCheckFailed reports whether the completeness check itself failed,
// which is the difference between a comparison that contradicted the manifest and
// one that could not be made.
func completenessCheckFailed(checks []Check) bool {
	for _, c := range checks {
		if c.ID == "verify.completeness" {
			return c.Status == StatusFail
		}
	}
	return false
}
