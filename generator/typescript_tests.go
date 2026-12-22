package generator

import (
	"embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
	"github.com/isocroft/ontology-to-schema-gen/verifier"
)

//go:embed templates
var templates embed.FS

/*
!

	@INFO:

	`model.ts` is generated from the specification. The other files never
	change: they loop over the model, so a new behaviour or invariant is
	tested without anyone writing (or an A.I. inventing) a test for it.
*/
func GenerateTests(o *ontology.Ontology, report *verifier.Report) (map[string]string, error) {
	files := map[string]string{"model.ts": typeScriptModel(o, report)}

	entries, err := templates.ReadDir("templates")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		data, err := templates.ReadFile("templates/" + entry.Name())
		if err != nil {
			return nil, err
		}
		files[strings.TrimSuffix(entry.Name(), ".tmpl")] = string(data)
	}
	return files, nil
}

func js(value any) string {
	var b strings.Builder
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		panic(err) // @NOTE: Only plain values get here.
	}
	return strings.TrimSpace(b.String())
}

var plainKey = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)

func jsKey(name string) string {
	if plainKey.MatchString(name) {
		return name
	}
	return js(name)
}

func jsAccess(object, name string) string {
	if plainKey.MatchString(name) {
		return object + "." + name
	}
	return object + "[" + js(name) + "]"
}

func tsType(t ontology.FieldType) string {
	name := map[ontology.TypeKind]string{
		ontology.KindEnum:    t.Enum,
		ontology.KindBool:    "boolean",
		ontology.KindNumber:  "number",
		ontology.KindInstant: "Instant",
		ontology.KindText:    "string",
		ontology.KindOpaque:  "unknown",
	}[t.Kind]
	if t.Nullable && t.Kind != ontology.KindOpaque {
		name += " | null"
	}
	return name
}

func tsRule(e *ontology.Expr) string {
	switch e.Kind {
	case ontology.ExprAnd, ontology.ExprOr:
		word := " && "
		if e.Kind == ontology.ExprOr {
			word = " || "
		}
		parts := make([]string, 0, len(e.Args))
		for _, arg := range e.Args {
			parts = append(parts, tsRule(arg))
		}
		return "(" + strings.Join(parts, word) + ")"
	case ontology.ExprNot:
		return "!" + tsRule(e.Args[0])
	case ontology.ExprIsNull:
		return "isNull(" + tsOperand(e.Args[0]) + ")"
	}
	name := map[string]string{"==": "eq", "!=": "ne", "<": "lt", "<=": "le", ">": "gt", ">=": "ge"}[e.Op]
	return fmt.Sprintf("%s(%s, %s)", name, tsOperand(e.Args[0]), tsOperand(e.Args[1]))
}

func tsOperand(e *ontology.Expr) string {
	if e.Kind == ontology.ExprLiteral {
		return js(e.Value)
	}
	object := map[ontology.Scope]string{
		ontology.ScopeCurrent: "s", ontology.ScopeOld: "old", ontology.ScopeInput: "input",
	}[e.Scope]
	return jsAccess(object, e.Field)
}

func typeScriptModel(o *ontology.Ontology, report *verifier.Report) string {
	var b strings.Builder

	b.WriteString("// @INFO: Generated from the ontology. Do not edit; change the ontology and generate again.\n")
	b.WriteString("import { eq, ge, gt, isNull, le, lt, ne } from \"./rules\";\n")
	b.WriteString("import type { BehaviourModel, EntityModel, Instant } from \"./rules\";\n\n")

	// @HINT: Only the enums that the state models and inputs mention.
	enums := make(map[string]bool)
	mention := func(fields []ontology.ModelField) {
		for _, field := range fields {
			if field.Type.Kind == ontology.KindEnum {
				enums[field.Type.Enum] = true
			}
		}
	}
	entities := o.SpecifiedEntities()
	for _, name := range entities {
		mention(o.StateFields(name))
	}
	for _, behaviour := range o.Behaviours {
		mention(o.InputFields(behaviour))
	}
	for _, name := range ontology.SortedKeys(enums) {
		values := make([]string, 0, len(o.Enums[name].Values))
		for _, value := range o.Enums[name].Values {
			values = append(values, js(value))
		}
		fmt.Fprintf(&b, "export type %s = %s;\n", name, strings.Join(values, " | "))
	}
	b.WriteString("\n")

	writeInterface := func(name string, fields []ontology.ModelField) {
		if len(fields) == 0 {
			fmt.Fprintf(&b, "export type %s = Record<string, never>;\n\n", name)
			return
		}
		fmt.Fprintf(&b, "export interface %s {\n", name)
		for _, field := range fields {
			fmt.Fprintf(&b, "  %s: %s;\n", jsKey(field.Name), tsType(field.Type))
		}
		b.WriteString("}\n\n")
	}

	writeFields := func(fields []ontology.ModelField) {
		b.WriteString("  fields: [")
		for _, field := range fields {
			var values []string
			if field.Type.Kind == ontology.KindEnum {
				values = o.Enums[field.Type.Enum].Values
			}
			fmt.Fprintf(&b, "\n    { name: %s, kind: %s, nullable: %t", js(field.Name), js(string(field.Type.Kind)), field.Type.Nullable)
			if values != nil {
				fmt.Fprintf(&b, ", values: %s", js(values))
			}
			if !field.Limits.IsEmpty() {
				fmt.Fprintf(&b, ", limits: %s", js(field.Limits))
			}
			b.WriteString(" },")
		}
		if len(fields) > 0 {
			b.WriteString("\n  ")
		}
		b.WriteString("],\n")
	}

	writeRules := func(key, parameters string, rules []ontology.Rule) {
		fmt.Fprintf(&b, "  %s: [", key)
		for _, rule := range rules {
			fmt.Fprintf(&b, "\n    {\n      name: %s,\n      source: %s,\n      holds: (%s) => %s,\n    },",
				js(rule.Name), js(rule.Source), parameters, tsRule(rule.Expr))
		}
		if len(rules) > 0 {
			b.WriteString("\n  ")
		}
		b.WriteString("],\n")
	}

	for _, name := range entities {
		writeInterface(name, o.StateFields(name))

		fmt.Fprintf(&b, "export const %sModel: EntityModel<%s> = {\n", name, name)
		fmt.Fprintf(&b, "  name: %s,\n", js(name))
		writeFields(o.StateFields(name))
		writeRules("invariants", "s", o.Invariants(name))
		if l := o.Lifecycle(name); l != nil {
			transitions := make(map[string][]string)
			for _, transition := range l.Transitions {
				transitions[transition.From] = append([]string{}, transition.To...)
			}
			fmt.Fprintf(&b, "  lifecycle: { property: %s, initial: %s, transitions: %s },\n",
				js(l.Property), js(l.Initial), js(transitions))
		}
		fmt.Fprintf(&b, "  immutable: %s,\n", js(append([]string{}, o.Immutable(name)...)))
		fmt.Fprintf(&b, "  validState: %s,\n", js(report.ValidStates[name]))
		b.WriteString("};\n\n")
	}

	for _, behaviour := range o.Behaviours {
		writeInterface(behaviour.Name+"Input", o.InputFields(behaviour))

		fmt.Fprintf(&b, "export const %s: BehaviourModel<%s, %sInput> = {\n", behaviour.Name, stateType(o, behaviour.Entity), behaviour.Name)
		fmt.Fprintf(&b, "  name: %s,\n  entity: %s,\n  kind: %s,\n", js(behaviour.Name), js(behaviour.Entity), js(string(behaviour.Kind)))
		fmt.Fprintf(&b, "  actors: %s,\n", js(append([]string{}, behaviour.Actors...)))
		if h := behaviour.HTTP; h != nil {
			fmt.Fprintf(&b, "  http: { method: %s, path: %s, success: %d },\n", js(h.Method), js(h.Path), h.Success)
		}
		fmt.Fprintf(&b, "  idempotent: %t,\n", behaviour.Idempotent)
		writeFields(o.InputFields(behaviour))
		writeRules("requires", "s, input", behaviour.Requires)

		if behaviour.Kind == ontology.BehaviourCreate {
			b.WriteString("  step: (_, input) => ({")
		} else {
			b.WriteString("  step: (old, input) => ({ ...old,")
		}
		for i, effect := range o.StateEffects(behaviour) {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, " %s: %s", jsKey(effect.Property), tsOperand(effect.Value))
		}
		b.WriteString(" }),\n")

		writeRules("ensures", "s, old, input", behaviour.Ensures)

		b.WriteString("  examples: [")
		for _, example := range behaviour.Examples {
			given := "null"
			if behaviour.Kind == ontology.BehaviourUpdate {
				complete := make(map[string]any)
				for _, field := range o.StateFields(behaviour.Entity) {
					complete[field.Name] = example.Given[field.Name]
				}
				given = js(complete)
			}
			input := make(map[string]any)
			for _, field := range o.InputFields(behaviour) {
				input[field.Name] = example.Input[field.Name]
			}
			fmt.Fprintf(&b, "\n    { name: %s, given: %s, input: %s, ", js(example.Name), given, js(input))
			if example.Rejected {
				b.WriteString("rejected: true },")
			} else {
				fmt.Fprintf(&b, "then: %s },", js(example.Then))
			}
		}
		if len(behaviour.Examples) > 0 {
			b.WriteString("\n  ")
		}
		b.WriteString("],\n")

		witness := report.Witnesses[behaviour.Name]
		given := "null"
		if behaviour.Kind == ontology.BehaviourUpdate {
			given = js(witness.State)
		}
		fmt.Fprintf(&b, "  witness: { given: %s, input: %s },\n", given, js(witness.Input))
		b.WriteString("};\n\n")
	}

	actors := []string{}
	for _, actor := range o.Actors {
		actors = append(actors, actor.Name)
	}
	fmt.Fprintf(&b, "export const actors: string[] = %s;\n\n", js(actors))

	b.WriteString("// @HINT: The suites loop over these; `any` because every entry has its own state type.\n")
	b.WriteString("export const entities: EntityModel<any>[] = [")
	for i, name := range entities {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(name + "Model")
	}
	b.WriteString("];\n\nexport const behaviours: BehaviourModel<any, any>[] = [\n")
	for _, behaviour := range o.Behaviours {
		b.WriteString("  " + behaviour.Name + ",\n")
	}
	fmt.Fprintf(&b, "];\n\n// @HINT: Numbers next to the limits in the rules; that is where mistakes are made.\nexport const interestingNumbers: number[] = %s;\n", js(interestingNumbers(o)))

	return b.String()
}

// @HINT: A `create` whose entity no rule mentions has nothing to model.
func stateType(o *ontology.Ontology, entity string) string {
	if len(o.StateFields(entity)) == 0 {
		return "Record<string, never>"
	}
	return entity
}

func allRules(o *ontology.Ontology) []ontology.Rule {
	var rules []ontology.Rule
	for _, name := range ontology.SortedKeys(o.Entities) {
		rules = append(rules, o.Invariants(name)...)
	}
	for _, b := range o.Behaviours {
		rules = append(rules, b.Requires...)
		rules = append(rules, b.Ensures...)
	}
	return rules
}

func interestingNumbers(o *ontology.Ontology) []float64 {
	seen := make(map[float64]bool)
	numbers := []float64{}
	add := func(number float64) {
		if !seen[number] {
			seen[number] = true
			numbers = append(numbers, number)
		}
	}
	add(0)
	add(1)
	for _, rule := range allRules(o) {
		rule.Expr.Walk(func(e *ontology.Expr) {
			if number, isNumber := e.Value.(float64); isNumber {
				add(number - 1)
				add(number)
				add(number + 1)
			}
		})
	}
	return numbers
}
