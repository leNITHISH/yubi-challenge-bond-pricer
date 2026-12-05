package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func newServer(t *testing.T) http.Handler {
	t.Helper()
	h, err := New(Config{DataDir: "../../data"})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func post(t *testing.T, h http.Handler, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/value", strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("not JSON (%d): %s", rec.Code, rec.Body.String())
	}
	return rec, out
}

func termSheet(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../data/bonds/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The RBI primer example through the API gives the published figures.
func TestValueRBI(t *testing.T) {
	h := newServer(t)
	rec, out := post(t, h, `{"term_sheet":`+termSheet(t, "rbi-gsec-8.83-2023.json")+`,"settle":"2014-01-30","clean":100.5}`)
	if rec.Code != 200 {
		t.Fatalf("%d %v", rec.Code, out)
	}
	pub := out["explain"].(map[string]any)["published"].(map[string]any)
	if pub["accrued"].(float64) != 1.5943 || pub["dirty"].(float64) != 102.0943 {
		t.Errorf("published %v", pub)
	}
	if out["risk"].(map[string]any)["dv01"].(float64) <= 0 {
		t.Error("no risk section")
	}
}

func TestValueCallableAndCurve(t *testing.T) {
	h := newServer(t)
	_, out := post(t, h, `{"term_sheet":`+termSheet(t, "sample-callable.json")+`,"settle":"2025-03-03","clean":103.25}`)
	sc := out["scenarios"].([]any)
	if len(sc) != 3 || !sc[1].(map[string]any)["worst"].(bool) {
		t.Errorf("scenarios %v", sc)
	}
	rec, out := post(t, h, `{"term_sheet":`+termSheet(t, "sebi-ncs-example.json")+`,"settle":"2025-03-03","curve":"sample-inr-zero"}`)
	if rec.Code != 200 || !strings.HasPrefix(out["explain"].(map[string]any)["method"].(string), "zero curve") {
		t.Errorf("%d %v", rec.Code, out)
	}
}

func TestValueRejects(t *testing.T) {
	h := newServer(t)
	ts := termSheet(t, "sebi-ncs-example.json")
	for name, body := range map[string]string{
		"not json":         `{`,
		"unknown field":    `{"term_sheet":` + ts + `,"settle":"2023-06-15","yield":8}`,
		"no quote":         `{"term_sheet":` + ts + `,"settle":"2023-06-15"}`,
		"two quotes":       `{"term_sheet":` + ts + `,"settle":"2023-06-15","yield_pct":8,"clean":100}`,
		"bad term sheet":   `{"term_sheet":{"id":"x"},"settle":"2023-06-15","yield_pct":8}`,
		"bad date":         `{"term_sheet":` + ts + `,"settle":"2023-02-30","yield_pct":8}`,
		"path in curve":    `{"term_sheet":` + ts + `,"settle":"2023-06-15","curve":"../bonds/sebi-ncs-example"}`,
		"after redemption": `{"term_sheet":` + ts + `,"settle":"2026-01-01","yield_pct":8}`,
	} {
		rec, out := post(t, h, body)
		if rec.Code < 400 || out["error"] == nil || out["error"] == "" {
			t.Errorf("%s: %d %v", name, rec.Code, out)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/value", strings.NewReader(`{"settle":"`+strings.Repeat("x", 2<<20)+`"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("2 MiB body: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/value", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("GET /api/value: %d %s", rec.Code, rec.Body.String())
	}
}

func TestListsAndPage(t *testing.T) {
	h := newServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/samples", nil))
	var samples []Sample
	if err := json.Unmarshal(rec.Body.Bytes(), &samples); err != nil || len(samples) != 5 {
		t.Errorf("samples: %v %d", err, len(samples))
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/curves", nil))
	if !strings.Contains(rec.Body.String(), "sample-inr-zero") {
		t.Errorf("curves: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Bond pricer") {
		t.Errorf("page: %d", rec.Code)
	}
}

// Review findings: a call scenario with no yield in the solver's range and
// a shock past the range used to turn the whole request into a 422.
func TestValueKeepsResultsOutsideSolverRange(t *testing.T) {
	h := newServer(t)
	rec, out := post(t, h, `{"term_sheet":`+termSheet(t, "sample-callable.json")+`,"settle":"2028-06-25","clean":104}`)
	if rec.Code != 200 {
		t.Fatalf("%d %v", rec.Code, out)
	}
	var worst map[string]any
	for _, s := range out["scenarios"].([]any) {
		if m := s.(map[string]any); m["worst"] == true {
			worst = m
		}
	}
	if worst == nil || worst["date"] != "2028-07-10" || worst["yield_pct"] != nil || worst["note"] != "yield below -50%" {
		t.Errorf("worst scenario %v, want the 2028-07-10 call with no yield and a note", worst)
	}

	rec, out = post(t, h, `{"term_sheet":`+termSheet(t, "sebi-ncs-example.json")+`,"settle":"2023-06-15","clean":24.4}`)
	if rec.Code != 200 {
		t.Fatalf("%d %v", rec.Code, out)
	}
	if sk, _ := out["risk"].(map[string]any)["skipped_bp"].([]any); len(sk) == 0 {
		t.Errorf("no skipped shocks reported near the 100%% bound: %v", out["risk"])
	}
}

// An empty bonds directory lists as [] (the UI calls .length on it).
func TestNoSamplesIsEmptyList(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/bonds", 0o755); err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/samples", nil))
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != "[]" {
		t.Errorf("%d %q, want 200 []", rec.Code, got)
	}
}
