package ontology

/*!
  @INFO:

  The specification layer sits on top of entities and enums:

  - A characteristic states what must ALWAYS hold for an entity.
  - A behaviour states what CHANGES an entity, who may do it and when.

  Everything in the verification layer is derived from these two.
*/

type Rule struct {
	Name   string
	Source string
	Expr   *Expr `json:"-"`
}

type Characteristic struct {
	Entity      string
	Description string `json:",omitempty"`
	Invariants  []Rule
	Lifecycle   *Lifecycle `json:",omitempty"`
	Immutable   []string
	Uniqueness  []UniquenessRule
}

type Lifecycle struct {
	Property    string
	Initial     string
	Terminal    []string
	Transitions []Transition
}

type Transition struct {
	From string
	To   []string
}

// @HINT: Staying in the same state is always allowed.
func (l *Lifecycle) Allows(from, to string) bool {
	if from == to {
		return true
	}
	for _, t := range l.Transitions {
		if t.From != from {
			continue
		}
		for _, candidate := range t.To {
			if candidate == to {
				return true
			}
		}
	}
	return false
}

// @HINT: "At most one row per `On`, among the rows where `When` holds".
type UniquenessRule struct {
	Name    string
	On      []string
	Columns []string
	When    *Rule `json:",omitempty"`
}

type BehaviourKind string

const (
	BehaviourCreate BehaviourKind = "create"
	BehaviourUpdate BehaviourKind = "update"
)

type Behaviour struct {
	Name        string
	Description string `json:",omitempty"`
	Kind        BehaviourKind
	Entity      string
	Context     string `json:",omitempty"`
	Actors      []string
	HTTP        *HTTPBinding `json:",omitempty"`
	Input       []Property
	Requires    []Rule
	Effects     []Effect
	Ensures     []Rule
	Idempotent  bool
	Emits       []string
	Examples    []Example

	Path string `json:"-"`
}

type HTTPBinding struct {
	Method  string
	Path    string
	Success int
}

type Effect struct {
	Property string
	Source   string
	Value    *Expr `json:"-"`
}

type Example struct {
	Name     string
	Given    map[string]any `json:",omitempty"`
	Input    map[string]any `json:",omitempty"`
	Then     map[string]any `json:",omitempty"`
	Rejected bool           `json:",omitempty"`
}

func (b *Behaviour) InputProperty(name string) *Property {
	for i := range b.Input {
		if b.Input[i].Name == name {
			return &b.Input[i]
		}
	}
	return nil
}

func (b *Behaviour) Effect(property string) *Effect {
	for i := range b.Effects {
		if b.Effects[i].Property == property {
			return &b.Effects[i]
		}
	}
	return nil
}

func (o *Ontology) HasSpecification() bool {
	return len(o.Characteristics) > 0 || len(o.Behaviours) > 0
}

func (o *Ontology) BehavioursOf(entity string) []*Behaviour {
	var result []*Behaviour
	for _, b := range o.Behaviours {
		if b.Entity == entity {
			result = append(result, b)
		}
	}
	return result
}
