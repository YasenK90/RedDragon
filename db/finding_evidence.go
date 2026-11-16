package db

// Vulnerability evidence screenshot data layer (ported from AntiFox, AGPL-3.0;
// keyed by findings.id instead of exploration node id to match ARTEX's finding
// model). File bodies live under dataDir/report_assets/evidence/<finding_id>/;
// this table only stores metadata. The findings page, the DOCX/MD reports and
// the Markdown deliverable all share it.

import (
	"strconv"
	"strings"
	"time"
)

type FindingEvidence struct {
	ID        int64     `json:"id"`
	FindingID int64     `json:"finding_id"`
	Filename  string    `json:"filename"`
	Caption   string    `json:"caption"`
	StepIndex int       `json:"step_index"` // reproduction step number (0 = overview/unassigned)
	SortOrder int       `json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateFindingEvidence inserts one evidence record (the file is already on
// disk); sort_order auto-increments per finding.
func (d *DB) CreateFindingEvidence(findingID int64, filename, caption string, stepIndex int) (*FindingEvidence, error) {
	var next int
	_ = d.QueryRow(`SELECT COALESCE(MAX(sort_order),0)+1 FROM finding_evidence WHERE finding_id=$1`, findingID).Scan(&next)
	var e FindingEvidence
	err := d.QueryRow(`
INSERT INTO finding_evidence(finding_id, filename, caption, step_index, sort_order)
VALUES ($1,$2,$3,$4,$5)
RETURNING id, finding_id, filename, caption, step_index, sort_order, created_at`,
		findingID, filename, strings.TrimSpace(caption), stepIndex, next).
		Scan(&e.ID, &e.FindingID, &e.Filename, &e.Caption, &e.StepIndex, &e.SortOrder, &e.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// ListFindingEvidence lists a finding's evidence in display order.
func (d *DB) ListFindingEvidence(findingID int64) ([]FindingEvidence, error) {
	rows, err := d.Query(`
SELECT id, finding_id, filename, caption, step_index, sort_order, created_at
FROM finding_evidence WHERE finding_id=$1 ORDER BY step_index, sort_order, id`, findingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FindingEvidence
	for rows.Next() {
		var e FindingEvidence
		if err := rows.Scan(&e.ID, &e.FindingID, &e.Filename, &e.Caption, &e.StepIndex, &e.SortOrder, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CountFindingEvidence batch-counts evidence screenshots per finding (the
// findings list shows an "N screenshots" badge). Parameterized IN-list.
func (d *DB) CountFindingEvidence(findingIDs []int64) map[int64]int {
	out := map[int64]int{}
	if len(findingIDs) == 0 {
		return out
	}
	parts := make([]string, len(findingIDs))
	args := make([]any, len(findingIDs))
	for i, id := range findingIDs {
		parts[i] = "$" + strconv.Itoa(i+1)
		args[i] = id
	}
	rows, err := d.Query(`SELECT finding_id, count(*) FROM finding_evidence WHERE finding_id IN (`+strings.Join(parts, ",")+`) GROUP BY finding_id`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n int64
		var c int
		if rows.Scan(&n, &c) == nil {
			out[n] = c
		}
	}
	return out
}

// GetFindingEvidence returns one record (deletion needs the filename + ownership check).
func (d *DB) GetFindingEvidence(id int64) (*FindingEvidence, error) {
	var e FindingEvidence
	err := d.QueryRow(`
SELECT id, finding_id, filename, caption, step_index, sort_order, created_at
FROM finding_evidence WHERE id=$1`, id).
		Scan(&e.ID, &e.FindingID, &e.Filename, &e.Caption, &e.StepIndex, &e.SortOrder, &e.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// UpdateFindingEvidence edits the caption / step number / ordering.
func (d *DB) UpdateFindingEvidence(id int64, caption string, stepIndex, sortOrder int) error {
	_, err := d.Exec(`UPDATE finding_evidence SET caption=$1, step_index=$2, sort_order=$3 WHERE id=$4`,
		strings.TrimSpace(caption), stepIndex, sortOrder, id)
	return err
}

// DeleteFindingEvidence removes one record (the caller deletes the file using
// the returned metadata).
func (d *DB) DeleteFindingEvidence(id int64) error {
	_, err := d.Exec(`DELETE FROM finding_evidence WHERE id=$1`, id)
	return err
}
