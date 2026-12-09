package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func request(method, path, mime, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", mime)
	rec := httptest.NewRecorder()
	handler().ServeHTTP(rec, req)
	return rec
}

func TestHTTPExampleToReport(t *testing.T) {
	rec := request(http.MethodGet, "/api/sample?name=conflict", "", "")
	var demo Example
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &demo) != nil {
		t.Fatalf("unexpected example response: %d %s", rec.Code, rec.Body)
	}
	body, err := json.Marshal(analysisRequest{Trace: demo.Trace, Config: demo.Config})
	if err != nil {
		t.Fatal(err)
	}
	rec = request(http.MethodPost, "/api/analyze", "application/json; charset=utf-8", string(body))
	var report Report
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &report) != nil {
		t.Fatalf("unexpected analysis response: %d %s", rec.Code, rec.Body)
	}
	if len(report.Accesses) != 24 || report.Counts[conflict] != 10 || report.ShadowHits != 22 {
		t.Fatalf("incorrect report: %v, %d shadow hits", report.Counts, report.ShadowHits)
	}
}

func TestHTTPValidationAndAssets(t *testing.T) {
	jsonBody := `{"trace":"0","config":{"sets":4,"ways":1,"lineBytes":16}}`
	for _, test := range []struct {
		method, path, mime, body string
		status                   int
	}{
		{"POST", "/api/analyze", "text/plain", jsonBody, 415},
		{"POST", "/api/analyze", "application/json", jsonBody + "{}", 400},
		{"POST", "/api/analyze", "application/json", "{\"extra\":1}", 400},
		{"POST", "/api/analyze", "application/json", strings.Repeat(" ", 6*maxTraceBytes+1025), 413},
		{"GET", "/api/analyze", "", "", 405},
		{"GET", "/api/sample?name=unsupported", "", "", 400},
		{"GET", "/", "", "", 200},
		{"GET", "/style.css", "", "", 200},
		{"GET", "/app.js", "", "", 200},
		{"GET", "/engine.go", "", "", 404},
	} {
		rec := request(test.method, test.path, test.mime, test.body)
		if rec.Code != test.status {
			t.Errorf("%s %s: status %d want %d", test.method, test.path, rec.Code, test.status)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s %s: missing nosniff", test.method, test.path)
		}
	}
}

func TestCLIAnalyzeFileAndPrintSample(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"sample", "-name", "conflict"}, &out); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "trace.txt")
	if err := os.WriteFile(path, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"analyze", "-trace", path, "-sets", "2", "-ways", "2", "-line", "16"}, &out); err != nil {
		t.Fatal(err)
	}
	var report Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Counts[hit] != 22 || report.Counts[compulsory] != 2 || report.Counts[conflict] != 0 {
		t.Fatalf("incorrect CLI report: %#v", report.Counts)
	}
}

func TestCLISweepComparesEqualCapacity(t *testing.T) {
	demo, err := example("conflict")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "trace.txt")
	if err := os.WriteFile(path, []byte(demo.Trace), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"sweep", "-trace", path, "-lines", "4", "-line", "16"}, &out); err != nil {
		t.Fatal(err)
	}
	var result sweepReport
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.CapacityBytes != 64 || result.AccessCount != 24 || len(result.Rows) != 3 {
		t.Fatalf("unexpected sweep: %+v", result)
	}
	if result.Rows[0].Counts[conflict] != 10 || result.Rows[1].Counts[conflict] != 0 {
		t.Fatalf("unexpected conflict counts: %+v", result.Rows)
	}
	for _, row := range result.Rows {
		if row.Config.Sets*row.Config.Ways != 4 || row.ShadowHits != 22 {
			t.Fatalf("different capacity or shadow outcome: %+v", row)
		}
	}
	if err := run([]string{"sweep", "-trace", path, "-lines", "3"}, &out); err == nil {
		t.Fatal("invalid capacity was accepted")
	}
}
