package server

// Finding evidence screenshot upload/serve/manage (RedDragon Phase 2B, ported
// from AntiFox under AGPL-3.0). Files live under
// dataDir/report_assets/evidence/<finding_id>/; the findings page loads images
// via /api/exploration/findings/{id}/evidence/{file} (JWT-authenticated, same
// as the logo); reports embed them by disk path.
//
// Security baseline (this is a security platform — an upload endpoint must not
// become a malware entry point):
//   - never trust extension/client MIME: sniff the content, decode to verify it
//     is a real image, then RE-ENCODE (stripping appended/embedded payloads,
//     EXIF, polyglots) into a clean png/jpg on disk;
//   - decompression-bomb guard: DecodeConfig size checks before a full decode;
//   - serving forces X-Content-Type-Options: nosniff + a fixed image
//     Content-Type + inline, so stored XSS is impossible even if the file on
//     disk is tampered with.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif" // register the gif decoder
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/report"
)

const (
	evidenceMaxBytes  = 16 << 20   // 16 MB per image
	evidenceMaxPixels = 50_000_000 // 50 MP cap (decompression-bomb guard)
	evidenceMaxDim    = 20000
)

// sanitizeImage validates the image by content and re-encodes it; only
// png/jpeg/gif are accepted, output is normalized to png (or jpg).
func sanitizeImage(raw []byte) (out []byte, ext string, err error) {
	ct := http.DetectContentType(raw)
	switch ct {
	case "image/png", "image/jpeg", "image/gif":
	default:
		return nil, "", fmt.Errorf("only png/jpg/gif images are supported (detected %s)", ct)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("not a valid image")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > evidenceMaxDim || cfg.Height > evidenceMaxDim ||
		cfg.Width*cfg.Height > evidenceMaxPixels {
		return nil, "", fmt.Errorf("image dimensions exceed the limit")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("image decode failed")
	}
	var buf bytes.Buffer
	if ct == "image/jpeg" {
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, "", fmt.Errorf("image processing failed")
		}
		return buf.Bytes(), ".jpg", nil
	}
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", fmt.Errorf("image processing failed")
	}
	return buf.Bytes(), ".png", nil
}

// evidenceDir returns the evidence file directory for one finding (absolute).
func (s *Server) evidenceDir(findingID int64) string {
	return filepath.Join(s.dataDir, "report_assets", "evidence", strconv.FormatInt(findingID, 10))
}

// evidenceURL builds the frontend's image URL for one evidence file.
func evidenceURL(findingID int64, filename string) string {
	return fmt.Sprintf("/api/exploration/findings/%d/evidence/%s", findingID, filename)
}

// POST /api/exploration/findings/{id}/evidence — multipart "file" + optional caption / step_index.
func (s *Server) uploadFindingEvidence(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	findingID, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	if err := r.ParseMultipartForm(16 << 20); err != nil { // 16 MB
		writeErr(w, 400, "failed to parse upload")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "missing file")
		return
	}
	defer file.Close()
	// Read into memory (capped) → content-level validation + re-encode; the
	// extension and the client MIME are never trusted.
	raw, err := io.ReadAll(io.LimitReader(file, evidenceMaxBytes+1))
	if err != nil {
		writeErr(w, 400, "failed to read file")
		return
	}
	if len(raw) > evidenceMaxBytes {
		writeErr(w, 400, "image too large (16 MB max)")
		return
	}
	clean, ext, err := sanitizeImage(raw)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	dir := s.evidenceDir(findingID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, 500, "failed to create directory")
		return
	}
	name := fmt.Sprintf("ev-%d%s", time.Now().UnixNano(), ext)
	if err := os.WriteFile(filepath.Join(dir, name), clean, 0o644); err != nil {
		writeErr(w, 500, "failed to write file")
		return
	}
	caption := strings.TrimSpace(r.FormValue("caption"))
	stepIndex, _ := strconv.Atoi(r.FormValue("step_index"))
	if caption == "" {
		// Auto-caption: derive one from the agent-recorded reproduction step text
		// (editable, no extra LLM call).
		caption = s.deriveEvidenceCaption(findingID, stepIndex)
	}
	ev, err := pg.CreateFindingEvidence(findingID, name, caption, stepIndex)
	if err != nil {
		_ = os.Remove(filepath.Join(dir, name)) // roll back the file write
		writeErr(w, 500, "failed to save: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"evidence": ev, "url": evidenceURL(findingID, name)})
}

// deriveEvidenceCaption builds a default figure caption for an evidence shot
// from the agent-written reproduction step it belongs to ("Step N: what this
// step proves") — generated from text the agent already recorded, no LLM call,
// still human-editable. Returns "" for step 0 (overview) or unknown steps.
func (s *Server) deriveEvidenceCaption(findingID int64, stepIndex int) string {
	if stepIndex <= 0 || s.m == nil || s.m.pg == nil {
		return ""
	}
	f, err := s.m.pg.GetFinding(findingID)
	if err != nil || f == nil || len(f.Reproduction) == 0 {
		return ""
	}
	var rp report.Reproduction
	if json.Unmarshal(f.Reproduction, &rp) != nil || stepIndex > len(rp.Steps) {
		return ""
	}
	st := rp.Steps[stepIndex-1]
	text := strings.TrimSpace(st.Proves)
	if text == "" {
		text = strings.TrimSpace(st.Expected)
	}
	if text == "" {
		return ""
	}
	text = strings.SplitN(text, "\n", 2)[0] // one line, suited to a thumbnail caption
	return clipUTF8(fmt.Sprintf("Step %d: %s", stepIndex, text), 120)
}

// GET /api/exploration/findings/{id}/evidence — list a finding's evidence (with URLs).
func (s *Server) listFindingEvidence(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	findingID, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	list, err := pg.ListFindingEvidence(findingID)
	if err != nil {
		writeErr(w, 500, "failed to load evidence")
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, e := range list {
		out = append(out, map[string]any{"evidence": e, "url": evidenceURL(e.FindingID, e.Filename)})
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

// PATCH /api/exploration/findings/{id}/evidence/{eid} — edit caption / step / order.
func (s *Server) updateFindingEvidence(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	eid, ok := pathInt(r, "eid")
	if !ok {
		writeErr(w, 400, "bad evidence id")
		return
	}
	var req struct {
		Caption   string `json:"caption"`
		StepIndex int    `json:"step_index"`
		SortOrder int    `json:"sort_order"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, "invalid request body")
		return
	}
	if err := pg.UpdateFindingEvidence(eid, req.Caption, req.StepIndex, req.SortOrder); err != nil {
		writeErr(w, 500, "failed to save: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// DELETE /api/exploration/findings/{id}/evidence/{eid} — delete the record + the file.
func (s *Server) deleteFindingEvidence(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	eid, ok := pathInt(r, "eid")
	if !ok {
		writeErr(w, 400, "bad evidence id")
		return
	}
	ev, err := pg.GetFindingEvidence(eid)
	if err != nil {
		writeErr(w, 404, "evidence not found")
		return
	}
	if err := pg.DeleteFindingEvidence(eid); err != nil {
		writeErr(w, 500, "failed to delete: "+err.Error())
		return
	}
	_ = os.Remove(filepath.Join(s.evidenceDir(ev.FindingID), filepath.Base(ev.Filename)))
	writeJSON(w, 200, map[string]any{"deleted": eid})
}

// GET /api/exploration/findings/{id}/evidence/{file} — serve an evidence image
// (base name only, no traversal; fixed image Content-Type + nosniff + inline).
func (s *Server) serveFindingEvidence(w http.ResponseWriter, r *http.Request) {
	findingID, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad finding id")
		return
	}
	file := filepath.Base(r.PathValue("file"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch strings.ToLower(filepath.Ext(file)) {
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	case ".jpg", ".jpeg":
		w.Header().Set("Content-Type", "image/jpeg")
	default:
		writeErr(w, 404, "not found")
		return
	}
	w.Header().Set("Content-Disposition", "inline")
	http.ServeFile(w, r, filepath.Join(s.evidenceDir(findingID), file))
}
