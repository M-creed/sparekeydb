package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The page embeds the report, so the page and the JSON beside it have to be the
// same document. They were not: the page was rendered before Artifacts.HTML was
// set, so the embedded copy said artifacts.html "" while the file named the page.
func TestTheEmbeddedReportIsTheFileBesideIt(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "run.json")
	htmlPath := filepath.Join(dir, "run.html")

	rep := sampleReport()
	if err := WriteReports(rep, jsonPath, htmlPath); err != nil {
		t.Fatalf("WriteReports: %v", err)
	}

	page, err := os.ReadFile(htmlPath)
	if err != nil {
		t.Fatalf("read the page: %v", err)
	}
	start := strings.Index(string(page), `<script type="application/json" id="sparekeydb-report">`)
	if start < 0 {
		t.Fatal("the page carries no embedded report")
	}
	start += len(`<script type="application/json" id="sparekeydb-report">`)
	end := strings.Index(string(page)[start:], "</script>")
	if end < 0 {
		t.Fatal("the embedded report is not closed")
	}
	embedded := string(page)[start : start+end]

	var fromPage, fromFile map[string]any
	if err := json.Unmarshal([]byte(embedded), &fromPage); err != nil {
		t.Fatalf("the embedded report is not JSON: %v", err)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read the report: %v", err)
	}
	if err := json.Unmarshal(raw, &fromFile); err != nil {
		t.Fatalf("the file is not JSON: %v", err)
	}
	if !reflect.DeepEqual(fromPage, fromFile) {
		t.Fatalf("the page and the file are different documents; artifacts in the page: %v, in the file: %v",
			fromPage["artifacts"], fromFile["artifacts"])
	}
	if got := fromPage["artifacts"].(map[string]any)["html"]; got != htmlPath {
		t.Fatalf("the embedded report names %v, the page is at %s", got, htmlPath)
	}
}

// A page that could not be written may not be named by the JSON that is.
func TestAReportDoesNotNameAPageThatWasNotWritten(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "run.json")
	// A directory cannot be written as a file, so the page fails to land.
	htmlPath := filepath.Join(dir, "no-such-dir", "run.html")

	rep := sampleReport()
	if err := WriteReports(rep, jsonPath, htmlPath); err == nil {
		t.Fatal("a page that could not be written was reported as written")
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("the JSON was not written: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("the file is not JSON: %v", err)
	}
	if got := doc["artifacts"].(map[string]any)["html"]; got != "" {
		t.Fatalf("the report names %v as the page, and no page was written", got)
	}
}
