package verifier

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
)

const base = `
enum: { name: State, values: [idle, busy, gone] }
---
entity:
  name: Job
  properties:
    state: { type: State, nullable: false }
    size: { type: integer, nullable: false }
---
characteristic:
  entity: Job
  invariants: { positive: size > 0, small_when_busy: state == busy implies size <= 10 }
  lifecycle:
    property: state
    initial: idle
    terminal: [gone]
    transitions: { idle: [busy, gone], busy: [idle] }
  immutable: [size]
---
`

func check(t *testing.T, spec string) *Report {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "all.yml"), []byte(base+spec), 0o644); err != nil {
		t.Fatal(err)
	}
	o, err := ontology.NewYAMLParser().ParseDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Check(o)
}

func TestSoundBehaviourPasses(t *testing.T) {
	report := check(t, `behaviour:
  name: Start
  entity: Job
  requires: [state == idle, size <= 10]
  effects: { state: busy }
  ensures: [size == old.size]
  examples:
    - { name: starts, given: { state: idle, size: 10 }, then: { state: busy } }
    - { name: too big, given: { state: idle, size: 11 }, rejected: true }
`)
	if len(report.Findings) != 0 {
		t.Errorf("unexpected findings %v", report.Findings)
	}
	if _, found := report.Witnesses["Start"]; !found {
		t.Error("no witness")
	}
}

func TestMistakesAreFound(t *testing.T) {
	for spec, message := range map[string]string{
		// @HINT: The limit is 10, so only the neighbour 11 shows the mistake.
		"name: Run, entity: Job, requires: [state == idle, size <= 11], effects: { state: busy }":                                                                      "breaks invariant 'small_when_busy'",
		"name: Run, entity: Job, effects: { state: idle }":                                                                                                             "from 'gone' to 'idle'",
		"name: Run, entity: Job, requires: [state == idle], effects: { size: 5 }":                                                                                      "immutable",
		"name: Run, entity: Job, requires: [state == idle, state == busy], effects: { state: idle }":                                                                   "can never run",
		"name: Run, entity: Job, requires: [state == idle], effects: { state: gone }, idempotent: true":                                                                "a retry is refused",
		"name: Run, entity: Job, requires: [state == idle], effects: { state: gone }, ensures: [state == idle]":                                                        "does not ensure",
		"name: Run, entity: Job, requires: [state == idle], effects: { state: gone }, examples: [{ name: a, given: { state: busy, size: 1 }, then: { state: gone } }]": "should succeed",
		"name: Make, kind: create, entity: Job, input: { n: integer }, effects: { size: input.n }":                                                                     "breaks invariant 'positive'",
	} {
		report := check(t, "behaviour: { "+spec+" }\n")
		text := ""
		for _, finding := range report.Findings {
			text += finding.String() + "\n"
		}
		if !strings.Contains(text, message) {
			t.Errorf("%s:\n  got %q, want %q", spec, text, message)
		}
	}
}

func TestWitnessesFollowTheLimits(t *testing.T) {
	report := check(t, `behaviour:
  name: Make
  kind: create
  entity: Job
  input:
    code: { type: string, constraint: ['REGEX:/^[A-Z]{3}$/'] }
    n: { type: decimal, constraint: ['PRECISION: 4, 2', 'MIN: 2.5'] }
  requires: [input.code != 'a', input.n > 0]
  effects: { size: input.n }
`)
	if len(report.Findings) != 0 {
		t.Fatalf("unexpected findings %v", report.Findings)
	}
	if got := report.Witnesses["Make"].Input; got["code"] != "AAA" || got["n"].(float64) < 2.5 {
		t.Errorf("the witness %v is not something the real system accepts", got)
	}
}
