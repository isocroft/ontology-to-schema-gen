package ontology

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	ConstraintRegex     = "REGEX"
	ConstraintURI       = "URI"
	ConstraintE164      = "E.164"
	ConstraintJSON      = "JSON"
	ConstraintPrecision = "PRECISION"
	ConstraintMin       = "MIN"
	ConstraintMax       = "MAX"
	ConstraintMinLength = "MIN_LENGTH"
	ConstraintMaxLength = "MAX_LENGTH"

	PatternE164 = `^\+[1-9][0-9]{1,14}$`
)

const knownConstraintKinds = `REGEX|URI|E\.164|JSON|PRECISION|MIN_LENGTH|MAX_LENGTH|MIN|MAX`

var (
	constraintLine      = regexp.MustCompile(`^(\s*constraint:\s*)\[(.*)$`)
	constraintSeparator = regexp.MustCompile(`,\s*(?:` + knownConstraintKinds + `)\s*:`)
	constraintItem      = regexp.MustCompile(`^[A-Z][A-Z0-9_.]*\s*(:|$)`)
	knownConstraint     = regexp.MustCompile(`^(?:` + knownConstraintKinds + `)$`)
	blockScalarStart    = regexp.MustCompile(`:\s*[|>][+-]?[0-9]?\s*(#.*)?$`)
)

/*
!

	@INFO:

	Constraints are written for people: `constraint: [REGEX:/^[A-Z]{2,}$/]`.
	That is not valid YAML, since `[`, `{`, `,` and backticks are special
	inside a flow sequence. YAML either rejects the file or (worse) splits
	the value and loses half of it: `[PRECISION: 10, 2]`.

	This quotes such lines BEFORE they get to the YAML parser. A list that
	YAML already reads properly is left alone, and line numbers never change.
*/
func quoteConstraints(source string) string {
	lines := strings.Split(source, "\n")
	blockIndent := -1

	for i, line := range lines {
		text := strings.TrimRight(line, "\r")
		indent := len(text) - len(strings.TrimLeft(text, " "))

		// @HINT: Text inside a block scalar (`description: >`) is prose.
		if blockIndent >= 0 {
			if strings.TrimSpace(text) == "" || indent > blockIndent {
				continue
			}
			blockIndent = -1
		}

		if blockScalarStart.MatchString(text) {
			blockIndent = indent
			continue
		}

		match := constraintLine.FindStringSubmatch(text)
		if match == nil {
			continue
		}

		body, trailing, ok := splitClosingBracket(match[2])
		if !ok || isReadableSequence(body) {
			continue
		}

		items := splitConstraints(body)
		for j, item := range items {
			items[j] = "'" + strings.ReplaceAll(strings.TrimSpace(item), "'", "''") + "'"
		}

		lines[i] = match[1] + "[" + strings.Join(items, ", ") + "]" + trailing
	}

	return strings.Join(lines, "\n")
}

// @HINT: Finds the `]` that ends the list: only blanks or a comment may follow it.
func splitClosingBracket(rest string) (body, trailing string, ok bool) {
	for i := 0; i < len(rest); i++ {
		if rest[i] != ']' {
			continue
		}
		after := rest[i+1:]
		trimmed := strings.TrimLeft(after, " \t")
		if trimmed == "" || (trimmed != after && trimmed[0] == '#') {
			return rest[:i], after, true
		}
	}
	return "", "", false
}

func isReadableSequence(body string) bool {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte("["+body+"]"), &root); err != nil || len(root.Content) == 0 {
		return false
	}
	for _, item := range root.Content[0].Content {
		if item.Kind != yaml.ScalarNode || !constraintItem.MatchString(item.Value) {
			return false
		}
	}
	return true
}

func splitConstraints(body string) []string {
	var items []string
	start := 0
	for _, at := range constraintSeparator.FindAllStringIndex(body, -1) {
		items = append(items, body[start:at[0]])
		start = at[0] + 1
	}
	return append(items, body[start:])
}

func (p *YAMLParser) parseConstraints(owner string, node *yaml.Node) ([]Constraint, error) {
	result := []Constraint{}
	if node == nil || node.Tag == "!!null" {
		return result, nil
	}

	items := []*yaml.Node{node}
	if node.Kind == yaml.SequenceNode {
		items = node.Content
	}

	for _, item := range items {
		var constraint Constraint

		switch {
		case item.Kind == yaml.ScalarNode:
			kind, value, _ := strings.Cut(item.Value, ":")
			constraint = Constraint{Kind: strings.TrimSpace(kind), Value: strings.TrimSpace(value)}

		// @HINT: Block style: `- PRECISION: 10, 2`
		case item.Kind == yaml.MappingNode && len(item.Content) == 2 && item.Content[1].Kind == yaml.ScalarNode:
			constraint = Constraint{
				Kind:  strings.TrimSpace(item.Content[0].Value),
				Value: strings.TrimSpace(item.Content[1].Value),
			}

		default:
			return nil, fmt.Errorf("reason: invalid value kind for constraint of '%s' (line %d)", owner, item.Line)
		}

		if err := p.checkConstraint(owner, constraint); err != nil {
			return nil, err
		}

		result = append(result, constraint)
	}

	return result, nil
}

func (p *YAMLParser) checkConstraint(owner string, c Constraint) error {
	var err error

	switch c.Kind {
	case ConstraintPrecision:
		_, _, err = ParsePrecision(c.Value)
	case ConstraintMin, ConstraintMax:
		_, err = strconv.ParseFloat(c.Value, 64)
	case ConstraintMinLength, ConstraintMaxLength:
		_, err = strconv.ParseUint(c.Value, 10, 31)
	case ConstraintJSON:
		var closed bool
		_, closed, err = ParseShape(c.Value)
		if err == nil && !closed {
			p.warn("%s: JSON constraint is missing a closing brace; it was read as if the brace was there", owner)
		}
	case ConstraintRegex:
		if pattern, _ := RegexParts(c.Value); pattern == "" {
			err = fmt.Errorf("pattern is empty")
		}
	default:
		if !knownConstraint.MatchString(c.Kind) {
			p.warn("%s: unknown constraint '%s' is kept as metadata only", owner, c.Kind)
		}
	}

	if err != nil {
		return fmt.Errorf("reason: invalid %s constraint for '%s'; %w", c.Kind, owner, err)
	}
	return nil
}

// @HINT: "10, 2" -> 10, 2 (the scale is optional).
func ParsePrecision(value string) (precision, scale int, err error) {
	first, second, hasScale := strings.Cut(value, ",")
	if precision, err = strconv.Atoi(strings.TrimSpace(first)); err != nil {
		return 0, 0, fmt.Errorf("%q is not 'precision, scale'", value)
	}
	if hasScale {
		if scale, err = strconv.Atoi(strings.TrimSpace(second)); err != nil {
			return 0, 0, fmt.Errorf("%q is not 'precision, scale'", value)
		}
	}
	if precision < 1 || precision > 65 || scale < 0 || scale > 30 || scale > precision {
		return 0, 0, fmt.Errorf("%q is out of range", value)
	}
	return precision, scale, nil
}

// @HINT: "/^a$/i" -> "^a$", "i". JSON Schema and SQL patterns have no delimiters.
func RegexParts(value string) (pattern, flags string) {
	if len(value) >= 2 && value[0] == '/' {
		if end := strings.LastIndexByte(value, '/'); end > 0 && strings.Trim(value[end+1:], "dgimsuvy") == "" {
			return value[1:end], value[end+1:]
		}
	}
	return value, ""
}

type ShapeField struct {
	Name     string
	Optional bool
	Shape    *Shape
}

// @HINT: Shape of a JSON constraint: a scalar type name, an object or an array.
type Shape struct {
	Type   string
	Fields []ShapeField
	Items  *Shape
}

var shapeToken = regexp.MustCompile(`^\s*("[^"]*"|'[^']*'|[A-Za-z_$][\w$-]*|\[\]|[{}:;,?])`)

type shapeParser struct {
	rest   string
	closed bool
}

/*
!

	@INFO:

	Reads both notations found in ontology files:

	- { "lat": number, "lng": number }
	- {house_number:string;landmark?:string;tags:string[]}
*/
func ParseShape(value string) (shape *Shape, closed bool, err error) {
	p := &shapeParser{rest: strings.Trim(strings.TrimSpace(value), "` "), closed: true}
	shape, err = p.shape()
	if err != nil {
		return nil, false, err
	}
	if left := strings.TrimSpace(p.rest); left != "" {
		return nil, false, fmt.Errorf("unexpected %q", left)
	}
	return shape, p.closed, nil
}

func (p *shapeParser) peek() string {
	match := shapeToken.FindStringSubmatch(p.rest)
	if match == nil {
		return ""
	}
	return match[1]
}

func (p *shapeParser) next() string {
	match := shapeToken.FindStringSubmatch(p.rest)
	if match == nil {
		return ""
	}
	p.rest = p.rest[len(match[0]):]
	return match[1]
}

func (p *shapeParser) shape() (*Shape, error) {
	var result *Shape

	token := p.next()
	switch {
	case token == "{":
		result = &Shape{Type: "object"}
		for {
			next := p.peek()
			if next == "}" {
				p.next()
				break
			}
			if next == "" && strings.TrimSpace(p.rest) == "" {
				p.closed = false
				break
			}
			field, err := p.field()
			if err != nil {
				return nil, err
			}
			result.Fields = append(result.Fields, *field)
			if separator := p.peek(); separator == "," || separator == ";" {
				p.next()
			}
		}
	case token != "" && !strings.ContainsAny(token[:1], `}:;,?["'`):
		switch strings.ToLower(token) {
		case "string", "number", "integer", "boolean", "object":
			result = &Shape{Type: strings.ToLower(token)}
		case "int":
			result = &Shape{Type: "integer"}
		case "bool":
			result = &Shape{Type: "boolean"}
		case "float", "double":
			result = &Shape{Type: "number"}
		default:
			return nil, fmt.Errorf("unknown type %q", token)
		}
	default:
		return nil, fmt.Errorf("expected a type at %q", token+p.rest)
	}

	for p.peek() == "[]" {
		p.next()
		result = &Shape{Type: "array", Items: result}
	}
	return result, nil
}

func (p *shapeParser) field() (*ShapeField, error) {
	name := strings.Trim(p.next(), `"'`)
	if name == "" || strings.ContainsAny(name, "{}:;,?[") {
		return nil, fmt.Errorf("expected a field name at %q", name+p.rest)
	}
	field := &ShapeField{Name: name}
	if p.peek() == "?" {
		p.next()
		field.Optional = true
	}
	if p.next() != ":" {
		return nil, fmt.Errorf("expected ':' after field %q", name)
	}
	shape, err := p.shape()
	field.Shape = shape
	return field, err
}
