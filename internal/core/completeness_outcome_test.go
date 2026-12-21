package core

import "testing"

// The schema's "unverified" is one word for two opposite stories. A sentence
// built from the enum alone told a run whose comparisons failed that "a
// comparison could not be made", which is false twice: a comparison was made,
// and it said the dump is missing data.
func TestCompletenessOutcomeTellsTheThreeStoriesApart(t *testing.T) {
	failCheck := Check{ID: "verify.completeness", Status: StatusFail}
	skipCheck := Check{ID: "verify.completeness", Status: StatusSkip, FailedToRun: true}
	passCheck := Check{ID: "verify.completeness", Status: StatusPass}

	cases := []struct {
		name string
		rep  Report
		want string
	}{
		{
			name: "verified",
			rep: Report{
				Run:          RunInfo{Completeness: CompletenessVerified},
				Manifest:     &ManifestInfo{},
				Verification: Verification{Checks: []Check{passCheck}},
			},
			want: CompletenessOutcomeMatched,
		},
		{
			name: "a comparison ran and contradicted the manifest",
			rep: Report{
				Run:          RunInfo{Completeness: CompletenessFailed},
				Manifest:     &ManifestInfo{},
				Verification: Verification{Checks: []Check{failCheck}},
			},
			want: CompletenessOutcomeMismatch,
		},
		{
			name: "a comparison could not run",
			rep: Report{
				Run:          RunInfo{Completeness: CompletenessUnverified},
				Manifest:     &ManifestInfo{},
				Verification: Verification{Checks: []Check{skipCheck}},
			},
			want: CompletenessOutcomeNotRun,
		},
		{
			// The run was handed a manifest and stopped before reading it. The
			// file was supplied, so "no manifest was supplied" is a false
			// sentence; the comparisons simply never ran.
			name: "a manifest was supplied but never loaded",
			rep: Report{
				Run:          RunInfo{Completeness: CompletenessUnverified},
				ManifestPath: "/tmp/manifest.json",
			},
			want: CompletenessOutcomeNotRun,
		},
		{
			name: "no manifest at all",
			rep: Report{
				Run:          RunInfo{Completeness: CompletenessUnverified},
				Verification: Verification{Checks: []Check{{ID: "verify.completeness", Status: StatusSkip}}},
			},
			want: CompletenessOutcomeNoManifest,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.rep.CompletenessOutcome(); got != c.want {
				t.Fatalf("outcome = %q, want %q", got, c.want)
			}
		})
	}
}
