package ontology

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

/*!
  @INFO:

  A small rule language, shared by every generator:

    not (state == in_service and condition == fully_damaged)
    ends_at is null or ends_at > starts_at
    state in [idle, impounded] implies input.reason is not null

  Every rule is either true or false, never "unknown" as in SQL:

  - `==` and `!=` treat null as an ordinary value.
  - `<`, `<=`, `>`, `>=` are false when either side is null.

  This is what lets one rule become a CHECK constraint, a test and a
  Lean theorem that all mean the same thing.
*/

type ExprKind uint8

const (
	ExprAnd ExprKind = iota
	ExprOr
	ExprNot
	ExprCompare
	ExprIsNull
	ExprField
	ExprLiteral
)

type Scope string

const (
	ScopeCurrent Scope = ""      // `state`
	ScopeOld     Scope = "old"   // `old.state` (the state before a behaviour ran)
	ScopeInput   Scope = "input" // `input.reason`
)

type TypeKind string

const (
	KindEnum    TypeKind = "enum"
	KindBool    TypeKind = "bool"
	KindNumber  TypeKind = "number"
	KindInstant TypeKind = "instant"
	KindText    TypeKind = "text"
	KindOpaque  TypeKind = "opaque" // @HINT: JSON; only `is null` makes sense.
)

type FieldType struct {
	Kind     TypeKind
	Enum     string
	Nullable bool
}

type Expr struct {
	Kind ExprKind
	Args []*Expr
	Op   string

	// @HINT: Set for `ExprField`.
	Scope Scope
	Field string

	// @HINT: Set for `ExprLiteral`: nil, string, bool or float64.
	Value any

	Type FieldType
}

// @HINT: Names a rule may use, per scope.
type Env map[Scope]map[string]FieldType

func (o *Ontology) FieldType(property *Property) FieldType {
	t := FieldType{Nullable: !property.IsRequired()}
	if _, isEnum := o.Enums[property.Type]; isEnum {
		t.Kind, t.Enum = KindEnum, property.Type
		return t
	}
	if _, isJSON := property.Constraint(ConstraintJSON); isJSON {
		t.Kind = KindOpaque
		return t
	}
	switch strings.ToLower(property.Type) {
	case "boolean", "bool":
		t.Kind = KindBool
	case "integer", "int", "int32", "int64", "float", "double", "decimal", "number":
		t.Kind = KindNumber
	case "datetime", "timestamp", "date":
		t.Kind = KindInstant
	case "object", "json":
		t.Kind = KindOpaque
	default:
		t.Kind = KindText
	}
	return t
}

// @HINT: Same as `FieldType`, but a lifecycle property always has a value.
func (o *Ontology) EntityFieldType(entity *Entity, property *Property) FieldType {
	t := o.FieldType(property)
	if c := o.Characteristics[entity.Name]; c != nil && c.Lifecycle != nil && c.Lifecycle.Property == property.Name {
		t.Nullable = false
	}
	return t
}

var exprToken = regexp.MustCompile(`^\s*(==|!=|<=|>=|<|>|\(|\)|\[|\]|,|-?[0-9]+(?:\.[0-9]+)?|'[^']*'|"[^"]*"|[A-Za-z_][A-Za-z0-9_-]*(?:\.[A-Za-z_][A-Za-z0-9_-]*)?)`)

type exprParser struct {
	o      *Ontology
	env    Env
	tokens []string
	at     int
}

func newExprParser(o *Ontology, env Env, source string) (*exprParser, error) {
	p := &exprParser{o: o, env: env}
	for rest := source; strings.TrimSpace(rest) != ""; {
		match := exprToken.FindStringSubmatch(rest)
		if match == nil {
			return nil, fmt.Errorf("cannot read %q in rule %q", strings.TrimSpace(rest), source)
		}
		p.tokens = append(p.tokens, match[1])
		rest = rest[len(match[0]):]
	}
	return p, nil
}

// @HINT: Parses and type-checks a rule.
func ParseRule(o *Ontology, env Env, source string) (*Expr, error) {
	p, err := newExprParser(o, env, source)
	if err != nil {
		return nil, err
	}
	expr, err := p.implication()
	if err == nil && p.peek() != "" {
		err = fmt.Errorf("unexpected '%s'", p.peek())
	}
	if err != nil {
		return nil, fmt.Errorf("invalid rule %q; %w", source, err)
	}
	return expr, nil
}

// @HINT: Parses one value (`retired`, `input.starts_at`, `null`) for a field of type `want`.
func ParseValue(o *Ontology, env Env, source string, want FieldType) (*Expr, error) {
	// @HINT: Enum values may hold spaces or look like something else (`on hold`, `1`, `true`).
	if want.Kind == KindEnum && o.Enums[want.Enum].Has(source) {
		return &Expr{Kind: ExprLiteral, Value: source, Type: FieldType{Kind: KindEnum, Enum: want.Enum}}, nil
	}

	p, err := newExprParser(o, env, source)
	if err != nil {
		return nil, err
	}
	if len(p.tokens) != 1 {
		if want.Kind == KindText {
			return &Expr{Kind: ExprLiteral, Value: source, Type: FieldType{Kind: KindText}}, nil
		}
		return nil, fmt.Errorf("%q is not a single value", source)
	}
	value, err := p.resolve(p.next(), &want)
	if err != nil {
		return nil, err
	}
	if value.Kind == ExprLiteral && value.Value == nil {
		if !want.Nullable {
			return nil, fmt.Errorf("null is not allowed here")
		}
		value.Type = want
		return value, nil
	}
	if !sameType(value.Type, want) {
		return nil, fmt.Errorf("%q is %s but %s is needed", source, value.Type, want)
	}
	if value.Type.Nullable && !want.Nullable {
		return nil, fmt.Errorf("%q can be null but the target can not", source)
	}
	return value, nil
}

func (t FieldType) String() string {
	if t.Kind == KindEnum {
		return "enum " + t.Enum
	}
	return string(t.Kind)
}

func sameType(a, b FieldType) bool {
	return a.Kind == b.Kind && a.Enum == b.Enum
}

func (p *exprParser) peek() string {
	if p.at < len(p.tokens) {
		return p.tokens[p.at]
	}
	return ""
}

func (p *exprParser) next() string {
	token := p.peek()
	p.at++
	return token
}

func (p *exprParser) accept(token string) bool {
	if p.peek() == token {
		p.at++
		return true
	}
	return false
}

func not(e *Expr) *Expr { return &Expr{Kind: ExprNot, Args: []*Expr{e}} }

func (p *exprParser) implication() (*Expr, error) {
	left, err := p.chain("or", ExprOr, func() (*Expr, error) {
		return p.chain("and", ExprAnd, p.negation)
	})
	if err != nil || !p.accept("implies") {
		return left, err
	}
	right, err := p.implication()
	if err != nil {
		return nil, err
	}
	return &Expr{Kind: ExprOr, Args: []*Expr{not(left), right}}, nil
}

func (p *exprParser) chain(word string, kind ExprKind, operand func() (*Expr, error)) (*Expr, error) {
	first, err := operand()
	if err != nil {
		return nil, err
	}
	args := []*Expr{first}
	for p.accept(word) {
		next, err := operand()
		if err != nil {
			return nil, err
		}
		args = append(args, next)
	}
	if len(args) == 1 {
		return first, nil
	}
	return &Expr{Kind: kind, Args: args}, nil
}

func (p *exprParser) negation() (*Expr, error) {
	if p.accept("not") {
		inner, err := p.negation()
		if err != nil {
			return nil, err
		}
		return not(inner), nil
	}
	if p.accept("(") {
		inner, err := p.implication()
		if err != nil {
			return nil, err
		}
		if !p.accept(")") {
			return nil, fmt.Errorf("missing ')'")
		}
		return inner, nil
	}
	return p.comparison()
}

func isOrdering(op string) bool { return op == "<" || op == "<=" || op == ">" || op == ">=" }

func (p *exprParser) comparison() (*Expr, error) {
	leftToken := p.next()
	if leftToken == "" {
		return nil, fmt.Errorf("a condition is missing at the end")
	}

	switch op := p.peek(); {
	case p.accept("is"):
		negated := p.accept("not")
		if !p.accept("null") {
			return nil, fmt.Errorf("expected 'null' after 'is'")
		}
		field, err := p.resolve(leftToken, nil)
		if err != nil {
			return nil, err
		}
		if field.Kind != ExprField {
			return nil, fmt.Errorf("'%s' is not a field", leftToken)
		}
		result := &Expr{Kind: ExprIsNull, Args: []*Expr{field}}
		if negated {
			return not(result), nil
		}
		return result, nil

	case op == "in" || op == "not":
		p.next()
		if op == "not" && !p.accept("in") {
			return nil, fmt.Errorf("expected 'in' after 'not'")
		}
		if !p.accept("[") {
			return nil, fmt.Errorf("expected '[' after 'in'")
		}
		options := &Expr{Kind: ExprOr}
		for {
			comparison, err := p.compare(leftToken, "==", p.next())
			if err != nil {
				return nil, err
			}
			options.Args = append(options.Args, comparison)
			if p.accept("]") {
				break
			}
			if !p.accept(",") {
				return nil, fmt.Errorf("expected ',' or ']'")
			}
		}
		result := options
		if len(options.Args) == 1 {
			result = options.Args[0]
		}
		if op == "not" {
			return not(result), nil
		}
		return result, nil

	case op == "==" || op == "!=" || isOrdering(op):
		p.next()
		return p.compare(leftToken, op, p.next())
	}

	// @HINT: A boolean field is a condition by itself.
	field, err := p.resolve(leftToken, nil)
	if err != nil {
		return nil, err
	}
	if field.Kind != ExprField || field.Type.Kind != KindBool {
		return nil, fmt.Errorf("'%s' is not a condition", leftToken)
	}
	return &Expr{Kind: ExprCompare, Op: "==", Args: []*Expr{
		field, {Kind: ExprLiteral, Value: true, Type: FieldType{Kind: KindBool}},
	}}, nil
}

func (p *exprParser) compare(leftToken, op, rightToken string) (*Expr, error) {
	if rightToken == "" {
		return nil, fmt.Errorf("a value is missing after '%s'", op)
	}

	left, err := p.resolve(leftToken, nil)
	var right *Expr
	if err == nil {
		right, err = p.resolve(rightToken, &left.Type)
	} else if right, _ = p.resolve(rightToken, nil); right != nil {
		// @HINT: `idle == state` is as good as `state == idle`.
		left, err = p.resolve(leftToken, &right.Type)
	}
	if err != nil {
		return nil, err
	}

	if left.Kind == ExprLiteral && right.Kind == ExprLiteral {
		return nil, fmt.Errorf("'%s %s %s' compares two fixed values", leftToken, op, rightToken)
	}

	// @HINT: `x == null` is `x is null`.
	for _, pair := range [][2]*Expr{{left, right}, {right, left}} {
		if pair[1].Kind == ExprLiteral && pair[1].Value == nil {
			result := &Expr{Kind: ExprIsNull, Args: []*Expr{pair[0]}}
			switch op {
			case "==":
				return result, nil
			case "!=":
				return not(result), nil
			}
			return nil, fmt.Errorf("null can not be ordered")
		}
	}

	if !sameType(left.Type, right.Type) {
		return nil, fmt.Errorf("'%s' is %s but '%s' is %s", leftToken, left.Type, rightToken, right.Type)
	}
	if left.Type.Kind == KindOpaque {
		return nil, fmt.Errorf("'%s' holds JSON, which can only be tested with 'is null'", leftToken)
	}
	if isOrdering(op) && left.Type.Kind != KindNumber && left.Type.Kind != KindInstant {
		return nil, fmt.Errorf("'%s' can not be ordered with '%s'", leftToken, op)
	}
	return &Expr{Kind: ExprCompare, Op: op, Args: []*Expr{left, right}}, nil
}

// @HINT: `want` lets a bare word such as `idle` be read as an enum value.
func (p *exprParser) resolve(token string, want *FieldType) (*Expr, error) {
	literal := func(value any, kind TypeKind) (*Expr, error) {
		return &Expr{Kind: ExprLiteral, Value: value, Type: FieldType{Kind: kind}}, nil
	}

	switch {
	case token == "null":
		return literal(nil, KindOpaque)
	case token == "true" || token == "false":
		if want == nil || want.Kind != KindEnum {
			return literal(token == "true", KindBool)
		}
	case token[0] == '\'' || token[0] == '"':
		text := token[1 : len(token)-1]
		if want != nil && want.Kind == KindEnum {
			return p.enumValue(text, want.Enum)
		}
		return literal(text, KindText)
	case token[0] == '-' || (token[0] >= '0' && token[0] <= '9'):
		if want != nil && want.Kind == KindEnum {
			return p.enumValue(token, want.Enum)
		}
		number, err := strconv.ParseFloat(token, 64)
		if err != nil {
			return nil, err
		}
		return literal(number, KindNumber)
	case !strings.ContainsAny(token[:1], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_"):
		return nil, fmt.Errorf("unexpected '%s'", token)
	}

	scope, name := ScopeCurrent, token
	if prefix, rest, dotted := strings.Cut(token, "."); dotted {
		scope, name = Scope(prefix), rest
		if _, exists := p.env[scope]; !exists || scope == ScopeCurrent {
			return nil, fmt.Errorf("'%s.' can not be used here", prefix)
		}
	} else if want != nil && want.Kind == KindEnum && p.o.Enums[want.Enum].Has(token) {
		return p.enumValue(token, want.Enum)
	}

	if t, exists := p.env[scope][name]; exists {
		return &Expr{Kind: ExprField, Scope: scope, Field: name, Type: t}, nil
	}

	if want != nil && want.Kind == KindEnum && scope == ScopeCurrent {
		return p.enumValue(token, want.Enum)
	}
	if want != nil && want.Kind == KindText && scope == ScopeCurrent {
		return nil, fmt.Errorf("'%s' is unknown; put text in quotes", token)
	}
	return nil, fmt.Errorf("'%s' is unknown%s", token, didYouMean(name, SortedKeys(p.env[scope])))
}

func (p *exprParser) enumValue(value, enum string) (*Expr, error) {
	if !p.o.Enums[enum].Has(value) {
		return nil, fmt.Errorf("'%s' is not a value of enum '%s' (%s)%s", value, enum,
			strings.Join(p.o.Enums[enum].Values, ", "), didYouMean(value, p.o.Enums[enum].Values))
	}
	return &Expr{Kind: ExprLiteral, Value: value, Type: FieldType{Kind: KindEnum, Enum: enum}}, nil
}

// @HINT: Calls `visit` for every node of the expression.
func (e *Expr) Walk(visit func(*Expr)) {
	if e == nil {
		return
	}
	visit(e)
	for _, arg := range e.Args {
		arg.Walk(visit)
	}
}

// @HINT: Field values per scope; the counterpart of `Env`.
type Bindings map[Scope]map[string]any

func (e *Expr) Resolve(b Bindings) any {
	if e.Kind == ExprLiteral {
		return e.Value
	}
	return b[e.Scope][e.Field]
}

func (e *Expr) Holds(b Bindings) bool {
	switch e.Kind {
	case ExprAnd:
		for _, arg := range e.Args {
			if !arg.Holds(b) {
				return false
			}
		}
		return true
	case ExprOr:
		for _, arg := range e.Args {
			if arg.Holds(b) {
				return true
			}
		}
		return false
	case ExprNot:
		return !e.Args[0].Holds(b)
	case ExprIsNull:
		return e.Args[0].Resolve(b) == nil
	}

	left, right := e.Args[0].Resolve(b), e.Args[1].Resolve(b)
	switch e.Op {
	case "==":
		return left == right
	case "!=":
		return left != right
	}
	x, okX := left.(float64)
	y, okY := right.(float64)
	if !okX || !okY {
		return false
	}
	switch e.Op {
	case "<":
		return x < y
	case "<=":
		return x <= y
	case ">":
		return x > y
	default:
		return x >= y
	}
}
