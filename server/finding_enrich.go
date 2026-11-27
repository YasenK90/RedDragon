package server

// Finding enrichment (RedDragon Phase 2C, ported from AntiFox under AGPL-3.0):
// an AI-generated / human-edited structured overlay on a finding row, keyed by
// findings.id. Shared by the findings page and the report pipeline. The finding
// row's agent-facing fields are never mutated by enrichment — it is a
// management/report layer.
//
// Grounding rule (anti-fabrication): the AI prose is grounded in the finding's
// OWN recorded content (detailed report markdown + evidence markdown + the
// in-situ structured reproduction); the model writes prose only and never
// reconstructs the reproduction; enrichment NEVER changes a finding's
// verification status — that stays under human/agent control in the findings
// table.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

// enrichmentDTO is the wire shape (report.Enrichment fields + status/source/severity).
type enrichmentDTO struct {
	FindingID    int64               `json:"finding_id"`
	Name         string              `json:"name"`
	Target       string              `json:"target"`
	Module       string              `json:"module"`
	Severity     string              `json:"severity"`
	Status       string              `json:"status"`
	CVSSScore    float64             `json:"cvss_score"`
	CVSSVector   string              `json:"cvss_vector"`
	CVSSMetrics  map[string]string   `json:"cvss_metrics"`
	Description  []string            `json:"description"`
	TestProcess  []map[string]string `json:"test_process"`
	RiskAnalysis []string            `json:"risk_analysis"`
	Remediation  []string            `json:"remediation"`
	Source       string              `json:"source"`
	UpdatedAt    string              `json:"updated_at,omitempty"`
}

func dtoFromEnrichment(e *db.FindingEnrichment) *enrichmentDTO {
	if e == nil {
		return nil
	}
	d := &enrichmentDTO{
		FindingID: e.FindingID, Name: e.Name, Target: e.Target, Module: e.Module,
		Severity: e.Severity, Status: e.Status, CVSSScore: e.CVSSScore, CVSSVector: e.CVSSVector,
		Source: e.Source, UpdatedAt: rfc3339(e.UpdatedAt),
	}
	_ = json.Unmarshal(e.CVSSMetrics, &d.CVSSMetrics)
	_ = json.Unmarshal(e.Description, &d.Description)
	_ = json.Unmarshal(e.TestProcess, &d.TestProcess)
	_ = json.Unmarshal(e.RiskAnalysis, &d.RiskAnalysis)
	_ = json.Unmarshal(e.Remediation, &d.Remediation)
	return d
}

// dbEnrichmentFromReport converts a report.Enrichment (AI output) into the DB row.
func dbEnrichmentFromReport(findingID int64, r report.Enrichment) *db.FindingEnrichment {
	j := func(v any) json.RawMessage {
		b, _ := json.Marshal(v)
		return b
	}
	tp := make([]map[string]string, 0, len(r.TestProcess))
	for _, b := range r.TestProcess {
		tp = append(tp, map[string]string{"type": b.Type, "content": b.Content})
	}
	return &db.FindingEnrichment{
		FindingID: findingID, Name: r.Title, Target: r.Target, Module: r.Module,
		CVSSScore: r.CVSSScore, CVSSVector: r.CVSSVector, Status: "open", Source: "ai",
		CVSSMetrics:  j(r.CVSSMetrics),
		Description:  j(r.Description),
		TestProcess:  j(tp),
		RiskAnalysis: j(r.RiskAnalysis),
		Remediation:  j(r.Remediation),
	}
}

// reportEnrichmentFromDB reconstructs a report.Enrichment from a stored row by
// composing the JSON the report type expects and unmarshaling it — avoids
// exporting the report package's internal block type.
func reportEnrichmentFromDB(e *db.FindingEnrichment) *report.Enrichment {
	if e == nil {
		return nil
	}
	mj := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	obj := map[string]json.RawMessage{
		"title": mj(e.Name), "target": mj(e.Target), "module": mj(e.Module),
		"cvss_score": mj(e.CVSSScore), "cvss_vector": mj(e.CVSSVector),
		"cvss_metrics":  rawOrRM(e.CVSSMetrics, "{}"),
		"description":   rawOrRM(e.Description, "[]"),
		"test_process":  rawOrRM(e.TestProcess, "[]"),
		"risk_analysis": rawOrRM(e.RiskAnalysis, "[]"),
		"remediation":   rawOrRM(e.Remediation, "[]"),
	}
	b, _ := json.Marshal(obj)
	var enr report.Enrichment
	_ = json.Unmarshal(b, &enr)
	return &enr
}

func rawOrRM(r json.RawMessage, def string) json.RawMessage {
	if len(r) == 0 {
		return json.RawMessage(def)
	}
	return r
}

func clipUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// GET /api/exploration/findings/{id}/enrichment — the stored enrichment (null when not analyzed).
func (s *Server) findingEnrichmentGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	enr, err := s.m.pg.GetFindingEnrichment(id)
	if err != nil {
		writeErr(w, 500, "failed to load enrichment")
		return
	}
	writeJSON(w, 200, map[string]any{"enrichment": dtoFromEnrichment(enr)})
}

// enrichJob is the in-memory state of one async "AI analysis" run for a finding.
type enrichJob struct {
	Status    string         `json:"status"` // analyzing | done | failed
	Error     string         `json:"error,omitempty"`
	StartedAt time.Time      `json:"started_at"`
	Result    *enrichmentDTO `json:"enrichment,omitempty"` // set when Status==done
}

// POST /api/exploration/findings/{id}/enrich — start (or re-attach to) async AI
// enrichment. Returns immediately with {status:"analyzing"}; the generation runs
// on s.ctx so a page switch / client disconnect can't abort it, and re-clicks
// dedup to the running job. Poll GET .../enrich/status for the result.
func (s *Server) findingEnrich(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil || f == nil {
		writeErr(w, 404, "finding not found")
		return
	}
	company := strings.TrimSpace(r.URL.Query().Get("company"))
	locale := strings.TrimSpace(r.URL.Query().Get("locale")) // zh-CN (default) | zh-TW | en-US

	s.enrichMu.Lock()
	if j := s.enrichJobs[id]; j != nil && j.Status == "analyzing" {
		snap := *j // already running — re-attach, don't start a second generation
		s.enrichMu.Unlock()
		writeJSON(w, 202, snap)
		return
	}
	job := &enrichJob{Status: "analyzing", StartedAt: time.Now()}
	s.enrichJobs[id] = job
	snap := *job
	s.enrichMu.Unlock()

	go s.runEnrich(id, f, locale, company)
	writeJSON(w, 202, snap)
}

// GET /api/exploration/findings/{id}/enrich/status — poll the async enrichment.
// Reports the live job if one exists; otherwise falls back to the persisted
// enrichment (so returning to the page after completion shows the result even
// after the job state is dropped).
func (s *Server) findingEnrichStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	s.enrichMu.Lock()
	j := s.enrichJobs[id]
	s.enrichMu.Unlock()
	if j != nil {
		writeJSON(w, 200, *j)
		return
	}
	// no live job → report persisted result (done) or idle
	if saved, _ := s.m.pg.GetFindingEnrichment(id); saved != nil {
		writeJSON(w, 200, enrichJob{Status: "done", Result: dtoFromEnrichment(saved)})
		return
	}
	writeJSON(w, 200, enrichJob{Status: "idle"})
}

// runEnrich performs the actual AI enrichment on the server's background ctx and
// records the outcome in the job (and PG). It never touches the request lifecycle.
func (s *Server) runEnrich(id int64, f *db.DBFinding, locale, company string) {
	fail := func(msg string) {
		s.enrichMu.Lock()
		if j := s.enrichJobs[id]; j != nil {
			j.Status, j.Error = "failed", msg
		}
		s.enrichMu.Unlock()
	}
	defer func() {
		if rec := recover(); rec != nil {
			fail(fmt.Sprintf("AI analysis panic: %v", rec))
		}
	}()
	in := report.FindingInput{
		FindingID: f.ID, VulnClass: f.VulnClass, Severity: f.Severity, Summary: f.Summary,
		PoC: f.Evidence, CreatedAt: f.CreatedAt, Reproduction: f.Reproduction,
	}
	// Ground the AI prose in the finding's own recorded content — the detailed
	// report markdown and evidence markdown are real material the worker wrote
	// about THIS finding, so enrichment reflects what actually happened instead of
	// expanding the one-line summary. Enrichment is prose-only (test_process comes
	// deterministically from the captured reproduction or the raw evidence).
	in.Transcript = strings.TrimSpace(strings.Join([]string{f.Report, f.Evidence}, "\n\n"))
	if len([]rune(in.Transcript)) > 22000 {
		in.Transcript = string([]rune(in.Transcript)[:22000])
	}
	enr := report.EnrichFinding(s.ctx, s.reportLLMConfig(), s.skillDir, locale, in, company)
	if strings.TrimSpace(enr.Title) == "" && len(enr.Description) == 0 {
		fail("AI analysis failed (no LLM configured, or the model returned nothing — possibly a timeout)")
		return
	}
	row := dbEnrichmentFromReport(id, enr)
	// keep any prior human status if this finding was already triaged
	if prev, _ := s.m.pg.GetFindingEnrichment(id); prev != nil && prev.Status != "" {
		row.Status = prev.Status
	}
	if err := s.m.pg.UpsertFindingEnrichment(row); err != nil {
		fail("failed to save: " + err.Error())
		return
	}
	saved, _ := s.m.pg.GetFindingEnrichment(id)
	s.enrichMu.Lock()
	if j := s.enrichJobs[id]; j != nil {
		j.Status, j.Result = "done", dtoFromEnrichment(saved)
	}
	s.enrichMu.Unlock()
}

// enrichmentHasProse reports whether an enrichment already carries AI-generated
// narrative (description / risk / remediation). A freshly-triaged row that only
// has name/target/severity/status set has none — that's what triggers
// confirm-triggers-enrich.
func enrichmentHasProse(e *db.FindingEnrichment) bool {
	if e == nil {
		return false
	}
	nonEmptyArr := func(raw json.RawMessage) bool {
		s := strings.TrimSpace(string(raw))
		return s != "" && s != "[]" && s != "null"
	}
	return nonEmptyArr(e.Description) || nonEmptyArr(e.RiskAnalysis) || nonEmptyArr(e.Remediation)
}

// maybeAutoEnrich starts a background AI enrichment when a finding is triaged to
// confirmed and has no enrichment prose yet ("confirm triggers enrichment").
// Called from patchFinding after a successful status change; best-effort and
// fully async — triage never blocks on the LLM.
func (s *Server) maybeAutoEnrich(id int64, locale string) {
	saved, _ := s.m.pg.GetFindingEnrichment(id)
	if enrichmentHasProse(saved) {
		return
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil || f == nil {
		return
	}
	s.enrichMu.Lock()
	start := s.enrichJobs[id] == nil || s.enrichJobs[id].Status != "analyzing"
	if start {
		s.enrichJobs[id] = &enrichJob{Status: "analyzing", StartedAt: time.Now()}
	}
	s.enrichMu.Unlock()
	if start {
		go s.runEnrich(id, f, locale, "")
	}
}

// PATCH /api/exploration/findings/{id}/enrichment — human edit of the overlay's
// editable fields (name / target / severity override / status). Blank fields
// preserve existing values. Human entries always mark source=manual and win over
// AI output at report time.
func (s *Server) findingEnrichmentPatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	var body struct {
		Name     string `json:"name"`
		Target   string `json:"target"`
		Severity string `json:"severity"`
		Status   string `json:"status"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, 400, "invalid request body")
		return
	}
	if body.Severity != "" && !db.ValidSeverity(body.Severity) {
		writeErr(w, 400, "bad severity: "+body.Severity)
		return
	}
	if err := s.m.pg.UpdateFindingEnrichmentFields(id, strings.TrimSpace(body.Name),
		strings.TrimSpace(body.Target), strings.TrimSpace(body.Severity), strings.TrimSpace(body.Status)); err != nil {
		writeErr(w, 500, "failed to save: "+err.Error())
		return
	}
	saved, _ := s.m.pg.GetFindingEnrichment(id)
	writeJSON(w, 200, map[string]any{"enrichment": dtoFromEnrichment(saved)})
}
