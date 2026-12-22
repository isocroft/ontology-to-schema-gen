package generator

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
	"github.com/isocroft/ontology-to-schema-gen/verifier"
)

const leanPrelude = `/-
  @INFO: Generated from the ontology. Do not edit; change the ontology and generate again.

  Check it with:  lean Ontology.lean   (Lean 4, no other libraries needed)

  No output means every theorem below is proven, for ALL states and inputs.
  An error names the behaviour and the rule that do not fit together.

  @NOTE: This proves that the SPECIFICATION is consistent. Whether the
  software follows the specification is what the generated tests are for.
-/

set_option linter.unusedVariables false
set_option maxHeartbeats 1000000

namespace Ontology

/-- @HINT: An ordering with null (none) is always false. -/
def optLt : Option Int → Option Int → Prop
  | some a, some b => a < b
  | _, _ => False

def optLe : Option Int → Option Int → Prop
  | some a, some b => a ≤ b
  | _, _ => False
`

type leanWriter struct {
	strings.Builder
	o      *ontology.Ontology
	report *verifier.Report
	places int // @HINT: Decimal places; numbers are counted in units of 10^-places.
}

func GenerateLean(o *ontology.Ontology, report *verifier.Report) string {
	w := &leanWriter{o: o, report: report}
	w.places = w.decimalPlaces()

	prelude := leanPrelude
	if w.places > 0 {
		prelude = strings.Replace(prelude, "\n-/", fmt.Sprintf(
			"\n\n  @NOTE: Lean core has no decimals, so numbers are whole units of 10^-%d (1 is written as %s).\n-/",
			w.places, w.number(1)), 1)
	}
	w.WriteString(prelude)

	entities := o.SpecifiedEntities()

	enums := make(map[string]bool)
	mention := func(fields []ontology.ModelField) {
		for _, field := range fields {
			if field.Type.Kind == ontology.KindEnum {
				enums[field.Type.Enum] = true
			}
		}
	}
	for _, name := range entities {
		mention(o.StateFields(name))
		for _, b := range o.BehavioursOf(name) {
			mention(o.InputFields(b))
		}
	}
	for _, name := range ontology.SortedKeys(enums) {
		fmt.Fprintf(w, "\ninductive %s where\n", leanName(name))
		for _, value := range o.Enums[name].Values {
			fmt.Fprintf(w, "  | %s\n", leanName(value))
		}
		w.WriteString("deriving DecidableEq, Repr\n")
	}

	for _, name := range entities {
		w.entity(name)
	}

	w.WriteString("\nend Ontology\n")
	return w.String()
}

var (
	leanPlain    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	leanReserved = map[string]bool{
		"abbrev": true, "at": true, "axiom": true, "by": true, "calc": true, "class": true, "def": true,
		"deriving": true, "do": true, "else": true, "end": true, "example": true, "exists": true, "export": true,
		"extends": true, "for": true, "from": true, "fun": true, "have": true, "if": true, "import": true,
		"in": true, "inductive": true, "infix": true, "instance": true, "let": true, "local": true, "macro": true,
		"match": true, "mutual": true, "namespace": true, "noncomputable": true, "notation": true, "open": true,
		"opaque": true, "partial": true, "postfix": true, "prefix": true, "private": true, "protected": true,
		"return": true, "scoped": true, "section": true, "set_option": true, "show": true, "structure": true,
		"suffices": true, "syntax": true, "then": true, "theorem": true, "universe": true, "unsafe": true,
		"variable": true, "where": true, "with": true, "true": true, "false": true, "_": true,
	}
)

func leanName(name string) string {
	if leanPlain.MatchString(name) && !leanReserved[name] {
		return name
	}
	return "«" + strings.NewReplacer("«", "", "»", "").Replace(name) + "»"
}

func (w *leanWriter) decimalPlaces() int {
	places := 0
	note := func(e *ontology.Expr) {
		if number, isNumber := e.Value.(float64); isNumber && e.Kind == ontology.ExprLiteral {
			text := strconv.FormatFloat(number, 'f', -1, 64)
			if dot := strings.IndexByte(text, '.'); dot >= 0 {
				places = max(places, len(text)-dot-1)
			}
		}
	}
	for _, rule := range allRules(w.o) {
		rule.Expr.Walk(note)
	}
	for _, b := range w.o.Behaviours {
		for _, effect := range w.o.StateEffects(b) {
			effect.Value.Walk(note)
		}
	}
	// @NOTE: Example values come from the edges of the limits, e.g. `MAX: 100.5`.
	values := []map[string]any{}
	for _, state := range w.report.ValidStates {
		values = append(values, state)
	}
	for _, witness := range w.report.Witnesses {
		values = append(values, witness.State, witness.Input)
	}
	for _, group := range values {
		for _, value := range group {
			if number, isNumber := value.(float64); isNumber {
				note(&ontology.Expr{Kind: ontology.ExprLiteral, Value: number})
			}
		}
	}
	for _, name := range w.o.SpecifiedEntities() {
		for _, field := range w.o.StateFields(name) {
			if value, exists := w.o.Entities[name].Property(field.Name).Constraint(ontology.ConstraintPrecision); exists {
				_, scale, _ := ontology.ParsePrecision(value)
				places = max(places, scale)
			}
		}
	}
	return places
}

func (w *leanWriter) number(value float64) string {
	exact, _ := new(big.Rat).SetString(strconv.FormatFloat(value, 'f', -1, 64))
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(w.places)), nil)
	exact.Mul(exact, new(big.Rat).SetInt(scale))
	return "(" + exact.RatString() + " : Int)"
}

func leanType(t ontology.FieldType) string {
	name := map[ontology.TypeKind]string{
		ontology.KindEnum:    leanName(t.Enum),
		ontology.KindBool:    "Bool",
		ontology.KindNumber:  "Int",
		ontology.KindInstant: "Int",
		ontology.KindText:    "String",
		ontology.KindOpaque:  "Unit",
	}[t.Kind]
	if t.Nullable {
		return "Option " + name
	}
	return name
}

func (w *leanWriter) literal(value any, t ontology.FieldType) string {
	if value == nil {
		return "none"
	}
	text := ""
	switch {
	case t.Kind == ontology.KindOpaque:
		text = "()"
	case t.Kind == ontology.KindEnum:
		text = leanName(t.Enum) + "." + leanName(value.(string))
	case t.Kind == ontology.KindBool:
		text = strconv.FormatBool(value.(bool))
	case t.Kind == ontology.KindText:
		text = strconv.Quote(value.(string))
	default:
		text = w.number(value.(float64))
	}
	if t.Nullable {
		return "(some " + text + ")"
	}
	return text
}

func (w *leanWriter) operand(e *ontology.Expr, optional bool) string {
	text := ""
	if e.Kind == ontology.ExprLiteral {
		if e.Value == nil {
			return "none"
		}
		plain := e.Type
		plain.Nullable = false
		text = w.literal(e.Value, plain)
	} else {
		object := map[ontology.Scope]string{
			ontology.ScopeCurrent: "s", ontology.ScopeOld: "old", ontology.ScopeInput: "input",
		}[e.Scope]
		text = object + "." + leanName(e.Field)
		if e.Type.Nullable {
			return text
		}
	}
	if optional {
		return "(some " + text + ")"
	}
	return text
}

func (w *leanWriter) rule(e *ontology.Expr) string {
	switch e.Kind {
	case ontology.ExprAnd, ontology.ExprOr:
		word := " ∧ "
		if e.Kind == ontology.ExprOr {
			word = " ∨ "
		}
		parts := make([]string, 0, len(e.Args))
		for _, arg := range e.Args {
			parts = append(parts, w.rule(arg))
		}
		return "(" + strings.Join(parts, word) + ")"
	case ontology.ExprNot:
		return "¬(" + w.rule(e.Args[0]) + ")"
	case ontology.ExprIsNull:
		if !e.Args[0].Type.Nullable {
			return "False"
		}
		return "(" + w.operand(e.Args[0], true) + " = none)"
	}

	optional := e.Args[0].Type.Nullable || e.Args[1].Type.Nullable
	left, right := w.operand(e.Args[0], optional), w.operand(e.Args[1], optional)

	switch e.Op {
	case "==":
		return "(" + left + " = " + right + ")"
	case "!=":
		return "(" + left + " ≠ " + right + ")"
	}
	op := e.Op
	if op == ">" || op == ">=" {
		left, right, op = right, left, map[string]string{">": "<", ">=": "<="}[op]
	}
	if optional {
		return map[string]string{"<": "optLt", "<=": "optLe"}[op] + " " + left + " " + right
	}
	return "(" + left + " " + map[string]string{"<": "<", "<=": "≤"}[op] + " " + right + ")"
}

func (w *leanWriter) structure(name string, fields []ontology.ModelField) {
	fmt.Fprintf(w, "\nstructure %s where\n", name)
	for _, field := range fields {
		fmt.Fprintf(w, "  %s : %s\n", leanName(field.Name), leanType(field.Type))
	}
	w.WriteString("deriving DecidableEq, Repr\n")
}

func (w *leanWriter) conjunction(rules []string) string {
	if len(rules) == 0 {
		return "True"
	}
	return strings.Join(rules, " ∧\n  ")
}

func (w *leanWriter) constructor(fields []ontology.ModelField, values map[string]any) string {
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		parts = append(parts, w.literal(values[field.Name], field.Type))
	}
	return "⟨" + strings.Join(parts, ", ") + "⟩"
}

// @HINT: Takes a structure apart; fields in `chosen` also into each enum value, boolean and null.
func (w *leanWriter) split(variable string, fields []ontology.ModelField, chosen map[string]bool) string {
	patterns := make([]string, 0, len(fields))
	for _, field := range fields {
		pattern := "_"
		if !chosen[variable+"."+field.Name] {
			patterns = append(patterns, pattern)
			continue
		}
		choices := 0
		switch field.Type.Kind {
		case ontology.KindEnum:
			choices = len(w.o.Enums[field.Type.Enum].Values)
		case ontology.KindBool:
			choices = 2
		}
		if choices > 1 {
			pattern = "(" + strings.TrimSuffix(strings.Repeat("_ | ", choices), " | ") + ")"
		} else if choices == 1 {
			pattern = "⟨⟩"
		}
		if field.Type.Nullable {
			pattern = "(_ | " + pattern + ")"
		}
		patterns = append(patterns, pattern)
	}
	return "rcases " + variable + " with ⟨" + strings.Join(patterns, ", ") + "⟩"
}

func (w *leanWriter) entity(name string) {
	o := w.o
	entity := leanName(name)
	fields := o.StateFields(name)
	invariants := o.Invariants(name)
	lifecycle := o.Lifecycle(name)

	fmt.Fprintf(w, "\n/-! ## %s -/\n", name)
	w.structure(entity, fields)
	fmt.Fprintf(w, "\nnamespace %s\n", entity)

	definitions := []string{"Valid", "optLt", "optLe"}
	var names []string
	for _, rule := range invariants {
		definition := "inv_" + rule.Name
		names = append(names, definition+" s")
		definitions = append(definitions, definition)
		fmt.Fprintf(w, "\n/-- %s -/\ndef %s (s : %s) : Prop :=\n  %s\n", leanComment(rule.Source), definition, entity, w.rule(rule.Expr))
	}
	fmt.Fprintf(w, "\n/-- Every invariant of %s. -/\ndef Valid (s : %s) : Prop :=\n  %s\n", name, entity, w.conjunction(names))

	if state, found := w.report.ValidStates[name]; found {
		w.tactic("by_invariants", "the invariants of "+name+" contradict each other", definitions)
		fmt.Fprintf(w, "\n/-- The invariants do not contradict each other. -/\ntheorem valid_state_exists : ∃ s : %s, Valid s :=\n  ⟨%s, by %s⟩\n",
			entity, w.constructor(fields, state), "by_invariants")
	}

	if lifecycle != nil {
		enum := leanName(o.Entities[name].Property(lifecycle.Property).Type)
		steps := []string{"a = b"}
		for _, transition := range lifecycle.Transitions {
			for _, to := range transition.To {
				steps = append(steps, fmt.Sprintf("(a = .%s ∧ b = .%s)", leanName(transition.From), leanName(to)))
			}
		}
		definitions = append(definitions, "CanMove")
		fmt.Fprintf(w, "\n/-- The lifecycle of `%s`. -/\ndef CanMove (a b : %s) : Prop :=\n  %s\n",
			lifecycle.Property, enum, strings.Join(steps, " ∨\n  "))
	}

	behaviours := o.BehavioursOf(name)
	for _, b := range behaviours {
		w.behaviour(b, entity, fields, definitions)
	}

	w.reachability(name, entity, behaviours)
	fmt.Fprintf(w, "\nend %s\n", entity)
}

/*
!

	@HINT:

	Writes a tactic that unfolds the given definitions and finishes the goal.
	`omega` decides what is left over about numbers and moments.
*/
func (w *leanWriter) tactic(name, failure string, definitions []string) {
	list := strings.Join(definitions, ", ")
	fmt.Fprintf(w, `
local macro "%s" : tactic => `+"`"+`(tactic| first
  | (simp_all [%s] <;> omega)
  | (simp [%s] at * <;> omega)
  | fail %q)
`, name, list, list, failure)
}

func currentField(name string) *ontology.Expr {
	return &ontology.Expr{Kind: ontology.ExprField, Field: name}
}

func oldField(name string) *ontology.Expr {
	return &ontology.Expr{Kind: ontology.ExprField, Scope: ontology.ScopeOld, Field: name}
}

// @HINT: The fields (before the step) that decide whether a claim about the new state holds.
func (w *leanWriter) fieldsAfter(b *ontology.Behaviour, claims ...*ontology.Expr) map[string]bool {
	about := make(map[string]bool)
	for _, claim := range claims {
		claim.Walk(func(e *ontology.Expr) {
			if e.Kind != ontology.ExprField {
				return
			}
			if effect := b.Effect(e.Field); e.Scope == ontology.ScopeCurrent && effect != nil {
				e = effect.Value
				if e.Kind != ontology.ExprField {
					return
				}
			}
			if e.Scope == ontology.ScopeInput {
				about["input."+e.Field] = true
			} else {
				about["s."+e.Field] = true
			}
		})
	}
	return about
}

// @HINT: Adds the fields that share a rule with the given ones, directly or in steps.
func (w *leanWriter) connected(b *ontology.Behaviour, about map[string]bool) map[string]bool {
	result := make(map[string]bool)
	for name := range about {
		result[name] = true
	}

	var groups []map[string]bool
	for _, rules := range [][]ontology.Rule{w.o.Invariants(b.Entity), b.Requires} {
		for _, rule := range rules {
			group := make(map[string]bool)
			rule.Expr.Walk(func(e *ontology.Expr) {
				if e.Kind == ontology.ExprField {
					group[map[bool]string{true: "input.", false: "s."}[e.Scope == ontology.ScopeInput]+e.Field] = true
				}
			})
			groups = append(groups, group)
		}
	}

	for grown := true; grown; {
		grown = false
		for _, group := range groups {
			touches := false
			for name := range group {
				touches = touches || result[name]
			}
			for name := range group {
				if touches && !result[name] {
					result[name], grown = true, true
				}
			}
		}
	}
	return result
}

func (w *leanWriter) everything(fields, input []ontology.ModelField) map[string]bool {
	all := make(map[string]bool)
	for _, field := range fields {
		all["s."+field.Name] = true
	}
	for _, field := range input {
		all["input."+field.Name] = true
	}
	return all
}

func leanComment(text string) string {
	return strings.NewReplacer("-/", "- /", "/-", "/ -").Replace(text)
}

func (w *leanWriter) behaviour(b *ontology.Behaviour, entity string, fields []ontology.ModelField, definitions []string) {
	name := leanName(b.Name)
	input := w.o.InputFields(b)
	update := b.Kind == ontology.BehaviourUpdate

	fmt.Fprintf(w, "\n/-! ### %s -/\n\nnamespace %s\n", b.Name, name)

	// @HINT: Parameters and arguments that every definition and theorem below shares.
	var parameters, arguments []string
	if update {
		parameters = append(parameters, "(s : "+entity+")")
		arguments = append(arguments, "s")
	}
	if len(input) > 0 {
		w.structure("Input", input)
		parameters = append(parameters, "(input : Input)")
		arguments = append(arguments, "input")
	}
	binders := strings.Join(parameters, " ")
	if binders != "" {
		binders = " " + binders
	}
	apply := func(function string) string {
		if len(arguments) == 0 {
			return function
		}
		return "(" + function + " " + strings.Join(arguments, " ") + ")"
	}

	var requires []string
	for _, rule := range b.Requires {
		requires = append(requires, w.rule(rule.Expr))
	}
	fmt.Fprintf(w, "\n/-- When it may run. -/\ndef Allowed%s : Prop :=\n  %s\n", binders, w.conjunction(requires))

	var effects []string
	for _, effect := range w.o.StateEffects(b) {
		target := w.o.EntityFieldType(w.o.Entities[b.Entity], w.o.Entities[b.Entity].Property(effect.Property))
		value := *effect.Value
		if value.Scope == ontology.ScopeOld {
			value.Scope = ontology.ScopeCurrent // @HINT: `step` calls the old state `s`.
		}
		effects = append(effects, leanName(effect.Property)+" := "+w.operand(&value, target.Nullable))
	}
	body := "{ " + strings.Join(effects, ", ") + " }"
	if update {
		body = "{ s with " + strings.Join(effects, ", ") + " }"
		if len(effects) == 0 {
			body = "s"
		} else if len(effects) == len(fields) {
			// @INFO: `s with` has nothing left to copy.
			body = "{ " + strings.Join(effects, ", ") + " }"
		}
	}
	fmt.Fprintf(w, "\n/-- What it changes. -/\ndef step%s : %s :=\n  %s\n", binders, entity, body)

	w.tactic("by_rules", b.Name+": this does not follow from the specification", append(append([]string{}, definitions...), "Allowed", "step"))

	hypotheses := " (allowed : " + strings.Trim(apply("Allowed"), "()") + ")"
	if update {
		hypotheses = " (valid : Valid s)" + hypotheses
	}

	/*!
	  @HINT:

	  Splitting every field makes thousands of cases, and most claims need
	  none of that. So a proof splits nothing at first, then the fields that
	  the claim is about, then the ones connected to those by a rule.
	*/
	theorem := func(comment, title, claim string, about map[string]bool) {
		fmt.Fprintf(w, "\n/-- %s -/\ntheorem %s%s%s :\n    %s := by\n", leanComment(comment), title, binders, hypotheses, claim)

		var attempts []string
		for _, chosen := range []map[string]bool{{}, about, w.connected(b, about), w.everything(fields, input)} {
			var tactics []string
			if update {
				tactics = append(tactics, w.split("s", fields, chosen))
			}
			if len(input) > 0 {
				tactics = append(tactics, w.split("input", input, chosen))
			}
			attempt := strings.Join(append(tactics, "by_rules"), " <;> ")
			if len(attempts) == 0 || attempts[len(attempts)-1] != attempt {
				attempts = append(attempts, attempt)
			}
		}
		if len(attempts) == 1 {
			fmt.Fprintf(w, "  %s\n", attempts[0])
			return
		}
		fmt.Fprintf(w, "  first\n  | (%s)\n", strings.Join(attempts, ")\n  | ("))
	}

	if witness, found := w.report.Witnesses[b.Name]; found {
		var quantifiers, values []string
		if update {
			quantifiers = append(quantifiers, "(s : "+entity+")")
			values = append(values, w.constructor(fields, witness.State))
		}
		if len(input) > 0 {
			quantifiers = append(quantifiers, "(input : Input)")
			values = append(values, w.constructor(input, witness.Input))
		}
		claim := strings.Trim(apply("Allowed"), "()")
		if update {
			claim = "Valid s ∧ " + claim
		}
		if len(quantifiers) == 0 {
			fmt.Fprintf(w, "\n/-- It can really run, so the theorems below are not empty promises. -/\ntheorem can_run : %s := by\n  %s\n", claim, "by_rules")
		} else {
			fmt.Fprintf(w, "\n/-- It can really run, so the theorems below are not empty promises. -/\ntheorem can_run : ∃ %s, %s :=\n  ⟨%s, by %s⟩\n",
				strings.Join(quantifiers, " "), claim, strings.Join(values, ", "), "by_rules")
		}
	}

	var preserved []string
	for _, rule := range w.o.Invariants(b.Entity) {
		theorem("Keeps the invariant: "+rule.Source, "keeps_"+rule.Name, "inv_"+rule.Name+" "+apply("step"), w.fieldsAfter(b, rule.Expr))
		argument := strings.Join(append(append([]string{}, arguments...), map[bool]string{true: "valid allowed", false: "allowed"}[update]), " ")
		preserved = append(preserved, "keeps_"+rule.Name+" "+argument)
	}
	proof := "trivial"
	if len(preserved) == 1 {
		proof = preserved[0]
	} else if len(preserved) > 1 {
		proof = "⟨" + strings.Join(preserved, ", ") + "⟩"
	}
	fmt.Fprintf(w, "\n/-- Keeps every invariant. -/\ntheorem keeps_valid%s%s :\n    Valid %s :=\n  %s\n", binders, hypotheses, apply("step"), proof)

	for _, rule := range b.Ensures {
		// @HINT: In `ensures`, a bare field is the new state and `old.` the previous one.
		claim := fmt.Sprintf("let old := %s; let s := %s; %s", map[bool]string{true: "s", false: "()"}[update], strings.Trim(apply("step"), "()"), w.rule(rule.Expr))
		theorem("Ensures: "+rule.Source, "ensures_"+rule.Name, claim, w.fieldsAfter(b, rule.Expr))
	}

	if l := w.o.Lifecycle(b.Entity); l != nil {
		property := leanName(l.Property)
		enum := leanName(w.o.Entities[b.Entity].Property(l.Property).Type)
		if update {
			theorem("Follows the lifecycle.", "follows_lifecycle", fmt.Sprintf("CanMove s.%s %s.%s", property, apply("step"), property), w.fieldsAfter(b, currentField(l.Property), oldField(l.Property)))
		} else {
			theorem("Starts at the beginning of the lifecycle.", "starts_lifecycle", fmt.Sprintf("%s.%s = %s.%s", apply("step"), property, enum, leanName(l.Initial)), w.fieldsAfter(b, currentField(l.Property)))
		}
	}

	if update {
		for _, field := range w.o.Immutable(b.Entity) {
			theorem("Never changes `"+field+"`.", "never_changes_"+ontology.NormalizeIdentifier(field),
				fmt.Sprintf("%s.%s = s.%s", apply("step"), leanName(field), leanName(field)), w.fieldsAfter(b, currentField(field), oldField(field)))
		}
	}

	if b.Idempotent {
		var about []*ontology.Expr
		for _, rule := range b.Requires {
			about = append(about, rule.Expr)
		}
		for _, effect := range w.o.StateEffects(b) {
			about = append(about, currentField(effect.Property))
		}
		again := strings.Join(append([]string{apply("step")}, arguments[1:]...), " ")
		theorem("A retry is accepted and changes nothing.", "safe_to_retry",
			fmt.Sprintf("Allowed %s ∧ step %s = %s", again, again, strings.Trim(apply("step"), "()")), w.fieldsAfter(b, about...))
	}

	fmt.Fprintf(w, "\nend %s\n", name)
}

// @HINT: The main result: whatever happens, in whatever order, the entity stays valid.
func (w *leanWriter) reachability(name, entity string, behaviours []*ontology.Behaviour) {
	creates := false
	for _, b := range behaviours {
		creates = creates || b.Kind == ontology.BehaviourCreate
	}
	if !creates {
		return
	}

	var constructors, cases []string
	for _, b := range behaviours {
		behaviour := leanName(b.Name)
		update := b.Kind == ontology.BehaviourUpdate

		var binders, arguments []string
		if update {
			binders = append(binders, "(s : "+entity+")")
			arguments = append(arguments, "s")
		}
		if len(w.o.InputFields(b)) > 0 {
			binders = append(binders, "(input : "+behaviour+".Input)")
			arguments = append(arguments, "input")
		}
		prefix := ""
		if len(binders) > 0 {
			prefix = " " + strings.Join(binders, " ")
		}
		allowed := strings.Join(append([]string{behaviour + ".Allowed"}, arguments...), " ")
		step := strings.Join(append([]string{behaviour + ".step"}, arguments...), " ")

		premise, pattern, proof := "", arguments, []string{behaviour + ".keeps_valid"}
		if update {
			premise = "Reachable s → "
			pattern = append(append([]string{}, arguments...), "_ allowed valid")
			proof = append(append(proof, arguments...), "valid allowed")
		} else {
			pattern = append(append([]string{}, arguments...), "allowed")
			proof = append(append(proof, arguments...), "allowed")
		}
		constructors = append(constructors, fmt.Sprintf("  | %s%s : %s%s → Reachable (%s)", behaviour, prefix, premise, allowed, step))
		cases = append(cases, fmt.Sprintf("  | %s %s => exact %s", behaviour, strings.Join(pattern, " "), strings.Join(proof, " ")))
	}

	fmt.Fprintf(w, "\n/-- The states that %s can get into through its behaviours. -/\ninductive Reachable : %s → Prop where\n%s\n",
		name, entity, strings.Join(constructors, "\n"))
	fmt.Fprintf(w, "\n/-- No sequence of behaviours can ever produce an invalid %s. -/\ntheorem always_valid {s : %s} (h : Reachable s) : Valid s := by\n  induction h with\n%s\n",
		name, entity, strings.Join(cases, "\n"))
}
