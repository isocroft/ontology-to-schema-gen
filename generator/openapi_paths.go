package generator

import (
	"strconv"
	"strings"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
)

func openAPITags(o *ontology.Ontology) []object {
	seen := make(map[string]bool)
	var tags []object
	for _, b := range o.Behaviours {
		if b.HTTP != nil && b.Context != "" && !seen[b.Context] {
			seen[b.Context] = true
			tags = append(tags, newObject().set("name", b.Context))
		}
	}
	return tags
}

// @HINT: Every behaviour with an `http` binding becomes one operation.
func openAPIPaths(o *ontology.Ontology) object {
	byPath := make(map[string][]*ontology.Behaviour)
	for _, b := range o.Behaviours {
		if b.HTTP != nil {
			byPath[b.HTTP.Path] = append(byPath[b.HTTP.Path], b)
		}
	}

	paths := newObject()
	for _, path := range ontology.SortedKeys(byPath) {
		item := newObject()
		for _, b := range byPath[path] {
			item.set(strings.ToLower(b.HTTP.Method), operation(o, b))
		}
		paths.set(path, item)
	}
	return paths
}

func operation(o *ontology.Ontology, b *ontology.Behaviour) object {
	op := newObject().set("operationId", strings.ToLower(b.Name[:1])+b.Name[1:])

	if b.Context != "" {
		op.set("tags", []string{b.Context})
	}
	if b.Description != "" {
		op.set("description", b.Description)
	}

	inPath := make(map[string]bool)
	var parameters []object
	for _, name := range b.HTTP.Parameters() {
		inPath[name] = true
		schema := foreignKeySchema(o, b.Entity)
		if property := b.InputProperty(name); property != nil {
			schema = propertySchema(o, property)
		}
		parameters = append(parameters, newObject().
			set("name", name).set("in", "path").set("required", true).set("schema", schema))
	}
	if len(parameters) > 0 {
		op.set("parameters", parameters)
	}

	properties := newObject()
	var required []string
	for i := range b.Input {
		property := &b.Input[i]
		if inPath[property.Name] {
			continue
		}
		properties.set(property.Name, propertySchema(o, property))
		if property.IsRequired() && property.Default == nil {
			required = append(required, property.Name)
		}
	}

	if !properties.isEmpty() {
		body := newObject().set("type", "object")
		if len(required) > 0 {
			body.set("required", required)
		}
		body.set("properties", properties)
		op.set("requestBody", newObject().
			set("required", len(required) > 0).
			set("content", jsonContent(body)))
	}

	success := newObject().set("description", "The "+b.Entity+" after "+b.Name+".")
	if b.HTTP.Success != 204 {
		success.set("content", jsonContent(schemaRef(b.Entity)))
	}
	responses := newObject().set(strconv.Itoa(b.HTTP.Success), success)

	reuse := func(status, name string) {
		responses.set(status, newObject().set("$ref", "#/components/responses/"+name))
	}
	if len(b.Actors) > 0 {
		reuse("403", "Forbidden")
	}
	if len(parameters) > 0 {
		reuse("404", "NotFound")
	}
	if len(b.Requires) > 0 {
		reuse("409", "RuleViolation")
	}
	if !properties.isEmpty() {
		reuse("422", "InvalidInput")
	}
	op.set("responses", responses)

	if len(b.Actors) > 0 {
		op.set("x-actors", b.Actors)
	}
	if len(b.Requires) > 0 {
		op.set("x-requires", rulesObject(b.Requires))
	}
	if len(b.Ensures) > 0 {
		op.set("x-ensures", rulesObject(b.Ensures))
	}
	if b.Idempotent {
		op.set("x-idempotent", true)
	}
	if len(b.Emits) > 0 {
		op.set("x-emits", b.Emits)
	}
	return op
}

func jsonContent(schema object) object {
	return newObject().set("application/json", newObject().set("schema", schema))
}

func problemResponses() object {
	problem := func(description string) object {
		return newObject().
			set("description", description).
			set("content", jsonContent(newObject().
				set("type", "object").
				set("required", []string{"error"}).
				set("properties", newObject().
					set("error", newObject().set("type", "string")).
					set("rule", newObject().
						set("type", "string").
						set("description", "Name of the rule that does not hold.")))))
	}
	return newObject().
		set("Forbidden", problem("The actor may not perform this behaviour.")).
		set("NotFound", problem("The entity does not exist.")).
		set("RuleViolation", problem("A rule that the behaviour requires does not hold.")).
		set("InvalidInput", problem("The input does not match the schema."))
}
