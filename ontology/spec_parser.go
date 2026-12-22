package ontology

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type specDocument struct {
	path string
	kind string
	node *yaml.Node
}

var (
	ruleName      = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	behaviourName = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	pathParameter = regexp.MustCompile(`\{([^{}]*)\}`)
)

// @HINT: Characteristics go first; behaviours need to know each lifecycle.
func (p *YAMLParser) parseSpecs(o *Ontology, documents []specDocument) error {
	for _, document := range documents {
		if document.kind != "characteristic" {
			continue
		}
		if err := p.parseCharacteristic(o, document.node); err != nil {
			return fmt.Errorf("%s: %w", document.path, err)
		}
	}

	names, routes := make(map[string]string), make(map[string]string)

	for _, document := range documents {
		if document.kind == "characteristic" {
			continue
		}

		b, err := p.parseBehaviour(o, document.node)
		if err != nil {
			return fmt.Errorf("%s: %w", document.path, err)
		}
		b.Path = document.path

		if other, exists := names[b.Name]; exists {
			return fmt.Errorf("%s: behaviour '%s' is already defined in %s", document.path, b.Name, other)
		}
		names[b.Name] = document.path

		if b.HTTP != nil {
			// @INFO: OpenAPI sees `/a/{x}` and `/a/{y}` as the same path.
			route := b.HTTP.Method + " " + pathParameter.ReplaceAllString(b.HTTP.Path, "{}")
			if other, exists := routes[route]; exists {
				return fmt.Errorf("%s: '%s %s' is already used by behaviour '%s'", document.path, b.HTTP.Method, b.HTTP.Path, other)
			}
			routes[route] = b.Name
		}

		o.Behaviours = append(o.Behaviours, b)
	}

	p.checkLifecycleCoverage(o)

	return nil
}

func strictKeys(node *yaml.Node, allowed ...string) error {
	if node == nil || node.Kind != yaml.MappingNode {
		return fmt.Errorf("a mapping is expected")
	}
	if unknown := unknownKeys(node, allowed...); len(unknown) > 0 {
		return fmt.Errorf("unknown key %s", strings.Join(unknown, ", "))
	}
	seen := make(map[string]bool)
	for _, entry := range MappingEntries(node) {
		if seen[entry.Key.Value] {
			return fmt.Errorf("key '%s' is declared twice (line %d)", entry.Key.Value, entry.Key.Line)
		}
		seen[entry.Key.Value] = true
	}
	return nil
}

func (o *Ontology) entityEnv(entity *Entity) map[string]FieldType {
	fields := make(map[string]FieldType)
	for i := range entity.Properties {
		fields[entity.Properties[i].Name] = o.EntityFieldType(entity, &entity.Properties[i])
	}
	return fields
}

// @HINT: Rules are a `name: rule` mapping, or a plain list named after `prefix`.
func parseRules(o *Ontology, env Env, prefix string, node *yaml.Node) ([]Rule, error) {
	rules := []Rule{}
	if node == nil {
		return rules, nil
	}

	add := func(name string, value *yaml.Node) error {
		if !ruleName.MatchString(name) {
			return fmt.Errorf("rule name '%s' must be in snake_case", name)
		}
		for _, rule := range rules {
			if rule.Name == name {
				return fmt.Errorf("rule '%s' is declared twice", name)
			}
		}
		source := strings.Join(strings.Fields(StringValue(value)), " ")
		if source == "" {
			return fmt.Errorf("rule '%s' is empty", name)
		}
		expr, err := ParseRule(o, env, source)
		if err != nil {
			return fmt.Errorf("%s '%s': %w (line %d)", prefix, name, err, value.Line)
		}
		rules = append(rules, Rule{Name: name, Source: source, Expr: expr})
		return nil
	}

	switch node.Kind {
	case yaml.MappingNode:
		for _, entry := range MappingEntries(node) {
			if err := add(entry.Key.Value, entry.Value); err != nil {
				return nil, err
			}
		}
	case yaml.SequenceNode:
		for i, item := range node.Content {
			if err := add(fmt.Sprintf("%s_%d", prefix, i+1), item); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("'%s' must be a mapping or a list", prefix)
	}
	return rules, nil
}

func (p *YAMLParser) parseCharacteristic(o *Ontology, node *yaml.Node) error {
	if err := strictKeys(node, "entity", "description", "invariants", "lifecycle", "immutable", "uniqueness"); err != nil {
		return fmt.Errorf("invalid characteristic; %w", err)
	}

	name := StringValue(MappingValue(node, "entity"))
	entity := o.Entities[name]
	if entity == nil {
		return fmt.Errorf("characteristic is for unknown entity '%s'%s", name, didYouMean(name, SortedKeys(o.Entities)))
	}
	if _, exists := o.Characteristics[name]; exists {
		return fmt.Errorf("characteristics of '%s' are defined twice", name)
	}

	c := &Characteristic{
		Entity:      name,
		Description: StringValue(MappingValue(node, "description")),
		Immutable:   SequenceStrings(MappingValue(node, "immutable")),
	}
	// @NOTE: Must be registered first: `EntityFieldType(...)` looks at the lifecycle.
	o.Characteristics[name] = c

	if lifecycle := MappingValue(node, "lifecycle"); lifecycle != nil {
		parsed, err := p.parseLifecycle(o, entity, lifecycle)
		if err != nil {
			return fmt.Errorf("invalid lifecycle of '%s'; %w", name, err)
		}
		c.Lifecycle = parsed
	}

	env := Env{ScopeCurrent: o.entityEnv(entity)}

	var err error
	if c.Invariants, err = parseRules(o, env, "invariant", MappingValue(node, "invariants")); err != nil {
		return fmt.Errorf("characteristic of '%s'; %w", name, err)
	}

	for _, field := range c.Immutable {
		if entity.Property(field) == nil {
			return fmt.Errorf("immutable property '%s' does not exist on '%s'", field, name)
		}
	}

	for _, entry := range MappingEntries(MappingValue(node, "uniqueness")) {
		rule, err := parseUniqueness(o, env, entity, entry)
		if err != nil {
			return fmt.Errorf("uniqueness rule '%s' of '%s'; %w", entry.Key.Value, name, err)
		}
		c.Uniqueness = append(c.Uniqueness, *rule)
	}

	return nil
}

func parseUniqueness(o *Ontology, env Env, entity *Entity, entry MapEntry) (*UniquenessRule, error) {
	if err := strictKeys(entry.Value, "on", "when"); err != nil {
		return nil, err
	}

	rule := &UniquenessRule{Name: entry.Key.Value, On: SequenceStrings(MappingValue(entry.Value, "on"))}
	if !ruleName.MatchString(rule.Name) {
		return nil, fmt.Errorf("the name must be in snake_case")
	}
	if len(rule.On) == 0 {
		return nil, fmt.Errorf("'on' must list at least one property or relationship")
	}

	for _, item := range rule.On {
		column := ""
		if entity.Property(item) != nil {
			column = NormalizeIdentifier(item)
		}
		// @HINT: A relationship is written as `name` or `name.Target`.
		matches := 0
		for _, link := range o.Links {
			if link.Owner == entity.Name && link.ForeignKey != "" && (item == link.Name || item == link.Name+"."+link.Target) {
				column = link.ForeignKey
				matches++
			}
		}
		if matches > 1 {
			return nil, fmt.Errorf("'%s' matches several relationships; write it as '%s.Target'", item, item)
		}
		if column == "" {
			return nil, fmt.Errorf("'%s' is not a property or a to-one relationship stored on '%s'", item, entity.Name)
		}
		rule.Columns = append(rule.Columns, column)
	}

	if when := StringValue(MappingValue(entry.Value, "when")); when != "" {
		expr, err := ParseRule(o, env, when)
		if err != nil {
			return nil, err
		}
		rule.When = &Rule{Name: rule.Name, Source: when, Expr: expr}
	}
	return rule, nil
}

func (p *YAMLParser) parseLifecycle(o *Ontology, entity *Entity, node *yaml.Node) (*Lifecycle, error) {
	if err := strictKeys(node, "property", "initial", "terminal", "transitions"); err != nil {
		return nil, err
	}

	l := &Lifecycle{
		Property: StringValue(MappingValue(node, "property")),
		Initial:  StringValue(MappingValue(node, "initial")),
		Terminal: SequenceStrings(MappingValue(node, "terminal")),
	}

	property := entity.Property(l.Property)
	if property == nil {
		return nil, fmt.Errorf("property '%s' does not exist", l.Property)
	}
	enum := o.Enums[property.Type]
	if enum == nil {
		return nil, fmt.Errorf("property '%s' must have an enum type", l.Property)
	}
	if property.Nullable != nil && *property.Nullable {
		return nil, fmt.Errorf("property '%s' is nullable, but an entity is always in some state", l.Property)
	}

	check := func(value string) error {
		if !enum.Has(value) {
			return fmt.Errorf("'%s' is not a value of enum '%s'%s", value, enum.Name, didYouMean(value, enum.Values))
		}
		return nil
	}

	if err := check(l.Initial); err != nil {
		return nil, fmt.Errorf("initial state: %w", err)
	}
	if property.Default != nil && *property.Default != l.Initial {
		return nil, fmt.Errorf("property '%s' defaults to '%s' but the initial state is '%s'", l.Property, *property.Default, l.Initial)
	}
	for _, state := range l.Terminal {
		if err := check(state); err != nil {
			return nil, fmt.Errorf("terminal state: %w", err)
		}
	}

	outgoing := make(map[string][]string)
	for _, entry := range MappingEntries(MappingValue(node, "transitions")) {
		from, to := entry.Key.Value, SequenceStrings(entry.Value)
		if err := check(from); err != nil {
			return nil, fmt.Errorf("transitions: %w", err)
		}
		if _, exists := outgoing[from]; exists {
			return nil, fmt.Errorf("transitions from '%s' are declared twice", from)
		}
		for _, state := range to {
			if err := check(state); err != nil {
				return nil, fmt.Errorf("transitions from '%s': %w", from, err)
			}
		}
		if contains(l.Terminal, from) && len(to) > 0 {
			return nil, fmt.Errorf("'%s' is terminal but has transitions", from)
		}
		outgoing[from] = to
		l.Transitions = append(l.Transitions, Transition{From: from, To: to})
	}

	// @HINT: Look for states nobody can get to, and states nobody can leave.
	reached, queue := map[string]bool{l.Initial: true}, []string{l.Initial}
	for len(queue) > 0 {
		for _, state := range outgoing[queue[0]] {
			if !reached[state] {
				reached[state] = true
				queue = append(queue, state)
			}
		}
		queue = queue[1:]
	}
	for _, state := range enum.Values {
		if !reached[state] {
			p.warn("%s.%s: state '%s' can never be reached from '%s'", entity.Name, l.Property, state, l.Initial)
		} else if len(outgoing[state]) == 0 && !contains(l.Terminal, state) {
			p.warn("%s.%s: nothing leaves state '%s'; add a transition or list it as terminal", entity.Name, l.Property, state)
		}
	}

	return l, nil
}

func (p *YAMLParser) parseBehaviour(o *Ontology, node *yaml.Node) (*Behaviour, error) {
	if err := strictKeys(node, "name", "description", "kind", "entity", "context", "actors", "http",
		"input", "requires", "effects", "ensures", "idempotent", "emits", "examples"); err != nil {
		return nil, fmt.Errorf("invalid behaviour; %w", err)
	}

	b := &Behaviour{
		Name:        StringValue(MappingValue(node, "name")),
		Description: StringValue(MappingValue(node, "description")),
		Kind:        BehaviourKind(StringValue(MappingValue(node, "kind"))),
		Entity:      StringValue(MappingValue(node, "entity")),
		Context:     StringValue(MappingValue(node, "context")),
		Actors:      SequenceStrings(MappingValue(node, "actors")),
		Idempotent:  BoolValue(MappingValue(node, "idempotent")),
		Emits:       SequenceStrings(MappingValue(node, "emits")),
	}

	fail := func(err error) (*Behaviour, error) {
		return nil, fmt.Errorf("behaviour '%s'; %w", b.Name, err)
	}

	if !behaviourName.MatchString(b.Name) {
		return fail(fmt.Errorf("the name must be in PascalCase"))
	}
	if _, clash := o.Entities[b.Name]; clash || o.Enums[b.Name] != nil {
		return fail(fmt.Errorf("the name is already used by an entity or enum"))
	}

	switch b.Kind {
	case "":
		b.Kind = BehaviourUpdate
	case BehaviourCreate, BehaviourUpdate:
	default:
		return fail(fmt.Errorf("kind '%s' must be 'create' or 'update'", b.Kind))
	}
	if b.Kind == BehaviourCreate && b.Idempotent {
		return fail(fmt.Errorf("'idempotent' is about repeating an update; it has no meaning for a 'create'"))
	}

	entity := o.Entities[b.Entity]
	if entity == nil {
		return fail(fmt.Errorf("unknown entity '%s'%s", b.Entity, didYouMean(b.Entity, SortedKeys(o.Entities))))
	}

	if len(o.Actors) > 0 {
		var known []string
		for _, actor := range o.Actors {
			known = append(known, actor.Name)
		}
		for _, actor := range b.Actors {
			if !contains(known, actor) {
				return fail(fmt.Errorf("actor '%s' is not listed in the manifest%s", actor, didYouMean(actor, known)))
			}
		}
	}

	var err error
	if b.Input, err = p.parseProperties(b.Name+".input", MappingValue(node, "input")); err != nil {
		return fail(err)
	}

	input := make(map[string]FieldType)
	for i := range b.Input {
		// @HINT: An input is required unless it says `nullable: true`.
		if b.Input[i].Nullable == nil {
			required := false
			b.Input[i].Nullable = &required
		}
		if err := p.checkType(o, b.Name+".input", &b.Input[i]); err != nil {
			return fail(err)
		}
		input[b.Input[i].Name] = o.FieldType(&b.Input[i])
	}

	if b.HTTP, err = parseHTTPBinding(b, MappingValue(node, "http")); err != nil {
		return fail(err)
	}

	fields := o.entityEnv(entity)
	before := Env{ScopeCurrent: fields, ScopeInput: input}
	after := Env{ScopeCurrent: fields, ScopeInput: input, ScopeOld: fields}
	effects := Env{ScopeInput: input, ScopeOld: fields}
	if b.Kind == BehaviourCreate {
		// @HINT: There is no earlier state to look at.
		before = Env{ScopeInput: input}
		delete(after, ScopeOld)
		delete(effects, ScopeOld)
	}

	if b.Requires, err = parseRules(o, before, "requires", MappingValue(node, "requires")); err != nil {
		return fail(err)
	}
	if b.Ensures, err = parseRules(o, after, "ensures", MappingValue(node, "ensures")); err != nil {
		return fail(err)
	}

	for _, entry := range MappingEntries(MappingValue(node, "effects")) {
		name := entry.Key.Value
		if entity.Property(name) == nil {
			return fail(fmt.Errorf("effect on '%s', which is not a property of '%s'%s", name, entity.Name, didYouMean(name, SortedKeys(fields))))
		}
		if b.Effect(name) != nil {
			return fail(fmt.Errorf("effect on '%s' is declared twice", name))
		}
		source := entry.Value.Value
		if entry.Value.Tag == "!!null" {
			source = "null"
		}
		value, err := ParseValue(o, effects, source, fields[name])
		if err != nil {
			return fail(fmt.Errorf("effect on '%s': %w", name, err))
		}
		b.Effects = append(b.Effects, Effect{Property: name, Source: source, Value: value})
	}

	if b.Kind == BehaviourCreate {
		if err := completeCreation(o, b, entity, fields); err != nil {
			return fail(err)
		}
	} else if len(b.Effects) == 0 {
		return fail(fmt.Errorf("an update needs at least one effect"))
	}

	if examples := MappingValue(node, "examples"); examples != nil {
		for i, item := range examples.Content {
			example, err := parseExample(o, b, fields, input, item)
			if err != nil {
				return fail(fmt.Errorf("example %d: %w", i+1, err))
			}
			for _, other := range b.Examples {
				if other.Name == example.Name {
					return fail(fmt.Errorf("example '%s' is declared twice", example.Name))
				}
			}
			b.Examples = append(b.Examples, *example)
		}
	}

	return b, nil
}

// @HINT: A new entity starts with defaults; whatever is mandatory must end up with a value.
func completeCreation(o *Ontology, b *Behaviour, entity *Entity, fields map[string]FieldType) error {
	lifecycle := (*Lifecycle)(nil)
	if c := o.Characteristics[entity.Name]; c != nil {
		lifecycle = c.Lifecycle
	}

	for i := range entity.Properties {
		property := &entity.Properties[i]
		if property.Name == "id" || b.Effect(property.Name) != nil {
			continue
		}

		source := ""
		switch {
		case property.Default != nil:
			source = *property.Default
		case lifecycle != nil && lifecycle.Property == property.Name:
			source = lifecycle.Initial
		case fields[property.Name].Nullable:
			source = "null"
		default:
			return fmt.Errorf("'%s' creates %s without a value for '%s', which can not be null", b.Name, entity.Name, property.Name)
		}

		var err error
		value := &Expr{Kind: ExprLiteral, Value: source, Type: fields[property.Name]}
		if source == "null" || fields[property.Name].Kind != KindText {
			value, err = ParseValue(o, Env{}, source, fields[property.Name])
		}
		if err != nil {
			return fmt.Errorf("default of '%s': %w", property.Name, err)
		}
		b.Effects = append(b.Effects, Effect{Property: property.Name, Source: source, Value: value})
	}
	return nil
}

func parseHTTPBinding(b *Behaviour, node *yaml.Node) (*HTTPBinding, error) {
	if node == nil {
		return nil, nil
	}
	if err := strictKeys(node, "method", "path", "success"); err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}

	h := &HTTPBinding{
		Method:  strings.ToUpper(StringValue(MappingValue(node, "method"))),
		Path:    StringValue(MappingValue(node, "path")),
		Success: http.StatusOK,
	}
	if b.Kind == BehaviourCreate {
		h.Success = http.StatusCreated
	}

	switch h.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, fmt.Errorf("http: method '%s' must be POST, PUT, PATCH or DELETE", h.Method)
	}
	if !strings.HasPrefix(h.Path, "/") {
		return nil, fmt.Errorf("http: path '%s' must start with '/'", h.Path)
	}
	if strings.ContainsAny(pathParameter.ReplaceAllString(h.Path, ""), "{}?# ") {
		return nil, fmt.Errorf("http: path '%s' is malformed", h.Path)
	}

	if success := StringValue(MappingValue(node, "success")); success != "" {
		status, err := strconv.Atoi(success)
		if err != nil || status < 200 || status > 299 {
			return nil, fmt.Errorf("http: success '%s' must be a 2xx status", success)
		}
		h.Success = status
	}

	seen := make(map[string]bool)
	for _, name := range h.Parameters() {
		if name == "" || seen[name] {
			return nil, fmt.Errorf("http: path '%s' has an empty or repeated parameter", h.Path)
		}
		seen[name] = true
	}
	return h, nil
}

func (h *HTTPBinding) Parameters() []string {
	var names []string
	for _, match := range pathParameter.FindAllStringSubmatch(h.Path, -1) {
		names = append(names, match[1])
	}
	return names
}

func parseExample(o *Ontology, b *Behaviour, fields, input map[string]FieldType, node *yaml.Node) (*Example, error) {
	if err := strictKeys(node, "name", "given", "input", "then", "rejected"); err != nil {
		return nil, err
	}

	example := &Example{
		Name:     StringValue(MappingValue(node, "name")),
		Rejected: BoolValue(MappingValue(node, "rejected")),
	}
	if example.Name == "" {
		return nil, fmt.Errorf("a name is required")
	}

	given, then := MappingValue(node, "given"), MappingValue(node, "then")
	if b.Kind == BehaviourCreate && given != nil {
		return nil, fmt.Errorf("a 'create' has no 'given' state")
	}
	if example.Rejected == (then != nil) {
		return nil, fmt.Errorf("say either what happens ('then') or 'rejected: true'")
	}

	var err error
	if b.Kind == BehaviourUpdate {
		if example.Given, err = parseValues(o, fields, given); err != nil {
			return nil, fmt.Errorf("given: %w", err)
		}
	}
	if example.Input, err = parseValues(o, input, MappingValue(node, "input")); err != nil {
		return nil, fmt.Errorf("input: %w", err)
	}
	for _, name := range SortedKeys(input) {
		if _, set := example.Input[name]; !set {
			if !input[name].Nullable {
				return nil, fmt.Errorf("input '%s' has no value", name)
			}
			example.Input[name] = nil
		}
	}
	if then != nil {
		if example.Then, err = parseValues(o, fields, then); err != nil {
			return nil, fmt.Errorf("then: %w", err)
		}
	}
	return example, nil
}

// @HINT: In examples a point in time is a plain number, e.g. `starts_at: 10`.
func parseValues(o *Ontology, fields map[string]FieldType, node *yaml.Node) (map[string]any, error) {
	values := make(map[string]any)
	for _, entry := range MappingEntries(node) {
		name := entry.Key.Value
		t, exists := fields[name]
		if !exists {
			return nil, fmt.Errorf("'%s' is unknown%s", name, didYouMean(name, SortedKeys(fields)))
		}
		if entry.Value.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("'%s' must be a single value", name)
		}

		text := entry.Value.Value
		switch {
		case entry.Value.Tag == "!!null":
			if !t.Nullable {
				return nil, fmt.Errorf("'%s' can not be null", name)
			}
			values[name] = nil
		case t.Kind == KindText || t.Kind == KindOpaque:
			values[name] = text
		case t.Kind == KindInstant || t.Kind == KindNumber:
			number, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, fmt.Errorf("'%s' must be a number", name)
			}
			values[name] = number
		default:
			value, err := ParseValue(o, Env{}, text, t)
			if err != nil {
				return nil, fmt.Errorf("'%s': %w", name, err)
			}
			values[name] = value.Value
		}
	}
	return values, nil
}

// @HINT: A transition that no behaviour performs is a gap in the specification.
func (p *YAMLParser) checkLifecycleCoverage(o *Ontology) {
	for _, name := range SortedKeys(o.Characteristics) {
		lifecycle := o.Characteristics[name].Lifecycle
		behaviours := o.BehavioursOf(name)
		if lifecycle == nil || len(behaviours) == 0 {
			continue
		}

		targets := make(map[string]bool)
		for _, b := range behaviours {
			effect := b.Effect(lifecycle.Property)
			if effect == nil || b.Kind == BehaviourCreate {
				continue
			}
			if effect.Value.Kind != ExprLiteral {
				// @INFO: Set from the input, so it can be any state.
				targets = nil
				break
			}
			targets[effect.Value.Value.(string)] = true
		}
		if targets == nil {
			continue
		}

		missing := make(map[string]bool)
		for _, transition := range lifecycle.Transitions {
			for _, to := range transition.To {
				if !targets[to] {
					missing[to] = true
				}
			}
		}
		for _, state := range SortedKeys(missing) {
			p.warn("%s.%s: the lifecycle allows moving to '%s' but no behaviour does it", name, lifecycle.Property, state)
		}
	}
}
