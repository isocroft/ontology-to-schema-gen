package cmd

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/isocroft/ontology-to-schema-gen/generator"
	"github.com/isocroft/ontology-to-schema-gen/ontology"
	"github.com/isocroft/ontology-to-schema-gen/verifier"
)

func Run() error {
	return run(os.Args[1:], os.Stdout)
}

func run(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("ontology-to-schema-gen", flag.ContinueOnError)

	input := flags.String("input", ".", "Directory containing the ontology YAML files")
	output := flags.String("output", "./generated", "Output directory")
	ontologyName := flags.String("name", "", "Schema name (default: the name in the ontology manifest)")

	openapi := flags.Bool("openapi", true, "Generate OpenAPI 3 schema")

	sql := flags.Bool("sql", false, "Generate SQL schemas (all dialects, unless some are picked)")
	postgres := flags.Bool("postgres", false, "Generate PostgreSQL schema")
	sqlite := flags.Bool("sqlite", false, "Generate SQLite schema")
	mysql := flags.Bool("mysql", false, "Generate MySQL schema")

	tests := flags.Bool("tests", false, "Generate unit and property tests from the behaviours (TypeScript)")
	lean := flags.Bool("lean", false, "Generate Lean 4 proofs from the behaviours")

	inferInverses := flags.Bool("infer-inverses", true, "Pair relationships that are written from both sides")
	strict := flags.Bool("strict", false, "Treat warnings as errors")
	showWarnings := flags.Bool("warnings", true, "Display YAML parser warnings")
	dumpModel := flags.Bool("dump-model", false, "Dump the normalized ontology model as JSON")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		// @HINT: `-sql true` (no `=`) stops flag parsing; the rest would be ignored silently.
		return fmt.Errorf("unexpected argument %q; write boolean flags as `-flag` or `-flag=true`", flags.Arg(0))
	}

	parser := ontology.NewYAMLParser()
	parser.InferInverses = *inferInverses

	model, err := parser.ParseDirectory(*input)
	if err != nil {
		return err
	}

	if *showWarnings {
		for _, note := range model.Notes {
			fmt.Fprintf(out, "NOTE: %s\n", note)
		}
		for _, warning := range model.Warnings {
			fmt.Fprintf(out, "WARNING: %s\n", warning)
		}
	}
	if *strict && len(model.Warnings) > 0 {
		return fmt.Errorf("%d warning(s) found while -strict is on", len(model.Warnings))
	}

	// @HINT: A specification that contradicts itself must not become code.
	report := verifier.Check(model)
	if len(report.Findings) > 0 {
		for _, finding := range report.Findings {
			fmt.Fprintf(out, "SPEC ERROR: %s\n", finding)
		}
		return fmt.Errorf("the specification has %d problem(s); nothing was generated", len(report.Findings))
	}
	if report.Checks > 0 {
		how := "every combination of the interesting values was tried"
		if report.Sampled {
			how = "some behaviours have too many combinations, so those were sampled"
		}
		fmt.Fprintf(out, "specification: %d checks passed (%s)\n", report.Checks, how)
	}
	if (*tests || *lean) && len(model.SpecifiedEntities()) == 0 {
		return errors.New("-tests and -lean need at least one 'characteristic' or 'behaviour' in the ontology")
	}

	title := *ontologyName
	if title == "" {
		title = strings.TrimSpace(strings.TrimSuffix(strings.ToLower(model.Name), "ontology"))
	}
	if title == "" {
		title = "MY"
	}

	files := make(map[string]string)

	if *dumpModel {
		data, err := json.MarshalIndent(model, "", "  ")
		if err != nil {
			return fmt.Errorf("making normalized model failed; %w", err)
		}
		files["ontology-model.json"] = string(data) + "\n"
	}

	if *openapi {
		files["openapi.yaml"] = generator.GenerateOpenAPI(title, model)
	}

	allDialects := *sql && !*postgres && !*sqlite && !*mysql
	for dialect, wanted := range map[generator.SQLDialect]bool{
		generator.PostgreSQL: *postgres,
		generator.SQLite:     *sqlite,
		generator.MySQL:      *mysql,
	} {
		if wanted || allDialects {
			files[string(dialect)+".sql"] = generator.GenerateSQL(title, model, dialect)
		}
	}

	if *tests {
		generated, err := generator.GenerateTests(model, report)
		if err != nil {
			return fmt.Errorf("making tests failed; %w", err)
		}
		for name, content := range generated {
			files[filepath.Join("verification", name)] = content
		}
	}

	if *lean {
		files[filepath.Join("lean", "Ontology.lean")] = generator.GenerateLean(model, report)
	}

	for _, name := range ontology.SortedKeys(files) {
		path := filepath.Join(*output, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("creating output directory failed; reason: %w", err)
		}
		if err := os.WriteFile(path, []byte(files[name]), 0o644); err != nil {
			return fmt.Errorf("writing %s failed; %w", path, err)
		}
		fmt.Fprintln(out, "generated:", path)
	}

	return nil
}
