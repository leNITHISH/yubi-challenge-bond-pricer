// Package server is the HTTP API behind the web UI. Handlers only decode
// JSON, call the same engine and pricing functions as the CLI, and encode
// JSON; no pricing logic lives here.
package server

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/curve"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/elasticity"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

// static holds the placeholder page and, after `make ui`, the built
// Svelte app in static/app (not committed).
//
//go:embed all:static
var static embed.FS

// Config says where the data files live.
type Config struct {
	DataDir string // contains bonds/, calendars/, curves/
}

const maxBody = 1 << 20 // 1 MiB is far more than any term sheet

// New returns the HTTP handler: the API under /api/ and the UI at /.
func New(cfg Config) (http.Handler, error) {
	mux := http.NewServeMux()
	s := &srv{cfg: cfg}
	mux.HandleFunc("POST /api/value", s.value)
	mux.HandleFunc("GET /api/samples", s.samples)
	mux.HandleFunc("GET /api/curves", s.curves)
	// Any other API path is a JSON 404, never the UI page. (A method-less
	// "/api/" would conflict with "GET /" in the router, so register both.)
	notFound := func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, fmt.Errorf("no API endpoint %s %s", r.Method, r.URL.Path))
	}
	mux.HandleFunc("GET /api/", notFound)
	mux.HandleFunc("POST /api/", notFound)
	ui, err := uiHandler()
	if err != nil {
		return nil, err
	}
	mux.Handle("GET /", ui)
	return mux, nil
}

func uiHandler() (http.Handler, error) {
	if app, err := fs.Sub(static, "static/app"); err == nil {
		if _, err := fs.Stat(app, "index.html"); err == nil {
			return http.FileServerFS(app), nil
		}
	}
	page, err := static.ReadFile("static/placeholder.html")
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	}), nil
}

type srv struct{ cfg Config }

// ValueRequest prices one bond: give exactly one of yield_pct, clean or curve.
type ValueRequest struct {
	TermSheet json.RawMessage `json:"term_sheet"`
	Settle    string          `json:"settle"`
	YieldPct  *float64        `json:"yield_pct"`
	Clean     *float64        `json:"clean"`
	Curve     string          `json:"curve"` // name of a file in data/curves, without .json
}

// ScenarioOut is one redemption scenario of a callable bond.
type ScenarioOut struct {
	Label    string    `json:"label"`
	Date     date.Date `json:"date"`
	PricePct float64   `json:"redemption_price"`
	YieldPct *float64  `json:"yield_pct"` // null when no yield in the solver's range gives the price
	Clean    float64   `json:"clean"`
	Worst    bool      `json:"worst"`
	Note     string    `json:"note,omitempty"`
}

// RiskOut is the risk section of a response.
type RiskOut struct {
	Macaulay        float64         `json:"macaulay"`
	Modified        float64         `json:"modified"`
	Convexity       float64         `json:"convexity"`
	DV01            float64         `json:"dv01"`
	YieldElasticity float64         `json:"yield_elasticity"`
	Shocks          []pricing.Shock `json:"shocks"`
	SkippedBp       []float64       `json:"skipped_bp,omitempty"` // shifts whose yield would leave the solver's range
}

// ValueResponse is everything the UI shows.
type ValueResponse struct {
	Explain   pricing.Explanation `json:"explain"`
	Risk      RiskOut             `json:"risk"`
	Scenarios []ScenarioOut       `json:"scenarios"`
}

func (s *srv) value(w http.ResponseWriter, r *http.Request) {
	var req ValueRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, fmt.Errorf("request: %w", err))
		return
	}
	resp, err := s.compute(req)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	reply(w, resp)
}

func (s *srv) compute(req ValueRequest) (ValueResponse, error) {
	var resp ValueResponse
	if len(req.TermSheet) == 0 {
		return resp, errors.New("term_sheet is required")
	}
	n := 0
	for _, set := range []bool{req.YieldPct != nil, req.Clean != nil, req.Curve != ""} {
		if set {
			n++
		}
	}
	if n != 1 {
		return resp, errors.New("give exactly one of yield_pct, clean or curve")
	}
	settle, err := date.Parse(req.Settle)
	if err != nil {
		return resp, err
	}
	b, err := bond.Parse(bytes.NewReader(req.TermSheet))
	if err != nil {
		return resp, err
	}
	in, err := engine.Build(b, filepath.Join(s.cfg.DataDir, "calendars"))
	if err != nil {
		return resp, err
	}
	var r pricing.Result
	switch {
	case req.YieldPct != nil:
		r, err = in.Price(settle, *req.YieldPct/100)
	case req.Clean != nil:
		r, err = in.Yield(settle, *req.Clean)
	default:
		var c *curve.Curve
		if c, err = s.loadCurve(req.Curve); err == nil {
			r, err = in.PriceCurve(settle, c)
		}
	}
	if err != nil {
		return resp, err
	}
	if resp.Explain, err = in.Explain(r); err != nil {
		return resp, err
	}
	rk, err := in.Risk(settle, r.Yield, pricing.DefaultShocksBp)
	if err != nil {
		return resp, err
	}
	resp.Risk = RiskOut{Macaulay: rk.Macaulay, Modified: rk.Modified, Convexity: rk.Convexity, DV01: rk.DV01,
		YieldElasticity: elasticity.ToYield(rk.Modified, r.Yield), Shocks: rk.Shocks, SkippedBp: rk.SkippedBp}
	resp.Scenarios = []ScenarioOut{}
	if len(b.Calls) > 0 {
		var list []pricing.Scenario
		var worst int
		if req.YieldPct != nil {
			list, worst, err = in.PriceToWorst(settle, *req.YieldPct/100)
		} else {
			list, worst, err = in.YieldToWorst(settle, r.Clean)
		}
		if err != nil {
			return resp, err
		}
		for i, sc := range list {
			out := ScenarioOut{Label: sc.Label, Date: sc.Date, PricePct: sc.PricePct, Clean: sc.Result.Clean, Worst: i == worst}
			switch {
			case sc.Err != nil && sc.BelowRange:
				out.Clean, out.Note = r.Clean, fmt.Sprintf("yield below %v%%", pricing.YieldLoPct)
			case sc.Err != nil:
				out.Clean, out.Note = r.Clean, fmt.Sprintf("yield above %v%%", pricing.YieldHiPct)
			default:
				y := sc.Result.Yield * 100
				out.YieldPct = &y
			}
			resp.Scenarios = append(resp.Scenarios, out)
		}
	}
	return resp, nil
}

func plainName(name string) error {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return fmt.Errorf("%q must be a plain file name", name)
	}
	return nil
}

func (s *srv) loadCurve(name string) (*curve.Curve, error) {
	if err := plainName(name); err != nil {
		return nil, err
	}
	return curve.Load(filepath.Join(s.cfg.DataDir, "curves", name+".json"))
}

// Sample is a term sheet shipped in data/bonds, for the UI's picker.
type Sample struct {
	File      string          `json:"file"`
	TermSheet json.RawMessage `json:"term_sheet"`
}

func (s *srv) samples(w http.ResponseWriter, r *http.Request) {
	out, err := listJSON(filepath.Join(s.cfg.DataDir, "bonds"))
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	list := []Sample{} // [] rather than null when there are none
	for _, name := range out {
		raw, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "bonds", name))
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		list = append(list, Sample{File: name, TermSheet: raw})
	}
	reply(w, list)
}

func (s *srv) curves(w http.ResponseWriter, r *http.Request) {
	out, err := listJSON(filepath.Join(s.cfg.DataDir, "curves"))
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	names := []string{}
	for _, n := range out {
		names = append(names, strings.TrimSuffix(n, ".json"))
	}
	reply(w, names)
}

// listJSON returns the .json file names in dir, sorted.
func listJSON(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func fail(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
