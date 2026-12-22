package ontology

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// @HINT: Writes one file and parses its directory.
func parse(t *testing.T, content string) (*Ontology, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "all.yml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewYAMLParser().ParseDirectory(dir)
}

func mustParse(t *testing.T, content string) *Ontology {
	t.Helper()
	o, err := parse(t, content)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestConstraintsAsWrittenByPeople(t *testing.T) {
	cases := map[string][]Constraint{
		`[REGEX:/^[a-zA-Z -)(]{2,}$/]`:                   {{"REGEX", `/^[a-zA-Z -)(]{2,}$/`}},
		`[REGEX: /^[A-Z0-9]{17}$/]`:                      {{"REGEX", `/^[A-Z0-9]{17}$/`}},
		`[PRECISION: 10, 2]`:                             {{"PRECISION", "10, 2"}},
		`[PRECISION: 10, 2, MIN: 0] # note [x]`:          {{"PRECISION", "10, 2"}, {"MIN", "0"}},
		`[URI:email]`:                                    {{"URI", "email"}},
		`["REGEX:/^a, b$/", "MAX_LENGTH:9"]`:             {{"REGEX", "/^a, b$/"}, {"MAX_LENGTH", "9"}},
		"[JSON: `{ \"lat\": number, \"lng\": number }`]": {{"JSON", "`{ \"lat\": number, \"lng\": number }`"}},
		`[REGEX:/^it's$/]`:                               {{"REGEX", `/^it's$/`}},
	}
	for source, want := range cases {
		o := mustParse(t, "entity:\n  name: A\n  properties:\n    x:\n      type: string\n      constraint: "+source+"\n")
		got := o.Entities["A"].Properties[0].Constraints
		if len(got) != len(want) {
			t.Fatalf("%s: got %v, want %v", source, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", source, got[i], want[i])
			}
		}
	}
}

func TestConstraintTextInADescriptionIsLeftAlone(t *testing.T) {
	o := mustParse(t, "entity:\n  name: A\n  description: |\n    constraint: [REGEX:/[a]{1,}/]\n  properties:\n    id: uuid\n")
	if got := o.Entities["A"].Description; got != "constraint: [REGEX:/[a]{1,}/]" {
		t.Errorf("description was changed to %q", got)
	}
}

func TestParseShape(t *testing.T) {
	shape, closed, err := ParseShape("`{house:string;tags?:string[];geo:{lat:number,lng:number}`")
	if err != nil {
		t.Fatal(err)
	}
	if closed {
		t.Error("the missing brace was not noticed")
	}
	if len(shape.Fields) != 3 || !shape.Fields[1].Optional || shape.Fields[1].Shape.Type != "array" || len(shape.Fields[2].Shape.Fields) != 2 {
		t.Errorf("unexpected shape: %+v", shape)
	}
	if _, _, err := ParseShape("{a:strin}"); err == nil {
		t.Error("an unknown type must be refused")
	}
}

func TestNormalizeIdentifier(t *testing.T) {
	for source, want := range map[string]string{
		"FleetManager": "fleet_manager", "HTTPServer": "http_server", "license_plate_number": "license_plate_number",
		"first-seen": "first_seen", "hostName": "host_name", "Trip2": "trip2",
	} {
		if got := NormalizeIdentifier(source); got != want {
			t.Errorf("%s: got %s, want %s", source, got, want)
		}
	}
	long := strings.Repeat("a", 80)
	if a, b := NormalizeIdentifier(long+"x"), NormalizeIdentifier(long+"y"); a == b || len(a) > 63 {
		t.Errorf("long names must stay short and distinct: %s, %s", a, b)
	}
}

func TestPropertiesSurviveWithoutRelationships(t *testing.T) {
	o := mustParse(t, "entity:\n  name: A\n  properties:\n    id: uuid\n    x: string\n")
	if got := len(o.Entities["A"].Properties); got != 2 {
		t.Errorf("got %d properties, want 2", got)
	}
}

const pair = `
entity:
  name: Company
  relationships:
    owns: { target: Tricycle, cardinality: many }
    employs: { target: Rider, cardinality: many }
---
entity:
  name: Tricycle
  relationships:
    property_of: { target: Company, cardinality: one }
---
entity:
  name: Rider
  relationships:
    works_for: { target: Company, cardinality: zero..one }
`

func TestBothEndsBecomeOneLink(t *testing.T) {
	o := mustParse(t, pair)
	if len(o.Links) != 2 {
		t.Fatalf("got %d links, want 2", len(o.Links))
	}
	for _, link := range o.Links {
		if link.Kind != ManyToOne || link.Target != "Company" || link.Inverse == "" || link.Nullable != (link.Owner == "Rider") {
			t.Errorf("unexpected link %+v", link)
		}
	}
}

func TestInverseOfNoneKeepsLinksApart(t *testing.T) {
	o := mustParse(t, strings.Replace(pair, "cardinality: one }", "cardinality: one, inverse_of: none }", 1))
	if len(o.Links) != 3 {
		t.Errorf("got %d links, want 3", len(o.Links))
	}
}

func TestInverseOfDecidesWhoHoldsAOneToOneKey(t *testing.T) {
	o := mustParse(t, `
entity: { name: A, relationships: { b: { target: B, cardinality: one } } }
---
entity: { name: B, relationships: { a: { target: A, cardinality: one, inverse_of: b } } }
`)
	if len(o.Links) != 1 || o.Links[0].Owner != "A" || o.Links[0].Kind != OneToOne {
		t.Errorf("unexpected links %+v", o.Links[0])
	}
}

func TestMisspeltTargetIsReportedNotGenerated(t *testing.T) {
	o := mustParse(t, `
entity: { name: Customer, relationships: { submits: { target: DisptachRequest, cardinality: many } } }
---
entity: { name: DispatchRequest }
`)
	if len(o.Links) != 0 {
		t.Errorf("unexpected links %+v", o.Links)
	}
	if text := strings.Join(o.Warnings, "\n"); !strings.Contains(text, "did you mean 'DispatchRequest'?") {
		t.Errorf("no suggestion in %q", text)
	}
}

const machine = `
enum: { name: State, values: [idle, busy] }
---
entity:
  name: Job
  properties:
    state: { type: State, nullable: false }
    size: { type: integer }
    limit: { type: integer }
    note: { type: string }
`

func TestRules(t *testing.T) {
	o := mustParse(t, machine)
	env := Env{ScopeCurrent: o.entityEnv(o.Entities["Job"])}
	state := func(size, limit any) Bindings {
		return Bindings{ScopeCurrent: {"state": "idle", "size": size, "limit": limit, "note": nil}}
	}

	for source, want := range map[string][2]bool{
		// @HINT: First with size=1 and limit=2, then with limit=null.
		"size < limit":                                          {true, false},
		"not (size >= limit)":                                   {true, true},
		"size != limit":                                         {true, true},
		"limit is null or size < limit":                         {true, true},
		"state == idle implies limit is not null":               {true, false},
		"state in [busy] or state not in [busy]":                {true, true},
		"idle == state and note != 'x'":                         {true, true},
		"state == busy and size == 1 or limit == 2":             {true, false},
		"state == busy implies state == idle implies size == 9": {true, true},
	} {
		expr, err := ParseRule(o, env, source)
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]bool{expr.Holds(state(1.0, 2.0)), expr.Holds(state(1.0, nil))}; got != want {
			t.Errorf("%s: got %v, want %v", source, got, want)
		}
	}

	for source, message := range map[string]string{
		"state == bussy":    "did you mean 'busy'",
		"sise > 1":          "did you mean 'size'",
		"size == idle":      "unknown",
		"state > idle":      "ordered",
		"size":              "not a condition",
		"(size > 1":         "missing ')'",
		"size > 1 size > 2": "unexpected",
		"size >":            "missing",
		"1 == 1":            "fixed values",
		"old.size > 1":      "can not be used here",
		"size == 'a'":       "but",
	} {
		if _, err := ParseRule(o, env, source); err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("%s: got error %v, want one with %q", source, err, message)
		}
	}
}

func TestSpecificationMistakesAreRefused(t *testing.T) {
	for content, message := range map[string]string{
		"behaviour: { name: Run, entity: Job, require: [size > 1], effects: { size: 1 } }":                "did you mean 'requires'",
		"behaviour: { name: Run, entity: Jobb, effects: { size: 1 } }":                                    "did you mean 'Job'",
		"behaviour: { name: Run, entity: Job, effects: { state: null } }":                                 "null is not allowed",
		"behaviour: { name: Run, entity: Job, effects: { size: input.n } }":                               "unknown",
		"behaviour: { name: Make, kind: create, entity: Job }":                                            "without a value for 'state'",
		"behaviour: { name: Run, entity: Job, effects: { size: 1 }, http: { method: GET, path: /x } }":    "must be POST",
		"characteristic: { entity: Job, lifecycle: { property: size, initial: idle } }":                   "enum type",
		"characteristic: { entity: Job, lifecycle: { property: state, initial: idel } }":                  "did you mean 'idle'",
		"characteristic: { entity: Job, invariants: { Bad-Name: size > 1 } }":                             "snake_case",
		"characteristic: { entity: Job, uniqueness: { one: { on: [owner] } } }":                           "not a property",
		"behaviour: { name: Run, entity: Job, effects: { size: 1 }, examples: [{ name: a, given: {} }] }": "either what happens",
	} {
		if _, err := parse(t, machine+"---\n"+content+"\n"); err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("%s:\n  got error %v, want one with %q", content, err, message)
		}
	}
}

func TestLimits(t *testing.T) {
	property := func(kind string, constraints ...Constraint) *Property {
		return &Property{Name: "x", Type: kind, Constraints: constraints}
	}

	cases := []struct {
		property *Property
		sample   string
		allowed  []any
		refused  []any
	}{
		{property("string", Constraint{ConstraintRegex, `/^[A-Z0-9]{17}$/`}), "AAAAAAAAAAAAAAAAA", []any{"1HGCR2F83HA000000", nil}, []any{"a", "1hgcr2f83ha000000"}},
		{property("string", Constraint{ConstraintRegex, `/^[a-z]{2}-\d+$/i`}), "aa-1", []any{"Ab-12"}, []any{"ab12"}},
		{property("string", Constraint{ConstraintE164, "phone"}), "+11", []any{"+2348012345678"}, []any{"0801"}},
		{property("string", Constraint{ConstraintURI, "email"}), "a@example.com", []any{"x@y.z"}, []any{"x"}},
		{property("string", Constraint{ConstraintMinLength, "3"}, Constraint{ConstraintMaxLength, "4"}), "aaa", []any{"abcd"}, []any{"ab", "abcde"}},
		{property("double", Constraint{ConstraintPrecision, "4, 2"}), "", []any{99.99, -0.01, 0.0}, []any{100.0, 1.005}},
		{property("decimal", Constraint{ConstraintPrecision, "5, 2"}, Constraint{ConstraintMin, "0"}, Constraint{ConstraintMax, "100.5"}), "", []any{100.5, 0.0}, []any{-0.01, 100.51}},
		{property("integer"), "", []any{3.0}, []any{3.5}},
	}
	for _, c := range cases {
		limits := LimitsOf(c.property)
		if limits.Sample != c.sample {
			t.Errorf("%v: sample %q, want %q", c.property.Constraints, limits.Sample, c.sample)
		}
		for _, value := range c.allowed {
			if !limits.Allows(value) {
				t.Errorf("%v: %v should be allowed", c.property.Constraints, value)
			}
		}
		for _, value := range c.refused {
			if limits.Allows(value) {
				t.Errorf("%v: %v should be refused", c.property.Constraints, value)
			}
		}
	}
}
