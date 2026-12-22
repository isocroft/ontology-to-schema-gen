package ontology

type ModelField struct {
	Name   string
	Type   FieldType
	Limits Limits
}

/*
!

	@INFO:

	The state model of an entity is the part the rules talk about. A license
	plate that no rule mentions would only add noise to tests and proofs.
*/
func (o *Ontology) StateFields(entityName string) []ModelField {
	entity := o.Entities[entityName]
	used := make(map[string]bool)

	collect := func(rules []Rule) {
		for _, rule := range rules {
			rule.Expr.Walk(func(e *Expr) {
				if e.Kind == ExprField && e.Scope != ScopeInput {
					used[e.Field] = true
				}
			})
		}
	}

	if c := o.Characteristics[entityName]; c != nil {
		collect(c.Invariants)
		for _, field := range c.Immutable {
			used[field] = true
		}
		if c.Lifecycle != nil {
			used[c.Lifecycle.Property] = true
		}
	}

	for _, b := range o.BehavioursOf(entityName) {
		collect(b.Requires)
		collect(b.Ensures)
		for _, effect := range b.Effects {
			// @HINT: A `create` sets every field, so its effects say nothing about relevance.
			if b.Kind == BehaviourUpdate {
				used[effect.Property] = true
				if effect.Value.Kind == ExprField && effect.Value.Scope == ScopeOld {
					used[effect.Value.Field] = true
				}
			}
		}
		for _, example := range b.Examples {
			for name := range example.Given {
				used[name] = true
			}
			for name := range example.Then {
				used[name] = true
			}
		}
	}

	var fields []ModelField
	for i := range entity.Properties {
		property := &entity.Properties[i]
		if used[property.Name] {
			fields = append(fields, ModelField{property.Name, o.EntityFieldType(entity, property), LimitsOf(property)})
		}
	}
	return fields
}

// @HINT: The inputs that can influence the state model.
func (o *Ontology) InputFields(b *Behaviour) []ModelField {
	used := make(map[string]bool)
	visit := func(e *Expr) {
		if e.Kind == ExprField && e.Scope == ScopeInput {
			used[e.Field] = true
		}
	}

	for _, rules := range [][]Rule{b.Requires, b.Ensures} {
		for _, rule := range rules {
			rule.Expr.Walk(visit)
		}
	}
	for _, effect := range o.StateEffects(b) {
		effect.Value.Walk(visit)
	}

	var fields []ModelField
	for i := range b.Input {
		if used[b.Input[i].Name] {
			fields = append(fields, ModelField{b.Input[i].Name, o.FieldType(&b.Input[i]), LimitsOf(&b.Input[i])})
		}
	}
	return fields
}

// @HINT: The effects on fields of the state model, in the order of those fields.
func (o *Ontology) StateEffects(b *Behaviour) []Effect {
	var effects []Effect
	for _, field := range o.StateFields(b.Entity) {
		if effect := b.Effect(field.Name); effect != nil {
			effects = append(effects, *effect)
		}
	}
	return effects
}

// @HINT: Entities that have something to verify.
func (o *Ontology) SpecifiedEntities() []string {
	var names []string
	for _, name := range SortedKeys(o.Entities) {
		if len(o.StateFields(name)) > 0 {
			names = append(names, name)
		}
	}
	return names
}

func (o *Ontology) Invariants(entity string) []Rule {
	if c := o.Characteristics[entity]; c != nil {
		return c.Invariants
	}
	return nil
}

func (o *Ontology) Lifecycle(entity string) *Lifecycle {
	if c := o.Characteristics[entity]; c != nil {
		return c.Lifecycle
	}
	return nil
}

func (o *Ontology) Immutable(entity string) []string {
	if c := o.Characteristics[entity]; c != nil {
		return c.Immutable
	}
	return nil
}
