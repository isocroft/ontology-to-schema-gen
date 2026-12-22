package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fleet = "../examples/fleet-management-ontology"

func generated(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	var out bytes.Buffer
	err := run(append([]string{"-output", dir}, args...), &out)

	var names []string
	filepath.WalkDir(dir, func(path string, entry os.DirEntry, _ error) error {
		if !entry.IsDir() {
			name, _ := filepath.Rel(dir, path)
			names = append(names, filepath.ToSlash(name))
		}
		return nil
	})
	return strings.Join(names, " "), out.String(), err
}

func TestDialectFlags(t *testing.T) {
	for args, want := range map[string]string{
		"":                     "openapi.yaml",
		"-sql":                 "mysql.sql openapi.yaml postgres.sql sqlite.sql",
		"-postgres":            "openapi.yaml postgres.sql",
		"-sql -mysql":          "mysql.sql openapi.yaml",
		"-openapi=false -lean": "lean/Ontology.lean",
		"-dump-model -strict":  "ontology-model.json openapi.yaml",
	} {
		got, _, err := generated(t, append([]string{"-input", fleet}, strings.Fields(args)...)...)
		if err != nil || got != want {
			t.Errorf("%q: got %q (%v), want %q", args, got, err, want)
		}
	}
}

func TestContradictionStopsTheRun(t *testing.T) {
	input := filepath.Join(t.TempDir(), "in")
	if err := os.CopyFS(input, os.DirFS(fleet)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(input, "behaviours", "write_off_tricycle.yml")
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, bytes.Replace(data, []byte("state != in_service"), []byte("state != retired"), 1), 0o644); err != nil {
		t.Fatal(err)
	}

	files, out, err := generated(t, "-input", input, "-sql")
	if err == nil || files != "" {
		t.Errorf("got files %q and error %v", files, err)
	}
	if !strings.Contains(out, "counterexample: {capacity_kg=1, condition=operable, state=in_service") {
		t.Errorf("no counterexample in %q", out)
	}
}

func TestStrayArgumentIsRefused(t *testing.T) {
	if _, _, err := generated(t, "-input", fleet, "-sql", "true", "-mysql"); err == nil {
		t.Error("`-sql true` must be refused")
	}
}
