package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sparekeydb/internal/core"
)

// The JSON and the console have to tell the same story about the same run.
// They did not: a run whose comparisons failed carried completeness
// "unverified" in the JSON while the console closed with "completeness failed".
// Both now read the outcome from the report's enum, and this test holds them to
// it in both states.
func TestTheJSONAndTheConsoleTellTheSameStory(t *testing.T) {
	cases := []struct {
		name        string
		rep         *core.Report
		wantOutcome string
		wantWords   []string
	}{
		{
			name: "a comparison ran and contradicted the manifest",
			rep: &core.Report{
				Run:      core.RunInfo{Completeness: core.CompletenessFailed},
				Manifest: &core.ManifestInfo{},
				Verification: core.Verification{Checks: []core.Check{
					{ID: "verify.completeness", Status: core.StatusFail},
				}},
			},
			wantOutcome: core.CompletenessOutcomeMismatch,
			wantWords:   []string{"completeness failed"},
		},
		{
			name: "a manifest was supplied and no comparison ran",
			rep: &core.Report{
				Run:          core.RunInfo{Completeness: core.CompletenessUnverified},
				ManifestPath: "/tmp/manifest.json",
				Verification: core.Verification{Checks: []core.Check{
					{ID: "verify.completeness", Status: core.StatusSkip, FailedToRun: true},
				}},
			},
			wantOutcome: core.CompletenessOutcomeNotRun,
			wantWords:   []string{"completeness unverified", "could not be made"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			jp := filepath.Join(dir, "report.json")
			if err := core.WriteReports(c.rep, jp, filepath.Join(dir, "report.html")); err != nil {
				t.Fatalf("writing the report: %v", err)
			}
			b, err := os.ReadFile(jp)
			if err != nil {
				t.Fatalf("reading the JSON back: %v", err)
			}
			var got struct {
				Run struct {
					Completeness        string `json:"completeness"`
					CompletenessOutcome string `json:"completeness_outcome"`
				} `json:"run"`
			}
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatalf("parsing the JSON: %v", err)
			}
			if got.Run.CompletenessOutcome != c.wantOutcome {
				t.Fatalf("json completeness_outcome = %q, want %q", got.Run.CompletenessOutcome, c.wantOutcome)
			}
			line := strings.Join(completenessLines(c.rep), " ")
			for _, w := range c.wantWords {
				if !strings.Contains(line, w) {
					t.Fatalf("console %q does not say %q", line, w)
				}
			}
		})
	}
}
