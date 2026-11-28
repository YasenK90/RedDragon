package report

// End-to-end test of the deterministic docx pipeline (Go assembly → embedded
// python-docx renderer). Skipped when no python with python-docx is on PATH —
// run with the project venv activated (or PATH=<venv>/bin:$PATH) to exercise it.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pythonDocxAvailable() bool {
	for _, py := range []string{"python3", "python"} {
		if p, err := exec.LookPath(py); err == nil {
			if exec.Command(p, "-c", "import docx").Run() == nil {
				return true
			}
		}
	}
	return false
}

func TestGenerateDocxEndToEnd(t *testing.T) {
	if !pythonDocxAvailable() {
		t.Skip("no python3 with python-docx on PATH — activate the project venv to run this test")
	}
	workDir := t.TempDir()
	in := &GenInput{
		CompanyName: "RedDragon Security",
		ClientName:  "Test Client",
		ProjectName: "Test Engagement",
		Scope:       "https://target.example.com",
		Locale:      "en-US",
		Findings: []FindingInput{
			{
				FindingID:    1,
				VulnClass:    "sql-injection",
				Severity:     "high",
				Summary:      "Authentication bypass in the login form.",
				PoC:          "POST /login HTTP/1.1\nHost: target\n\nusername=admin'--&password=x",
				Reproduction: []byte(`{"entry_point":"https://target.example.com/login","prerequisites":["valid account"],"steps":[{"request":"POST /login HTTP/1.1\nHost: target\n\nusername=admin'--&password=x","response":"HTTP/1.1 200 OK\n\n{\"authenticated\":true}","expected":"authenticated without password","proves":"auth bypass"}],"provenance":"recorded in-task"}`),
			},
		},
		LLM: nil, // skeleton-only: AI narrative is optional by design
	}
	out, err := GenerateDocx(context.Background(), nil, in, workDir, "e2e")
	if err != nil {
		t.Fatalf("GenerateDocx: %v", err)
	}
	fi, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat output: %v", err)
	}
	if fi.Size() < 5000 { // a real docx with a cover page, TOC and tables is tens of KB
		t.Fatalf("docx suspiciously small: %d bytes", fi.Size())
	}
	if !strings.HasSuffix(out, ".docx") {
		t.Fatalf("expected .docx output, got %s", out)
	}
	// The docx must open as a zip (python-docx output is an OOXML package).
	if data, err := os.ReadFile(out); err != nil || !strings.HasPrefix(string(data[:2]), "PK") {
		t.Fatalf("output is not a zip package: %v", err)
	}
	_ = filepath.Base(out)
}
