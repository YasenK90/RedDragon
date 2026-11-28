package server

// Deliverable-grade report pipeline (ported from AntiFox under AGPL-3.0 and
// adapted to ARTEX's findings-table model): async DOCX/Markdown generation
// layered on top of the existing Markdown quick-view. POST /generate kicks off
// generation, GET /status polls, GET /download serves the finished file. All
// per-task, in-memory; a panic in the builder can't wedge the job.
//
// Anti-fabrication rules carry over unchanged: the worker's in-situ structured
// reproduction (findings.reproduction) is authoritative and rendered verbatim;
// the AI writes prose only and is told to return "test_process":[]; every AI
// failure falls back to deterministic skeleton prose.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/report"
)

type reportJob struct {
	Status    string    `json:"status"` // generating | done | failed
	Filename  string    `json:"filename,omitempty"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"started_at"`
	path      string    // absolute path (not serialized)
}

// reportLLMConfig resolves the report-role LLM config: the "reporter" agent's
// bound profile when one is set, else the globally active profile. nil = no
// usable profile — generation still succeeds with skeleton prose.
func (s *Server) reportLLMConfig() *agent.Config {
	if id := s.effectiveProfileForAgent("reporter", nil); id != nil {
		if p, err := s.m.pg.ProfileByID(*id); err == nil && p != nil {
			return reportConfigFromProfile(p)
		}
	}
	if p, err := s.m.pg.ActiveProfile(); err == nil && p != nil {
		return reportConfigFromProfile(p)
	}
	return nil
}

func reportConfigFromProfile(p *db.LLMProfile) *agent.Config {
	cfg := agent.ConfigFrom(p.Format, p.Model, p.BaseURL, p.APIKey, p.Proxy)
	cfg.RatePerSecond, cfg.RatePerMinute = p.RatePerSecond, p.RatePerMinute
	cfg.ReasoningEffort = p.ReasoningEffort
	return &cfg
}

// POST /api/report/generate?task=&format=docx|md&locale=&template_id=&finding_ids=
func (s *Server) generateReport(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	s.reportMu.Lock()
	if j := s.reportJobs[t.ID]; j != nil && j.Status == "generating" {
		snap := *j // copy under lock; the goroutine mutates *j concurrently
		s.reportMu.Unlock()
		writeJSON(w, 200, snap)
		return
	}
	job := &reportJob{Status: "generating", StartedAt: time.Now()}
	s.reportJobs[t.ID] = job
	snap := *job
	s.reportMu.Unlock()

	in := s.buildReportInput(t, r.URL.Query())
	taskID := t.ID
	taskDesc := t.Description
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format"))) // ""/docx | md
	go func() {
		// A panic in the builder must not leave the job stuck in "generating" forever.
		defer func() {
			if rec := recover(); rec != nil {
				s.reportMu.Lock()
				job.Status = "failed"
				job.Error = fmt.Sprintf("report generation panic: %v", rec)
				s.reportMu.Unlock()
			}
		}()
		var outPath string
		var err error
		if format == "md" || format == "markdown" {
			outPath, err = report.GenerateMarkdownFile(s.ctx, s.m.pg, in, filepath.Join(s.dataDir, "reports"), taskID)
		} else {
			outPath, err = report.GenerateDocx(s.ctx, s.m.pg, in, filepath.Join(s.dataDir, "reports"), taskID)
		}
		s.reportMu.Lock()
		if err != nil {
			job.Status = "failed"
			job.Error = err.Error()
			s.reportMu.Unlock()
			return
		}
		job.Status = "done"
		job.path = outPath
		job.Filename = filepath.Base(outPath)
		s.reportMu.Unlock()
		// persist to the reports list (report management page)
		var size int64
		if fi, e := os.Stat(outPath); e == nil {
			size = fi.Size()
		}
		_, _ = s.m.pg.AddReport(taskID, taskDesc, filepath.Base(outPath), outPath, size, in.CompanyName)
	}()
	writeJSON(w, 202, snap)
}

// GET /api/report/status?task= — poll async generation state.
func (s *Server) reportStatus(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	s.reportMu.Lock()
	job := s.reportJobs[t.ID]
	if job == nil {
		s.reportMu.Unlock()
		writeJSON(w, 200, map[string]any{"status": "idle"})
		return
	}
	snap := *job // copy under lock; the goroutine may be mutating *job
	s.reportMu.Unlock()
	writeJSON(w, 200, snap)
}

// GET /api/report/download?task= — stream the finished report.
func (s *Server) downloadReport(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no such task")
		return
	}
	s.reportMu.Lock()
	job := s.reportJobs[t.ID]
	var status, path, filename string
	if job != nil {
		status, path, filename = job.Status, job.path, job.Filename
	}
	s.reportMu.Unlock()
	if job == nil || status != "done" || path == "" {
		writeErr(w, 404, "report not generated yet")
		return
	}
	w.Header().Set("Content-Type", reportContentType(path))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	http.ServeFile(w, r, path)
}

// reportContentType gives the download MIME by extension (.docx / .md / .zip).
func reportContentType(path string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(path), ".zip"):
		return "application/zip"
	case strings.HasSuffix(strings.ToLower(path), ".md"):
		return "text/markdown; charset=utf-8"
	default:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
}

// reportableStatuses is the triage-state set a report includes by default:
// findings a human (or the retester) has triaged as real. pending/in_progress
// are untriaged work-in-progress; false_positive/ignored/duplicate are
// explicitly excluded.
var reportableStatuses = map[string]bool{
	db.FindingConfirmed:    true,
	db.FindingResolved:     true,
	db.FindingFixed:        true,
	db.FindingRiskAccepted: true,
}

// buildReportInput flattens the task's triaged findings + org-level report
// settings into the report input, with optional query overrides for the cover
// metadata and finding subset.
func (s *Server) buildReportInput(t *Task, q map[string][]string) *report.GenInput {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	// Optional named template: preset cover/org metadata + default language.
	var tmpl *db.ReportTemplate
	if tid, _ := strconv.ParseInt(get("template_id"), 10, 64); tid > 0 {
		tmpl, _ = s.m.pg.GetReportTemplate(tid)
	}
	locale := get("locale") // "" | zh-CN | zh-TW | en-US
	if locale == "" && tmpl != nil {
		locale = tmpl.Locale
	}
	// Only reuse the persisted (Chinese) enrichment for zh-CN reports; for zh-TW/
	// en-US we regenerate per-finding so the whole report is in the target language.
	reuseEnrichment := locale == "" || strings.EqualFold(locale, "zh-CN")
	// Optional subset: ?finding_ids=12,15,18 selects specific findings.
	idFilter := parseInt64Set(get("finding_ids"))
	all := get("all") == "1" // include untriaged findings too

	fs, _, err := s.m.pg.ListFindingsPage(db.FindingFilter{TaskID: t.ID, Sort: "severity"}, 1, 1000)
	if err != nil {
		fs = nil
	}
	findings := make([]report.FindingInput, 0, len(fs))
	for _, f := range fs {
		if idFilter != nil && !idFilter[f.ID] {
			continue
		}
		if idFilter == nil && !all && !reportableStatuses[f.Status] {
			continue
		}
		// Detail fetch: reproduction (verbatim in-situ record) and the full
		// report markdown live only on the row, not in list queries.
		fi := report.FindingInput{
			FindingID:    f.ID, // RedDragon keys evidence/enrichment on the finding id
			VulnClass:    f.VulnClass,
			Severity:     f.Severity,
			Summary:      f.Summary,
			PoC:          f.Evidence,
			CreatedAt:    f.CreatedAt,
			Reproduction: f.Reproduction,
		}
		if full, err := s.m.pg.GetFinding(f.ID); err == nil && full != nil {
			fi.Reproduction = full.Reproduction
			// Ground the AI prose in the finding's OWN recorded content (evidence
			// markdown + detailed report) — real recorded material, never invented.
			fi.Transcript = strings.TrimSpace(strings.Join([]string{full.Report, full.Evidence}, "\n\n"))
			if len([]rune(fi.Transcript)) > 40000 {
				fi.Transcript = string([]rune(fi.Transcript)[:40000])
			}
		}
		// Reuse persisted enrichment (from the findings page "AI analysis") so the
		// report is consistent with what the user reviewed and skips a redundant
		// LLM call.
		if enr, _ := s.m.pg.GetFindingEnrichment(f.ID); enr != nil {
			if reuseEnrichment {
				fi.Enrichment = reportEnrichmentFromDB(enr)
			}
			if strings.TrimSpace(enr.Severity) != "" {
				fi.Severity = enr.Severity // honor human severity override (language-agnostic)
			}
		}
		findings = append(findings, fi)
	}
	counts := map[string]int{}
	if a := s.m.Assets(); a != nil {
		if taskID, convErr := strconv.ParseInt(t.ID, 10, 64); convErr == nil {
			if c, err := a.CountsByTypeForTask(taskID); err == nil {
				counts = c
			}
		} else if c, err := a.CountsByType(); err == nil {
			counts = c
		}
	}
	// Cover project name uses the SHORT task name, never the whole description —
	// a target list pasted into the description would otherwise blow up the cover.
	// The full description feeds the AI narrative via Scope instead.
	project := defaultStrSrv(t.Name, "Penetration Testing Project")
	if len([]rune(project)) > 40 {
		project = "Penetration Testing Project"
	}

	// Resolve org-level cover metadata. Precedence: explicit query param >
	// selected template > singleton report settings > built-in default.
	rs, _ := s.m.pg.GetReportSettings()
	var personnel []report.PersonInput
	companyName, companyEn, cvss, logoRel := "", "", "3.1", ""
	if rs != nil {
		_ = json.Unmarshal(rs.Personnel, &personnel)
		companyName, companyEn = rs.CompanyName, rs.CompanyNameEn
		cvss = defaultStrSrv(rs.CVSSVersion, "3.1")
		logoRel = rs.LogoPath
	}
	if tmpl != nil {
		if strings.TrimSpace(tmpl.CompanyName) != "" {
			companyName = tmpl.CompanyName
		}
		if strings.TrimSpace(tmpl.CompanyNameEn) != "" {
			companyEn = tmpl.CompanyNameEn
		}
		cvss = defaultStrSrv(tmpl.CVSSVersion, cvss)
		if strings.TrimSpace(tmpl.LogoPath) != "" {
			logoRel = tmpl.LogoPath
		}
		var tp []report.PersonInput
		if json.Unmarshal(tmpl.Personnel, &tp) == nil && len(tp) > 0 {
			personnel = tp
		}
	}
	logoPath := ""
	if strings.TrimSpace(logoRel) != "" {
		logoPath = filepath.Join(s.dataDir, logoRel) // stored relative → absolute for python
	}
	return &report.GenInput{
		CompanyName:   defaultStrSrv(get("company"), companyName),
		CompanyNameEn: companyEn,
		ClientName:    get("client"),
		ProjectName:   defaultStrSrv(get("project"), project),
		Scope:         strings.TrimSpace(t.Description), // full scope → AI narrative context, not the cover
		ReportTitle:   get("title"),                     // empty → BuildDoc applies a locale-aware default
		Version:       defaultStrSrv(get("version"), "V1.0"),
		Locale:        defaultStrSrv(locale, "zh-CN"),
		CVSSVersion:   cvss,
		LogoPath:      logoPath,
		Personnel:     personnel,
		Findings:      findings,
		AssetCounts:   counts,
		SkillDir:      s.skillDir,
		DataDir:       s.dataDir, // redacts internal scratch paths from client deliverables
		LLM:           s.reportLLMConfig(),
	}
}

func defaultStrSrv(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

// parseInt64Set parses "12,15,18" into a set. Returns nil when empty so callers
// treat "no filter" as "all findings".
func parseInt64Set(csv string) map[int64]bool {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return nil
	}
	set := map[int64]bool{}
	for _, p := range strings.Split(csv, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			set[id] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}
