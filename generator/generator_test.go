package generator

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
	"github.com/isocroft/ontology-to-schema-gen/verifier"
)

func load(t *testing.T, dir string) *ontology.Ontology {
	t.Helper()
	o, err := ontology.NewYAMLParser().ParseDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

const (
	fleet = "../examples/fleet-management-ontology"
	edge  = "../testdata/edge-cases"
)

func expectAll(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("missing: %s", part)
		}
	}
}

func TestForeignKeysComeAfterEveryTable(t *testing.T) {
	for _, dialect := range []SQLDialect{PostgreSQL, MySQL} {
		sql := GenerateSQL("fleet", load(t, fleet), dialect)
		if strings.LastIndex(sql, "CREATE TABLE") > strings.Index(sql, "ALTER TABLE") {
			t.Errorf("%s: a table is created after the first ALTER TABLE", dialect)
		}
	}
}

func TestSQL(t *testing.T) {
	expectAll(t, GenerateSQL("fleet", load(t, fleet), PostgreSQL),
		`"starts_at" TIMESTAMPTZ NOT NULL`,
		`"capacity_kg" NUMERIC(10, 2) NOT NULL`,
		`"pickup_location" JSONB`,
		`"state" TEXT NOT NULL DEFAULT 'idle'`,
		`CHECK (NOT (("state" = 'in_service' AND "condition" = 'fully_damaged')))`,
		`ON "assignment" ("utilizes_rider_id") WHERE "ends_at" IS NULL;`,
	)
	expectAll(t, GenerateSQL("edge", load(t, edge), MySQL),
		"`runs_on_http_server_id` BIGINT NOT NULL",
		`'it''s', 'a: b', 'back\\slash'`,
		"GENERATED ALWAYS AS (CASE WHEN",
		"`peers_node_id` BINARY(16) NOT NULL",
	)
	expectAll(t, GenerateSQL("edge", load(t, edge), SQLite), "PRAGMA foreign_keys = ON;", "DEFERRABLE INITIALLY DEFERRED")
}

func TestStoredOnceWhenWrittenFromBothSides(t *testing.T) {
	sql := GenerateSQL("fleet", load(t, fleet), PostgreSQL)
	for _, unwanted := range []string{`"company_owns_tricycle"`, `"rider_operates_tricycle"`, `"utilized_for_trip_id"`, `"operated_by_rider_id"`} {
		if strings.Contains(sql, unwanted) {
			t.Errorf("%s should not exist", unwanted)
		}
	}
}

func TestOpenAPIIsComplete(t *testing.T) {
	for _, dir := range []string{fleet, edge} {
		text := GenerateOpenAPI("test", load(t, dir))
		var document map[string]any
		if err := yaml.Unmarshal([]byte(text), &document); err != nil {
			t.Fatal(err)
		}
		if document["paths"] == nil {
			t.Errorf("%s: no paths", dir)
		}
		schemas := document["components"].(map[string]any)["schemas"].(map[string]any)

		// @HINT: Every `$ref` must point at something.
		var walk func(node any)
		walk = func(node any) {
			switch v := node.(type) {
			case map[string]any:
				if ref, isRef := v["$ref"].(string); isRef {
					if len(v) != 1 {
						t.Errorf("%s has siblings, which OpenAPI ignores", ref)
					}
					if name, isSchema := strings.CutPrefix(ref, "#/components/schemas/"); isSchema && schemas[name] == nil {
						t.Errorf("%s points nowhere", ref)
					}
				}
				for _, child := range v {
					walk(child)
				}
			case []any:
				for _, child := range v {
					walk(child)
				}
			}
		}
		walk(document)
	}
}

func TestEnumValuesStayStrings(t *testing.T) {
	var document struct {
		Components struct {
			Schemas map[string]struct {
				Enum []any
			}
		}
	}
	if err := yaml.Unmarshal([]byte(GenerateOpenAPI("edge", load(t, edge))), &document); err != nil {
		t.Fatal(err)
	}
	for _, value := range document.Components.Schemas["Answer"].Enum {
		if _, isString := value.(string); !isString {
			t.Errorf("%v became a %T", value, value)
		}
	}
}

func TestVerificationLayer(t *testing.T) {
	for _, dir := range []string{fleet, edge} {
		o := load(t, dir)
		report := verifier.Check(o)
		if len(report.Findings) > 0 {
			t.Fatalf("%s: %v", dir, report.Findings)
		}

		files, err := GenerateTests(o, report)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"model.ts", "rules.ts", "driver.ts", "unit.test.ts", "property.test.ts", "package.json"} {
			if files[name] == "" {
				t.Errorf("%s: %s is missing", dir, name)
			}
		}

		lean := GenerateLean(o, report)
		if strings.Contains(lean, "sorry") {
			t.Errorf("%s: a proof is left open", dir)
		}
		for _, b := range o.Behaviours {
			expectAll(t, lean, "namespace "+b.Name, "end "+b.Name)
			expectAll(t, files["model.ts"], "export const "+b.Name+":")
		}
	}
	expectAll(t, GenerateLean(load(t, fleet), verifier.Check(load(t, fleet))),
		"theorem always_valid {s : Tricycle}", "theorem always_valid {s : Assignment}", "theorem always_valid {s : Trip}")
}

func TestOutputIsReproducible(t *testing.T) {
	a, b := load(t, fleet), load(t, fleet)
	if GenerateOpenAPI("x", a) != GenerateOpenAPI("x", b) || GenerateSQL("x", a, MySQL) != GenerateSQL("x", b, MySQL) ||
		GenerateLean(a, verifier.Check(a)) != GenerateLean(b, verifier.Check(b)) {
		t.Error("two runs differ")
	}
}
