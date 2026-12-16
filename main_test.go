package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liquidmonks/cronshift-diff/internal/diff"
)

func TestCLIDemoJSONAndSVG(t *testing.T) {
	tmp := t.TempDir()
	svgFile := filepath.Join(tmp, "demo.svg")

	var out, errBuf bytes.Buffer
	rc := run([]string{"--demo", "--json", "--svg", svgFile}, &out, &errBuf)
	if rc != 2 {
		t.Fatalf("expected exit code 2 for --demo strict tripwire, got %d (stderr: %s)", rc, errBuf.String())
	}

	var rep diff.Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}
	if rep.Summary.Modified != 2 || rep.Summary.Added != 1 || rep.Summary.DSTHazards < 2 || rep.Summary.CollisionGroups != 1 {
		t.Fatalf("unexpected demo summary: %+v", rep.Summary)
	}

	svgData, err := os.ReadFile(svgFile)
	if err != nil {
		t.Fatalf("expected SVG file written: %v", err)
	}
	svgText := string(svgData)
	if !strings.HasPrefix(svgText, "<svg ") || !strings.Contains(svgText, "cronshift-diff v0.1.0") || !strings.Contains(svgText, "COLLISION") {
		t.Fatalf("unexpected SVG contents: %s", svgText)
	}
}

func TestCLIFileDiffPassAndStrictFail(t *testing.T) {
	tmp := t.TempDir()
	oldFile := filepath.Join(tmp, "old.yml")
	newFile := filepath.Join(tmp, "new.yml")

	oldYAML := `name: Sync
on:
  schedule:
    - cron: '10 2 * * *'
`
	newYAML := `name: Sync
on:
  schedule:
    - cron: '25 3 * * *'
`
	if err := os.WriteFile(oldFile, []byte(oldYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newFile, []byte(newYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	// Interleaved flags after positional paths should work cleanly and exit 0 with no hazards.
	rc := run([]string{oldFile, newFile, "--days", "30", "--from", "2026-12-20", "--strict", "--no-color"}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("expected exit 0 for clean +1h15m shift, got %d (stderr: %s)", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "shifted +1h15m") {
		t.Fatalf("expected +1h15m shift in output, got:\n%s", out.String())
	}

	// With --fail-on shift, exit code should be 2.
	out.Reset()
	rcShift := run([]string{oldFile, newFile, "--days", "30", "--fail-on", "shift", "--no-color"}, &out, &errBuf)
	if rcShift != 2 {
		t.Fatalf("expected exit 2 for --fail-on shift, got %d", rcShift)
	}
}

func TestCLIInvalidCronReturnsExit1(t *testing.T) {
	tmp := t.TempDir()
	f := filepath.Join(tmp, "bad.cron")
	if err := os.WriteFile(f, []byte("99 2 * * * /bin/echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	rc := run([]string{f, f}, &out, &errBuf)
	if rc != 1 {
		t.Fatalf("expected exit 1 on malformed cron, got %d", rc)
	}
}
