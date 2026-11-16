package db

// RedDragon reporting data-layer tests (Phase 2A/2B/2C): the enrichment
// overlay, evidence screenshots, the in-situ reproduction column, and the
// report-management stores. DB-backed: skipped when no database is configured.

import (
	"encoding/json"
	"testing"
)

func redragonTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestFindingReproductionRoundTrip(t *testing.T) {
	d := redragonTestDB(t)
	id, err := d.AddFinding(0, 0, "sqli", "SQL injection in login", "high", "summary text", "poc text", "worker-1", nil)
	if err != nil {
		t.Fatalf("AddFinding: %v", err)
	}
	f, err := d.GetFinding(id)
	if err != nil || f == nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if len(f.Reproduction) > 0 {
		t.Fatal("fresh finding must have no reproduction")
	}
	repro := map[string]any{
		"entry_point":   "https://target/login",
		"prerequisites": []string{"valid account"},
		"steps": []map[string]string{{
			"request":  "POST /login HTTP/1.1\nHost: target\n\nusername=admin'--&password=x",
			"response": "HTTP/1.1 200 OK\n\n{\"authenticated\":true}",
			"expected": "authenticated without a password",
			"proves":   "authentication bypass via SQLi",
		}},
		"provenance": "recorded during manual verification in this task",
	}
	raw, _ := json.Marshal(repro)
	if err := d.SetFindingReproduction(id, raw); err != nil {
		t.Fatalf("SetFindingReproduction: %v", err)
	}
	f, _ = d.GetFinding(id)
	if len(f.Reproduction) == 0 {
		t.Fatal("reproduction not persisted")
	}
	var back map[string]any
	if err := json.Unmarshal(f.Reproduction, &back); err != nil {
		t.Fatalf("stored reproduction is not valid JSON: %v", err)
	}
	if back["entry_point"] != "https://target/login" {
		t.Fatalf("entry_point mismatch: %v", back["entry_point"])
	}
	// clearing: empty string must NULL the column
	if err := d.SetFindingReproduction(id, nil); err != nil {
		t.Fatalf("SetFindingReproduction(clear): %v", err)
	}
	f, _ = d.GetFinding(id)
	if len(f.Reproduction) > 0 {
		t.Fatal("reproduction not cleared")
	}
	// invalid JSON is rejected, not stored
	if err := d.SetFindingReproduction(id, json.RawMessage("{not json")); err == nil {
		t.Fatal("invalid JSON must be rejected")
	}
	_, _ = d.DeleteFinding(id)
}

func TestFindingEnrichmentOverlay(t *testing.T) {
	d := redragonTestDB(t)
	id, err := d.AddFinding(0, 0, "xss", "Stored XSS", "medium", "s", "e", "w", nil)
	if err != nil {
		t.Fatalf("AddFinding: %v", err)
	}
	// absent → (nil, nil)
	if e, _ := d.GetFindingEnrichment(id); e != nil {
		t.Fatal("fresh finding must have no enrichment")
	}
	if err := d.UpsertFindingEnrichment(&FindingEnrichment{
		FindingID: id, Name: "Stored XSS in comments", Target: "https://t/c", Module: "comments",
		CVSSScore: 8.1, CVSSVector: "AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H", Source: "ai",
		Description: json.RawMessage(`["a","b"]`), Remediation: json.RawMessage(`["encode output"]`),
	}); err != nil {
		t.Fatalf("UpsertFindingEnrichment: %v", err)
	}
	e, err := d.GetFindingEnrichment(id)
	if err != nil || e == nil || e.Name != "Stored XSS in comments" || e.CVSSScore != 8.1 {
		t.Fatalf("round-trip mismatch: %+v err=%v", e, err)
	}
	// human partial patch: blank fields PRESERVE, non-blank override, source→manual
	if err := d.UpdateFindingEnrichmentFields(id, "", "", "high", "confirmed"); err != nil {
		t.Fatalf("UpdateFindingEnrichmentFields: %v", err)
	}
	e, _ = d.GetFindingEnrichment(id)
	if e.Name != "Stored XSS in comments" { // preserved
		t.Fatalf("blank patch wiped the AI name: %q", e.Name)
	}
	if e.Severity != "high" || e.Status != "confirmed" || e.Source != "manual" {
		t.Fatalf("human patch not applied: %+v", e)
	}
	_, _ = d.DeleteFinding(id)
}

func TestFindingEvidenceCRUD(t *testing.T) {
	d := redragonTestDB(t)
	id, _ := d.AddFinding(0, 0, "cmdi", "Command injection", "critical", "s", "e", "w", nil)
	e1, err := d.CreateFindingEvidence(id, "ev-1.png", "", 1)
	if err != nil {
		t.Fatalf("CreateFindingEvidence: %v", err)
	}
	e2, _ := d.CreateFindingEvidence(id, "ev-2.png", "overview shot", 0)
	if e2.SortOrder <= e1.SortOrder {
		t.Fatalf("sort_order must auto-increment: %d then %d", e1.SortOrder, e2.SortOrder)
	}
	list, err := d.ListFindingEvidence(id)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListFindingEvidence: %v %d", err, len(list))
	}
	// display order: step 0 first, then step 1
	if list[0].StepIndex != 0 || list[1].StepIndex != 1 {
		t.Fatalf("display order wrong: %+v", list)
	}
	if counts := d.CountFindingEvidence([]int64{id, 999999}); counts[id] != 2 {
		t.Fatalf("CountFindingEvidence: %v", counts)
	}
	if err := d.UpdateFindingEvidence(e1.ID, "step 1 proof", 1, 5); err != nil {
		t.Fatalf("UpdateFindingEvidence: %v", err)
	}
	if err := d.DeleteFindingEvidence(e2.ID); err != nil {
		t.Fatalf("DeleteFindingEvidence: %v", err)
	}
	list, _ = d.ListFindingEvidence(id)
	if len(list) != 1 || list[0].Caption != "step 1 proof" {
		t.Fatalf("post-delete state wrong: %+v", list)
	}
	_, _ = d.DeleteFinding(id)
}

func TestReportStoreRoundTrip(t *testing.T) {
	d := redragonTestDB(t)
	// settings default + save
	rs, err := d.GetReportSettings()
	if err != nil || rs.CVSSVersion != "3.1" {
		t.Fatalf("GetReportSettings default: %+v err=%v", rs, err)
	}
	rs.CompanyName = "RedDragon Security"
	rs.Personnel = json.RawMessage(`[{"name":"Alice","role":"Lead","contact":"a@b.c"}]`)
	if err := d.SaveReportSettings(rs); err != nil {
		t.Fatalf("SaveReportSettings: %v", err)
	}
	rs2, _ := d.GetReportSettings()
	if rs2.CompanyName != "RedDragon Security" || len(rs2.Personnel) == 0 {
		t.Fatalf("settings round-trip: %+v", rs2)
	}
	// reports register
	rid, err := d.AddReport("42", "test task", "report.docx", "/tmp/report.docx", 1234, "RedDragon Security")
	if err != nil {
		t.Fatalf("AddReport: %v", err)
	}
	rec, err := d.GetReport(rid)
	if err != nil || rec == nil || rec.TaskID != "42" || rec.Size != 1234 {
		t.Fatalf("GetReport: %+v err=%v", rec, err)
	}
	list, _ := d.ListReports(10)
	if len(list) == 0 {
		t.Fatal("ListReports returned nothing")
	}
	if err := d.DeleteReport(rid); err != nil {
		t.Fatalf("DeleteReport: %v", err)
	}
	if rec, _ := d.GetReport(rid); rec != nil {
		t.Fatal("report not deleted")
	}
	// templates CRUD
	tid, err := d.AddReportTemplate(&ReportTemplate{Name: "T1", CompanyName: "C", Locale: "en-US"})
	if err != nil {
		t.Fatalf("AddReportTemplate: %v", err)
	}
	rt, _ := d.GetReportTemplate(tid)
	if rt == nil || rt.Name != "T1" || rt.Locale != "en-US" {
		t.Fatalf("template round-trip: %+v", rt)
	}
	rt.CompanyName = "C2"
	if err := d.UpdateReportTemplate(rt); err != nil {
		t.Fatalf("UpdateReportTemplate: %v", err)
	}
	if rt, _ := d.GetReportTemplate(tid); rt.CompanyName != "C2" {
		t.Fatal("template update lost")
	}
	if err := d.DeleteReportTemplate(tid); err != nil {
		t.Fatalf("DeleteReportTemplate: %v", err)
	}
}
