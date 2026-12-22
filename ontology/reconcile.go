package ontology

import (
	"fmt"
	"strings"
)

type LinkKind string

const (
	OneToOne   LinkKind = "one-to-one"
	ManyToOne  LinkKind = "many-to-one"
	ManyToMany LinkKind = "many-to-many"
)

/*
!

	@INFO:

	One canonical link between two entities.

	`Rider.works_for -> Company` and `Company.employer_of -> Rider` are the
	same link seen from both ends, so together they produce ONE `Link` (and
	one foreign key) rather than a foreign key and a junction table.
*/
type Link struct {
	Kind     LinkKind
	Owner    string // @HINT: Entity whose table holds the foreign key.
	Name     string
	Target   string
	Inverse  string `json:",omitempty"`
	Nullable bool

	ForeignKey string `json:",omitempty"`
	Junction   string `json:",omitempty"`

	// @HINT: Part of a cycle of mandatory foreign keys (A needs B, B needs A).
	Circular bool `json:",omitempty"`
}

type endpoint struct {
	entity string
	rel    *Relationship
}

func (e endpoint) String() string {
	return fmt.Sprintf("%s.%s -> %s", e.entity, e.rel.Name, e.rel.Target)
}

func (p *YAMLParser) reconcile(o *Ontology) error {
	var ends []endpoint
	inverse := make(map[*Relationship]endpoint)
	derived := make(map[*Relationship]bool)

	for _, name := range SortedKeys(o.Entities) {
		used := make(map[string]bool)
		for _, property := range o.Entities[name].Properties {
			used[property.Name] = true
		}
		for _, rel := range o.Entities[name].Relationships {
			// @HINT: Duplicate names are allowed, so the target makes the name unique.
			rel.PropertyName = uniqueName(used, JoinIdentifier(rel.Name, rel.Target))
			if !rel.Unresolved {
				ends = append(ends, endpoint{name, rel})
			}
		}
	}

	// @HINT: Step 1: pairs the author declared with `inverse_of`.
	for _, end := range ends {
		if end.rel.InverseOf == "" || strings.EqualFold(end.rel.InverseOf, "none") {
			continue
		}

		wanted := strings.TrimPrefix(end.rel.InverseOf, end.rel.Target+".")
		var found *endpoint
		var names []string
		for i, other := range ends {
			if other.entity != end.rel.Target || other.rel.Target != end.entity || other.rel == end.rel {
				continue
			}
			names = append(names, other.rel.Name)
			if other.rel.Name == wanted {
				found = &ends[i]
			}
		}
		if found == nil {
			return fmt.Errorf("%s declares inverse_of '%s' but %s has no such relationship to %s%s",
				end, end.rel.InverseOf, end.rel.Target, end.entity, didYouMean(wanted, names))
		}
		if other, taken := inverse[found.rel]; taken && other.rel != end.rel {
			return fmt.Errorf("%s and %s both declare to be the inverse of %s", other, end, found)
		}
		inverse[end.rel], inverse[found.rel] = *found, end
	}

	// @HINT: Relationships recorded by another entity need no storage of their own.
	for _, end := range ends {
		if end.rel.Through == "" {
			continue
		}
		for _, side := range []string{end.entity, end.rel.Target} {
			if !hasSingularLink(o.Entities[end.rel.Through], side) {
				return fmt.Errorf("%s goes through %s, but %s has no 'one' or 'zero..one' relationship to %s",
					end, end.rel.Through, end.rel.Through, side)
			}
		}
		derived[end.rel] = true
		if other, paired := inverse[end.rel]; paired {
			derived[other.rel] = true
		}
	}

	// @HINT: Step 2: pairs that can only mean one thing.
	if p.InferInverses {
		p.inferInverses(o, ends, inverse, derived)
	}

	// @HINT: Step 3: one link per pair (or per unpaired relationship).
	columns := make(map[string]map[string]bool)
	for _, name := range SortedKeys(o.Entities) {
		columns[name] = map[string]bool{"id": true}
		for _, property := range o.Entities[name].Properties {
			columns[name][NormalizeIdentifier(property.Name)] = true
		}
	}
	tables := make(map[string]bool)
	for name := range o.Entities {
		tables[NormalizeIdentifier(name)] = true
	}

	done := make(map[*Relationship]bool)
	for _, end := range ends {
		if done[end.rel] || derived[end.rel] {
			continue
		}
		done[end.rel] = true

		owner, kind := end, ManyToOne
		other, paired := inverse[end.rel]
		if paired {
			done[other.rel] = true
			owner, other, kind = p.chooseOwner(end, other)
		} else if end.rel.Cardinality.IsMany() {
			kind = ManyToMany
		}

		link := &Link{
			Kind:     kind,
			Owner:    owner.entity,
			Name:     owner.rel.Name,
			Target:   owner.rel.Target,
			Nullable: owner.rel.Cardinality == CardinalityZeroOrOne,
		}
		if paired {
			link.Inverse = other.rel.Name
		}
		if kind == ManyToMany {
			link.Junction = uniqueName(tables, JunctionTableName(owner.entity, *owner.rel, 1))
		} else {
			link.ForeignKey = uniqueName(columns[owner.entity], LimitIdentifier(JoinIdentifier(owner.rel.Name, owner.rel.Target)+"_id"))
		}
		o.Links = append(o.Links, link)
	}

	p.markCircularLinks(o)

	return nil
}

func hasSingularLink(entity *Entity, target string) bool {
	for _, rel := range entity.Relationships {
		if rel.Target == target && !rel.Cardinality.IsMany() {
			return true
		}
	}
	return false
}

func (p *YAMLParser) inferInverses(
	o *Ontology,
	ends []endpoint,
	inverse map[*Relationship]endpoint,
	derived map[*Relationship]bool,
) {
	open := make(map[string][]endpoint)
	for _, end := range ends {
		_, paired := inverse[end.rel]
		if paired || derived[end.rel] || strings.EqualFold(end.rel.InverseOf, "none") {
			continue
		}
		open[end.entity+"\x00"+end.rel.Target] = append(open[end.entity+"\x00"+end.rel.Target], end)
	}

	for _, key := range SortedKeys(open) {
		from, to, _ := strings.Cut(key, "\x00")
		if from >= to {
			// @INFO: Handled from the other side; self references need `inverse_of`.
			continue
		}
		forward, backward := open[key], open[to+"\x00"+from]
		switch {
		case len(backward) == 0:
			continue
		case len(forward) == 1 && len(backward) == 1:
			inverse[forward[0].rel], inverse[backward[0].rel] = backward[0], forward[0]
			o.Notes = append(o.Notes, fmt.Sprintf(
				"paired '%s' with '%s' as one link (use `inverse_of: none` to keep them apart)", forward[0], backward[0]))
		default:
			p.warn("%s and %s have several relationships between them; add `inverse_of` to say which ones belong together", from, to)
		}
	}
}

// @HINT: Decides which side of a pair stores the link.
func (p *YAMLParser) chooseOwner(a, b endpoint) (owner, other endpoint, kind LinkKind) {
	aMany, bMany := a.rel.Cardinality.IsMany(), b.rel.Cardinality.IsMany()
	aDeclares := a.rel.InverseOf != ""
	bDeclares := b.rel.InverseOf != ""

	switch {
	case aMany && bMany:
		if aDeclares && !bDeclares {
			return b, a, ManyToMany
		}
		return a, b, ManyToMany
	case bMany:
		return a, b, ManyToOne
	case aMany:
		return b, a, ManyToOne
	}

	// @HINT: One-to-one: the side that declares `inverse_of` does NOT hold the key.
	if aDeclares != bDeclares {
		if aDeclares {
			return b, a, OneToOne
		}
		return a, b, OneToOne
	}

	aMandatory, bMandatory := a.rel.Cardinality == CardinalityOne, b.rel.Cardinality == CardinalityOne
	if aMandatory != bMandatory {
		if aMandatory {
			return a, b, OneToOne
		}
		return b, a, OneToOne
	}

	if a.entity > b.entity {
		a, b = b, a
	}
	p.warn("'%s' and '%s' are one-to-one and neither side says which holds the foreign key; '%s' was picked (put `inverse_of` on the other side to decide)",
		a, b, b.entity)
	return b, a, OneToOne
}

/*
!

	@INFO:

	A cycle of NOT NULL foreign keys means no row can ever be inserted first.
	PostgreSQL and SQLite can postpone the check to the end of the
	transaction; MySQL can not.
*/
func (p *YAMLParser) markCircularLinks(o *Ontology) {
	mandatory := make(map[string][]string)
	for _, link := range o.Links {
		if link.ForeignKey != "" && !link.Nullable {
			mandatory[link.Owner] = append(mandatory[link.Owner], link.Target)
		}
	}

	reaches := func(from, to string) bool {
		seen, stack := map[string]bool{}, []string{from}
		for len(stack) > 0 {
			current := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if current == to {
				return true
			}
			if !seen[current] {
				seen[current] = true
				stack = append(stack, mandatory[current]...)
			}
		}
		return false
	}

	for _, link := range o.Links {
		if link.ForeignKey != "" && !link.Nullable && reaches(link.Target, link.Owner) {
			link.Circular = true
			p.warn("%s.%s -> %s is part of a cycle of mandatory relationships; MySQL can never insert the first row, consider 'zero..one'",
				link.Owner, link.Name, link.Target)
		}
	}
}

// @HINT: The link stored on `entity` for this relationship, if there is one.
func (o *Ontology) OwnedLink(entity string, rel *Relationship) *Link {
	for _, link := range o.Links {
		if link.ForeignKey != "" && link.Owner == entity && link.Name == rel.Name && link.Target == rel.Target {
			return link
		}
	}
	return nil
}
