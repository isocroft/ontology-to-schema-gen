package ontology

import (
	"fmt"
	"strconv"
	"strings"
)

type Ontology struct {
	Name        string
	Description string

	Entities map[string]*Entity
	Enums    map[string]*Enum
	Actors   []Actor

	// @HINT: Specification layer; keyed by entity name.
	Characteristics map[string]*Characteristic
	Behaviours      []*Behaviour

	// @HINT: Canonical relationship graph; see `Reconcile(...)`.
	Links []*Link

	// @INFO: Problems worth fixing in the ontology files.
	Warnings []string
	// @INFO: Decisions the program made on the author's behalf.
	Notes []string
}

type Entity struct {
	Name          string
	Description   string
	Properties    []Property
	Relationships []*Relationship
}

type Property struct {
	Name        string
	Type        string
	Description string `json:",omitempty"`
	Unique      bool

	// @NOTE: `nil` means the ontology says nothing about nullability.
	Nullable *bool `json:",omitempty"`

	Default     *string `json:",omitempty"`
	Constraints []Constraint
}

type Constraint struct {
	Kind  string
	Value string
}

type Relationship struct {
	Name        string
	Target      string
	Cardinality Cardinality

	// @HINT: "name", "Entity.name" or "none" (never pair this relationship).
	InverseOf string `json:",omitempty"`

	// @HINT: Entity that already records this relationship (e.g. `Assignment`).
	Through string `json:",omitempty"`

	// @INFO: `true` when the target is not defined anywhere in the ontology.
	Unresolved bool `json:",omitempty"`

	// @INFO: Collision-free name used for the OpenAPI property.
	PropertyName string
}

// @HINT: Cardinality represents relationship multiplicity constraints.
type Cardinality uint8

const (
	CardinalityUnknown    Cardinality = iota
	CardinalityOne                    // "one" (1)
	CardinalityZeroOrOne              // "zero..one" (0..1)
	CardinalityZeroOrMany             // "zero..many" (0..*)
	CardinalityMany                   // "many" (0..*), any number including none
	CardinalityOneOrMany              // "one..many" (1..*)
)

// @HINT: Checks whether the `Cardinality` value is a recognized/non-unknown state.
func (c Cardinality) IsValid() bool {
	return c > CardinalityUnknown && c <= CardinalityOneOrMany
}

// @HINT: Checks whether more than one target can sit at the far end.
func (c Cardinality) IsMany() bool {
	return c == CardinalityMany || c == CardinalityZeroOrMany || c == CardinalityOneOrMany
}

// @HINT: Returns the canonical string representation of a `Cardinality`.
func (c Cardinality) String() (string, error) {
	switch c {
	case CardinalityOne:
		return "one", nil
	case CardinalityZeroOrOne:
		return "zero..one", nil
	case CardinalityZeroOrMany:
		return "zero..many", nil
	case CardinalityMany:
		return "many", nil
	case CardinalityOneOrMany:
		return "one..many", nil
	default:
		return "", fmt.Errorf("invalid cardinality type: %q", strconv.FormatUint(uint64(c), 10))
	}
}

// @HINT: Keeps the dumped JSON model readable ("many" instead of 4).
func (c Cardinality) MarshalText() ([]byte, error) {
	s, err := c.String()
	return []byte(s), err
}

// @HINT: Converts a string into a strongly-typed Cardinality.
func ParseCardinality(s string) (Cardinality, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "one", "1", "1..1", "one..one":
		return CardinalityOne, nil
	case "zero..one", "0..1", "optional":
		return CardinalityZeroOrOne, nil
	case "zero..many", "0..*":
		return CardinalityZeroOrMany, nil
	case "many", "*":
		return CardinalityMany, nil
	case "one..many", "1..*":
		return CardinalityOneOrMany, nil
	default:
		return CardinalityUnknown, fmt.Errorf("invalid cardinality representation: %q", s)
	}
}

type Enum struct {
	Name   string
	Values []string
}

type Actor struct {
	Name        string
	Description string `json:",omitempty"`
}

func (e *Entity) Property(name string) *Property {
	for i := range e.Properties {
		if e.Properties[i].Name == name {
			return &e.Properties[i]
		}
	}
	return nil
}

func (e *Enum) Has(value string) bool {
	for _, v := range e.Values {
		if v == value {
			return true
		}
	}
	return false
}

// @HINT: Only an explicit `nullable: false` makes a property mandatory.
func (p *Property) IsRequired() bool {
	return p.Nullable != nil && !*p.Nullable
}

func (p *Property) Constraint(kind string) (string, bool) {
	for _, c := range p.Constraints {
		if c.Kind == kind {
			return c.Value, true
		}
	}
	return "", false
}
