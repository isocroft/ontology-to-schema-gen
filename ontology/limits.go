package ontology

import (
	"math"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"unicode/utf8"
)

/*
!

	@INFO:

	What the real system accepts for a field, taken from its constraints.

	The rules (invariants, requires) say what the SPECIFICATION allows. An API
	also refuses input that does not match a REGEX or does not fit in a
	NUMERIC(10, 2). Tests that send such input would fail for the wrong
	reason, so the generated tests and the example values follow these limits.

	The built-in check and the Lean proofs ignore them on purpose: a rule must
	hold for every value, not only for the values that the input checks let in.
*/
type Limits struct {
	Pattern   string   `json:"pattern,omitempty"` // @HINT: Without delimiters, as in JSON Schema.
	Flags     string   `json:"flags,omitempty"`
	Format    string   `json:"format,omitempty"` // @HINT: "email" or "uri".
	MinLength *int     `json:"minLength,omitempty"`
	MaxLength *int     `json:"maxLength,omitempty"`
	Min       *float64 `json:"min,omitempty"`
	Max       *float64 `json:"max,omitempty"`
	Scale     *int     `json:"scale,omitempty"` // @HINT: Decimal places; 0 for whole numbers.
	Sample    string   `json:"sample,omitempty"`
}

func (l Limits) IsEmpty() bool {
	return l == Limits{}
}

func LimitsOf(property *Property) Limits {
	var l Limits

	switch strings.ToLower(property.Type) {
	case "integer", "int", "int32", "int64":
		l.Scale = ptr(0)
	}

	for _, c := range property.Constraints {
		switch c.Kind {
		case ConstraintRegex:
			l.Pattern, l.Flags = RegexParts(c.Value)
		case ConstraintE164:
			l.Pattern = PatternE164
		case ConstraintURI:
			l.Format = "uri"
			if strings.EqualFold(c.Value, "email") {
				l.Format = "email"
			}
		case ConstraintMinLength, ConstraintMaxLength:
			n, _ := strconv.Atoi(c.Value)
			if c.Kind == ConstraintMinLength {
				l.MinLength = &n
			} else {
				l.MaxLength = &n
			}
		case ConstraintMin, ConstraintMax:
			n, _ := strconv.ParseFloat(c.Value, 64)
			if c.Kind == ConstraintMin {
				l.Min = &n
			} else {
				l.Max = &n
			}
		case ConstraintPrecision:
			precision, scale, _ := ParsePrecision(c.Value)
			l.Scale = &scale
			// @HINT: NUMERIC(10, 2) holds at most 99999999.99
			limit, _ := strconv.ParseFloat(strings.Repeat("9", precision-scale)+"."+strings.Repeat("9", scale)+"0", 64)
			if l.Min == nil {
				l.Min = ptr(-limit)
			}
			if l.Max == nil {
				l.Max = ptr(limit)
			}
		}
	}

	// @NOTE: A later MIN/MAX wins over the range of PRECISION.
	for _, c := range property.Constraints {
		n, err := strconv.ParseFloat(c.Value, 64)
		if err == nil && c.Kind == ConstraintMin {
			l.Min = &n
		}
		if err == nil && c.Kind == ConstraintMax {
			l.Max = &n
		}
	}

	if l.Pattern != "" || l.Format != "" || l.MinLength != nil || l.MaxLength != nil {
		l.Sample, _ = l.sample()
	}
	return l
}

func ptr[T any](value T) *T { return &value }

// @HINT: Whether the real system would accept the value. `nil` is a matter of nullability, not of limits.
func (l Limits) Allows(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return l.allowsText(v)
	case float64:
		if l.Min != nil && v < *l.Min || l.Max != nil && v > *l.Max {
			return false
		}
		if l.Scale != nil {
			scaled := v * math.Pow10(*l.Scale)
			return math.Abs(scaled-math.Round(scaled)) < 1e-6
		}
	}
	return true
}

func (l Limits) allowsText(text string) bool {
	length := utf8.RuneCountInString(text)
	if l.MinLength != nil && length < *l.MinLength || l.MaxLength != nil && length > *l.MaxLength {
		return false
	}
	switch l.Format {
	case "email":
		if !strings.Contains(text, "@") {
			return false
		}
	case "uri":
		if !strings.Contains(text, "://") {
			return false
		}
	}
	if l.Pattern != "" {
		if re := l.regexp(); re != nil {
			return re.MatchString(text)
		}
	}
	return true
}

// @NOTE: A JavaScript pattern that Go can not read is not checked here; the tests still use it.
func (l Limits) regexp() *regexp.Regexp {
	prefix := ""
	if strings.Contains(l.Flags, "i") {
		prefix = "(?i)"
	}
	re, err := regexp.Compile(prefix + l.Pattern)
	if err != nil {
		return nil
	}
	return re
}

// @HINT: A short value that the real system accepts, e.g. for the witness of a behaviour.
func (l Limits) sample() (string, bool) {
	candidates := []string{}
	switch {
	case l.Pattern != "":
		if tree, err := syntax.Parse(l.Pattern, syntax.Perl); err == nil {
			var b strings.Builder
			shortest(&b, tree.Simplify())
			candidates = append(candidates, b.String())
		}
	case l.Format == "email":
		candidates = append(candidates, "a@example.com")
	case l.Format == "uri":
		candidates = append(candidates, "https://example.com")
	}

	size := 1
	if l.MinLength != nil {
		size = max(size, *l.MinLength)
	}
	candidates = append(candidates, strings.Repeat("a", size))

	for _, candidate := range candidates {
		if l.allowsText(candidate) {
			return candidate, true
		}
	}
	return "", false
}

func shortest(b *strings.Builder, re *syntax.Regexp) {
	switch re.Op {
	case syntax.OpLiteral:
		b.WriteString(string(re.Rune))
	case syntax.OpCharClass:
		if len(re.Rune) >= 2 {
			b.WriteRune(preferredRune(re.Rune))
		}
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		b.WriteByte('a')
	case syntax.OpCapture:
		shortest(b, re.Sub[0])
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			shortest(b, sub)
		}
	case syntax.OpAlternate:
		shortest(b, re.Sub[0])
	case syntax.OpPlus:
		shortest(b, re.Sub[0])
	case syntax.OpRepeat:
		for i := 0; i < re.Min; i++ {
			shortest(b, re.Sub[0])
		}
	}
}

// @HINT: From pairs of [low, high]; a letter or digit reads better than punctuation.
func preferredRune(ranges []rune) rune {
	for _, wanted := range []rune{'A', 'a', '1'} {
		for i := 0; i+1 < len(ranges); i += 2 {
			if ranges[i] <= wanted && wanted <= ranges[i+1] {
				return wanted
			}
		}
	}
	return ranges[0]
}
