package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The report may only name an HTML file that is on disk. The JSON used to be
// written first, so a failed render or write left the file naming a page that
// was never produced, and the console repeated it.
func TestReportNeverNamesAnUnwrittenHTMLFile(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "r.json")
	// A directory in place of the HTML file makes the write fail.
	htmlPath := filepath.Join(dir, "blocked.html")
	if err := os.Mkdir(htmlPath, 0o755); err != nil {
		t.Fatal(err)
	}

	rep := &Report{SchemaVersion: SchemaVersion, Notes: []string{}}
	if err := WriteReports(rep, jsonPath, htmlPath); err == nil {
		t.Fatal("a failed HTML write returned no error")
	}
	if rep.Artifacts.HTML != "" {
		t.Fatalf("the report still names %q", rep.Artifacts.HTML)
	}
	body, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(body); strings.Contains(got, "blocked.html") {
		t.Fatalf("the JSON on disk names the HTML file that was never written")
	}
}
