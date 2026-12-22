package verifier

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
)

/*!
  @INFO:

  Checks the specification against itself, before any code exists.

  Every combination of enum values, booleans, nulls and "interesting"
  numbers (the ones in the rules, plus their neighbours) is tried. This is
  quick and gives a readable counterexample. It can not prove that a rule
  holds for ALL numbers; that is what the generated Lean file is for.
*/

// @HINT: Above this many combinations a fixed-seed random sample is used.
const maxCases = 200_000

type Finding struct {
	Subject string
	Problem string
	Example string
}

func (f Finding) String() string {
	if f.Example == "" {
		return fmt.Sprintf("%s: %s", f.Subject, f.Problem)
	}
	return fmt.Sprintf("%s: %s\n    counterexample: %s", f.Subject, f.Problem, f.Example)
}

type Witness struct {
	State map[string]any
	Input map[string]any
}

type Report struct {
	Checks   int
	Sampled  bool
	Findings []Finding

	// @HINT: Per behaviour name: a case in which the behaviour can really run.
	Witnesses map[string]Witness
	// @HINT: Per entity name: a state that satisfies every invariant.
	ValidStates map[string]map[string]any
}

type checker struct {
	o      *ontology.Ontology
	report *Report
}

func Check(o *ontology.Ontology) *Report {
	c := &checker{o: o, report: &Report{
		Witnesses:   make(map[string]Witness),
		ValidStates: make(map[string]map[string]any),
	}}

	for _, name := range o.SpecifiedEntities() {
		c.checkEntity(name)
	}
	for _, b := range o.Behaviours {
		c.checkExamples(b)
		c.checkBehaviour(b)
	}
	return c.report
}

func (c *checker) fail(subject, problem, example string) {
	c.report.Findings = append(c.report.Findings, Finding{subject, problem, example})
}

func (c *checker) checkEntity(name string) {
	c.report.Checks++

	var rules []ontology.Rule
	rules = append(rules, c.o.Invariants(name)...)
	fields := c.o.StateFields(name)

	var fallback map[string]any
	c.enumerate(fields, nil, c.values(fields, nil, rules), func(state, _ map[string]any) bool {
		if brokenRule(rules, ontology.Bindings{ontology.ScopeCurrent: state}) != "" {
			return true
		}
		if !fits(fields, state) {
			if fallback == nil {
				fallback = clone(state)
			}
			return true
		}
		c.report.ValidStates[name] = clone(state)
		return false
	})
	if _, found := c.report.ValidStates[name]; !found && fallback != nil {
		c.report.ValidStates[name] = fallback
	}

	if _, found := c.report.ValidStates[name]; !found {
		c.fail(name, "the invariants contradict each other; no state satisfies all of them", "")
	}
}

func (c *checker) checkExamples(b *ontology.Behaviour) {
	fields := c.o.StateFields(b.Entity)

	for _, example := range b.Examples {
		c.report.Checks++
		subject := fmt.Sprintf("%s, example '%s'", b.Name, example.Name)

		state := clone(example.Given)
		if b.Kind == ontology.BehaviourUpdate {
			missing := ""
			for _, field := range fields {
				if _, set := state[field.Name]; !set {
					if !field.Type.Nullable {
						missing = field.Name
						break
					}
					state[field.Name] = nil
				}
			}
			if missing != "" {
				c.fail(subject, fmt.Sprintf("'given' has no value for '%s'", missing), "")
				continue
			}
			if rule := brokenRule(c.o.Invariants(b.Entity), ontology.Bindings{ontology.ScopeCurrent: state}); rule != "" {
				c.fail(subject, fmt.Sprintf("'given' already breaks invariant '%s'", rule), "")
				continue
			}
		}

		rejectedBy := brokenRule(b.Requires, before(state, example.Input))
		if example.Rejected {
			if rejectedBy == "" {
				c.fail(subject, "should be rejected, but every 'requires' rule holds", describe(state, example.Input))
			}
			continue
		}
		if rejectedBy != "" {
			c.fail(subject, fmt.Sprintf("should succeed, but 'requires' rule '%s' does not hold", rejectedBy), describe(state, example.Input))
			continue
		}

		next := c.Step(b, state, example.Input)
		for _, name := range ontology.SortedKeys(example.Then) {
			if next[name] != example.Then[name] {
				c.fail(subject, fmt.Sprintf("expected %s = %s but the effects give %s",
					name, show(example.Then[name]), show(next[name])), "")
			}
		}
	}
}

// @HINT: Applies the effects of a behaviour to a state.
func (c *checker) Step(b *ontology.Behaviour, state, input map[string]any) map[string]any {
	next := clone(state)
	bindings := ontology.Bindings{ontology.ScopeOld: state, ontology.ScopeInput: input}
	for _, effect := range c.o.StateEffects(b) {
		next[effect.Property] = effect.Value.Resolve(bindings)
	}
	return next
}

func (c *checker) checkBehaviour(b *ontology.Behaviour) {
	invariants := c.o.Invariants(b.Entity)
	lifecycle := c.o.Lifecycle(b.Entity)

	var fields []ontology.ModelField
	if b.Kind == ontology.BehaviourUpdate {
		fields = c.o.StateFields(b.Entity)
	}
	input := c.o.InputFields(b)

	var rules []ontology.Rule
	rules = append(rules, invariants...)
	rules = append(rules, b.Requires...)
	rules = append(rules, b.Ensures...)

	// @HINT: One counterexample per kind of problem is enough.
	reported := make(map[string]bool)
	report := func(problem, example string) {
		if !reported[problem] {
			reported[problem] = true
			c.fail(b.Name, problem, example)
		}
	}

	c.report.Checks += 1 + len(invariants) + len(b.Ensures)
	if lifecycle != nil {
		c.report.Checks++
	}
	if b.Idempotent {
		c.report.Checks++
	}
	c.report.Checks += len(c.o.Immutable(b.Entity))

	// @HINT: A witness that the real system would accept is preferred; see `ontology.Limits`.
	var fallback *Witness
	c.enumerate(fields, input, c.values(fields, input, rules), func(state, in map[string]any) bool {
		if b.Kind == ontology.BehaviourUpdate &&
			brokenRule(invariants, ontology.Bindings{ontology.ScopeCurrent: state}) != "" {
			return true
		}
		if brokenRule(b.Requires, before(state, in)) != "" {
			return true
		}

		if _, found := c.report.Witnesses[b.Name]; !found {
			witness := Witness{State: clone(state), Input: clone(in)}
			if fits(fields, state) && fits(input, in) {
				c.report.Witnesses[b.Name] = witness
			} else if fallback == nil {
				fallback = &witness
			}
		}

		next := c.Step(b, state, in)
		change := describe(state, in) + " -> " + describe(next, nil)

		for _, rule := range invariants {
			if !rule.Expr.Holds(ontology.Bindings{ontology.ScopeCurrent: next}) {
				report(fmt.Sprintf("breaks invariant '%s' (%s)", rule.Name, rule.Source), change)
			}
		}
		for _, rule := range b.Ensures {
			if !rule.Expr.Holds(ontology.Bindings{
				ontology.ScopeCurrent: next, ontology.ScopeOld: state, ontology.ScopeInput: in,
			}) {
				report(fmt.Sprintf("does not ensure '%s' (%s)", rule.Name, rule.Source), change)
			}
		}

		if lifecycle != nil {
			to := next[lifecycle.Property].(string)
			if b.Kind == ontology.BehaviourCreate {
				if to != lifecycle.Initial {
					report(fmt.Sprintf("creates %s in state '%s' but the lifecycle starts at '%s'", b.Entity, to, lifecycle.Initial), "")
				}
			} else if from := state[lifecycle.Property].(string); !lifecycle.Allows(from, to) {
				report(fmt.Sprintf("moves '%s' from '%s' to '%s', which the lifecycle does not allow", lifecycle.Property, from, to), change)
			}
		}

		if b.Kind == ontology.BehaviourUpdate {
			for _, name := range c.o.Immutable(b.Entity) {
				if state[name] != next[name] {
					report(fmt.Sprintf("changes '%s', which is immutable", name), change)
				}
			}
		}

		if b.Idempotent {
			if rule := brokenRule(b.Requires, before(next, in)); rule != "" {
				report(fmt.Sprintf("is marked idempotent, but a retry is refused by 'requires' rule '%s'", rule), change)
			} else if again := c.Step(b, next, in); !equal(again, next) {
				report("is marked idempotent, but a retry changes the state again", change)
			}
		}
		return true
	})

	if _, found := c.report.Witnesses[b.Name]; !found && fallback != nil {
		c.report.Witnesses[b.Name] = *fallback
	}
	if _, found := c.report.Witnesses[b.Name]; !found {
		c.fail(b.Name, "can never run: no valid state satisfies its 'requires' rules", "")
	}
}

// @HINT: Whether every value is one that the real system accepts.
func fits(fields []ontology.ModelField, values map[string]any) bool {
	for _, field := range fields {
		if !field.Limits.Allows(values[field.Name]) {
			return false
		}
	}
	return true
}

func before(state, input map[string]any) ontology.Bindings {
	return ontology.Bindings{ontology.ScopeCurrent: state, ontology.ScopeInput: input}
}

// @HINT: Name of the first rule that does not hold, or "".
func brokenRule(rules []ontology.Rule, bindings ontology.Bindings) string {
	for _, rule := range rules {
		if !rule.Expr.Holds(bindings) {
			return rule.Name
		}
	}
	return ""
}

// @HINT: Candidate values for every field and input.
func (c *checker) values(fields, input []ontology.ModelField, rules []ontology.Rule) [][]any {
	numbers := map[float64]bool{0: true, 1: true}
	texts := map[string]bool{"a": true, "b": true}

	for _, rule := range rules {
		rule.Expr.Walk(func(e *ontology.Expr) {
			if e.Kind != ontology.ExprLiteral {
				return
			}
			switch value := e.Value.(type) {
			case float64:
				numbers[value-1], numbers[value], numbers[value+1] = true, true, true
			case string:
				if e.Type.Kind == ontology.KindText {
					texts[value] = true
				}
			}
		})
	}

	var sortedNumbers []float64
	for number := range numbers {
		sortedNumbers = append(sortedNumbers, number)
	}
	sort.Float64s(sortedNumbers)

	var all [][]any
	for _, field := range append(append([]ontology.ModelField{}, fields...), input...) {
		var options []any
		if field.Type.Nullable {
			options = append(options, nil)
		}
		switch field.Type.Kind {
		case ontology.KindEnum:
			for _, value := range c.o.Enums[field.Type.Enum].Values {
				options = append(options, value)
			}
		case ontology.KindBool:
			options = append(options, false, true)
		case ontology.KindNumber:
			for _, number := range sortedNumbers {
				options = append(options, number)
			}
			// @HINT: The edges of what the real system accepts are worth trying too.
			for _, edge := range []*float64{field.Limits.Min, field.Limits.Max} {
				if edge != nil && !numbers[*edge] {
					options = append(options, *edge)
				}
			}
		case ontology.KindInstant:
			options = append(options, 0.0, 1.0, 2.0)
		case ontology.KindText:
			for _, text := range ontology.SortedKeys(texts) {
				options = append(options, text)
			}
			if sample := field.Limits.Sample; sample != "" && !texts[sample] {
				options = append(options, sample)
			}
		default:
			options = append(options, "{}")
		}
		all = append(all, options)
	}
	return all
}

// @HINT: Calls `visit` for each combination until it returns `false`.
func (c *checker) enumerate(fields, input []ontology.ModelField, options [][]any, visit func(state, input map[string]any) bool) {
	total := 1
	for _, choices := range options {
		if total *= len(choices); total > maxCases {
			total = maxCases + 1
			break
		}
	}

	names := append(append([]ontology.ModelField{}, fields...), input...)
	pick := make([]int, len(options))
	assign := func() bool {
		state, in := make(map[string]any), make(map[string]any)
		for i, field := range names {
			if i < len(fields) {
				state[field.Name] = options[i][pick[i]]
			} else {
				in[field.Name] = options[i][pick[i]]
			}
		}
		return visit(state, in)
	}

	if total > maxCases {
		c.report.Sampled = true
		random := rand.New(rand.NewSource(1))
		for n := 0; n < maxCases; n++ {
			for i := range pick {
				pick[i] = random.Intn(len(options[i]))
			}
			if !assign() {
				return
			}
		}
		return
	}

	for {
		if !assign() {
			return
		}
		i := len(pick) - 1
		for ; i >= 0; i-- {
			if pick[i]++; pick[i] < len(options[i]) {
				break
			}
			pick[i] = 0
		}
		if i < 0 {
			return
		}
	}
}

func clone(values map[string]any) map[string]any {
	result := make(map[string]any, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func equal(a, b map[string]any) bool {
	for key := range a {
		if a[key] != b[key] {
			return false
		}
	}
	return true
}

func show(value any) string {
	if value == nil {
		return "null"
	}
	return fmt.Sprint(value)
}

func describe(state, input map[string]any) string {
	var parts []string
	for _, name := range ontology.SortedKeys(state) {
		parts = append(parts, name+"="+show(state[name]))
	}
	for _, name := range ontology.SortedKeys(input) {
		parts = append(parts, "input."+name+"="+show(input[name]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}
