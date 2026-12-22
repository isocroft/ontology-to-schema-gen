package generator

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/isocroft/ontology-to-schema-gen/ontology"
)

/*
!

	@INFO:

	The document is built as a tree and written by the YAML library, so that
	values such as `yes`, `1.0` or `a: b` are always quoted properly.
	`object` keeps its keys in the order they are set (a Go map would not).
*/
type object struct {
	node *yaml.Node
}

func newObject() object {
	return object{&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}}
}

func toNode(value any) *yaml.Node {
	switch v := value.(type) {
	case object:
		return v.node
	case []object:
		list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range v {
			list.Content = append(list.Content, item.node)
		}
		return list
	}
	if number, isFloat := value.(float64); isFloat {
		// @HINT: 99999999.99 rather than 9.999999999e+07
		return &yaml.Node{Kind: yaml.ScalarNode, Value: strconv.FormatFloat(number, 'f', -1, 64)}
	}
	node := &yaml.Node{}
	if err := node.Encode(value); err != nil {
		// @NOTE: Only strings, numbers, booleans and string lists get here.
		panic(err)
	}
	return node
}

func (o object) set(key string, value any) object {
	o.node.Content = append(o.node.Content, toNode(key), toNode(value))
	return o
}

func (o object) isEmpty() bool { return len(o.node.Content) == 0 }

func schemaRef(name string) object {
	return newObject().set("$ref", "#/components/schemas/"+name)
}

func GenerateOpenAPI(ontologyName string, o *ontology.Ontology) string {
	info := newObject().
		set("title", ontology.CapitalizeWordsManual(strings.ToLower(ontologyName))+" API").
		set("version", "1.0.0").
		set("description", fmt.Sprintf("Generated from %s ontology.", strings.ToLower(ontologyName)))

	schemas := newObject()

	for _, name := range ontology.SortedKeys(o.Entities) {
		schemas.set(name, entitySchema(o, o.Entities[name]))
	}

	for _, name := range ontology.SortedKeys(o.Enums) {
		schemas.set(name, newObject().set("type", "string").set("enum", o.Enums[name].Values))
	}

	components := newObject().set("schemas", schemas)

	root := newObject().
		set("openapi", "3.0.3").
		set("info", info)

	if tags := openAPITags(o); len(tags) > 0 {
		root.set("tags", tags)
	}

	// @NOTE: `paths` is mandatory in OpenAPI 3.0, even when it is empty.
	paths := openAPIPaths(o)
	root.set("paths", paths)
	if !paths.isEmpty() {
		components.set("responses", problemResponses())
	}
	root.set("components", components)

	var b strings.Builder
	encoder := yaml.NewEncoder(&b)
	encoder.SetIndent(2)
	if err := encoder.Encode(root.node); err != nil {
		panic(err)
	}
	encoder.Close()
	return b.String()
}

func entitySchema(o *ontology.Ontology, entity *ontology.Entity) object {
	schema := newObject().set("type", "object")

	if entity.Description != "" {
		schema.set("description", entity.Description)
	}

	properties := newObject()
	var required []string
	used := make(map[string]bool)

	if entity.Property("id") == nil {
		// @HINT: The SQL schema adds the same key.
		properties.set("id", newObject().set("type", "string").set("format", "uuid"))
		required = append(required, "id")
		used["id"] = true
	}

	for i := range entity.Properties {
		property := &entity.Properties[i]
		properties.set(property.Name, propertySchema(o, property))
		used[property.Name] = true

		mandatory := property.IsRequired() || !o.EntityFieldType(entity, property).Nullable
		if mandatory || property.Name == "id" {
			required = append(required, property.Name)
		}
	}

	for _, relationship := range entity.Relationships {
		if relationship.Unresolved {
			continue
		}

		if link := o.OwnedLink(entity.Name, relationship); link != nil && !used[link.ForeignKey] {
			key := foreignKeySchema(o, link.Target)
			if link.Nullable {
				key.set("nullable", true)
			} else {
				required = append(required, link.ForeignKey)
			}
			properties.set(link.ForeignKey, key)
			used[link.ForeignKey] = true
		}

		/*!
		  @NOTE:

		  The embedded entity is never `required`: entities refer to each
		  other, so a fully expanded document would never end.
		*/
		if !used[relationship.PropertyName] {
			properties.set(relationship.PropertyName, relationshipSchema(relationship))
			used[relationship.PropertyName] = true
		}
	}

	if len(required) > 0 {
		schema.set("required", required)
	}
	schema.set("properties", properties)

	if c := o.Characteristics[entity.Name]; c != nil {
		if len(c.Invariants) > 0 {
			schema.set("x-invariants", rulesObject(c.Invariants))
		}
		if c.Lifecycle != nil {
			transitions := newObject()
			for _, transition := range c.Lifecycle.Transitions {
				transitions.set(transition.From, append([]string{}, transition.To...))
			}
			schema.set("x-lifecycle", newObject().
				set("property", c.Lifecycle.Property).
				set("initial", c.Lifecycle.Initial).
				set("transitions", transitions))
		}
	}

	return schema
}

func rulesObject(rules []ontology.Rule) object {
	result := newObject()
	for _, rule := range rules {
		result.set(rule.Name, rule.Source)
	}
	return result
}

func foreignKeySchema(o *ontology.Ontology, target string) object {
	if id := o.Entities[target].Property("id"); id != nil {
		return typeSchema(id.Type)
	}
	return typeSchema("uuid")
}

func relationshipSchema(r *ontology.Relationship) object {
	switch {
	case r.Cardinality.IsMany():
		schema := newObject().set("type", "array").set("items", schemaRef(r.Target))
		if r.Cardinality == ontology.CardinalityOneOrMany {
			schema.set("minItems", 1)
		}
		return schema

	case r.Cardinality == ontology.CardinalityZeroOrOne:
		return newObject().set("nullable", true).set("allOf", []object{schemaRef(r.Target)})

	default:
		return schemaRef(r.Target)
	}
}

func propertySchema(o *ontology.Ontology, property *ontology.Property) object {
	nullable := property.Nullable != nil && *property.Nullable

	if enum, exists := o.Enums[property.Type]; exists {
		// @NOTE: OpenAPI 3.0 ignores everything next to a `$ref`, hence the `allOf`.
		if !nullable && !property.Unique && property.Default == nil && property.Description == "" {
			return schemaRef(enum.Name)
		}
		schema := newObject()
		if property.Description != "" {
			schema.set("description", property.Description)
		}
		if nullable {
			schema.set("nullable", true)
		}
		schema.set("allOf", []object{schemaRef(enum.Name)})
		if property.Default != nil {
			schema.set("default", *property.Default)
		}
		if property.Unique {
			schema.set("x-unique", true)
		}
		return schema
	}

	var schema object
	if value, isJSON := property.Constraint(ontology.ConstraintJSON); isJSON {
		shape, _, _ := ontology.ParseShape(value) // @INFO: Already checked by the parser.
		schema = shapeSchema(shape)
	} else {
		schema = typeSchema(property.Type)
	}

	if property.Description != "" {
		schema.set("description", property.Description)
	}
	if nullable {
		schema.set("nullable", true)
	}
	if property.Default != nil {
		schema.set("default", defaultValue(o.FieldType(property), *property.Default))
	}
	addConstraints(schema, property)
	if property.Unique {
		schema.set("x-unique", true)
	}
	return schema
}

func defaultValue(t ontology.FieldType, text string) any {
	switch t.Kind {
	case ontology.KindNumber:
		if number, err := strconv.ParseInt(text, 10, 64); err == nil {
			return number
		}
		if number, err := strconv.ParseFloat(text, 64); err == nil {
			return number
		}
	case ontology.KindBool:
		if value, err := strconv.ParseBool(text); err == nil {
			return value
		}
	}
	return text
}

func typeSchema(typeName string) object {
	schema := newObject()

	switch strings.ToLower(typeName) {
	case "uuid":
		return schema.set("type", "string").set("format", "uuid")
	case "datetime", "timestamp":
		return schema.set("type", "string").set("format", "date-time")
	case "date":
		return schema.set("type", "string").set("format", "date")
	case "string", "text":
		return schema.set("type", "string")
	case "time":
		return schema.set("type", "string").set("format", "time")
	case "integer", "int":
		return schema.set("type", "integer")
	case "int32", "int64":
		return schema.set("type", "integer").set("format", strings.ToLower(typeName))
	case "float", "double":
		return schema.set("type", "number").set("format", strings.ToLower(typeName))
	case "decimal", "number":
		return schema.set("type", "number")
	case "boolean", "bool":
		return schema.set("type", "boolean")
	case "object", "json":
		return schema.set("type", "object")
	default:
		return schema.set("type", "string").set("x-ontology-type", typeName)
	}
}

func shapeSchema(shape *ontology.Shape) object {
	schema := newObject().set("type", shape.Type)

	if shape.Type == "array" {
		return schema.set("items", shapeSchema(shape.Items))
	}
	if len(shape.Fields) == 0 {
		return schema
	}

	properties := newObject()
	var required []string
	for _, field := range shape.Fields {
		properties.set(field.Name, shapeSchema(field.Shape))
		if !field.Optional {
			required = append(required, field.Name)
		}
	}
	if len(required) > 0 {
		schema.set("required", required)
	}
	return schema.set("properties", properties)
}

// @INFO: The parser has already rejected constraint values that can not be read.
func addConstraints(schema object, property *ontology.Property) {
	_, hasMin := property.Constraint(ontology.ConstraintMin)
	_, hasMax := property.Constraint(ontology.ConstraintMax)

	for _, constraint := range property.Constraints {
		switch constraint.Kind {
		case ontology.ConstraintRegex:
			pattern, flags := ontology.RegexParts(constraint.Value)
			schema.set("pattern", pattern)
			if flags != "" {
				schema.set("x-pattern-flags", flags)
			}

		case ontology.ConstraintURI:
			if strings.EqualFold(constraint.Value, "email") {
				schema.set("format", "email")
			} else {
				schema.set("format", "uri")
			}

		case ontology.ConstraintE164:
			schema.set("pattern", ontology.PatternE164).set("x-format", "E.164")

		case ontology.ConstraintPrecision:
			precision, scale, _ := ontology.ParsePrecision(constraint.Value)
			// @HINT: NUMERIC(10, 2) holds at most 99999999.99
			limit, _ := strconv.ParseFloat("0"+strings.Repeat("9", precision-scale)+"."+strings.Repeat("9", scale)+"0", 64)
			if precision <= 15 {
				if !hasMin {
					schema.set("minimum", -limit)
				}
				if !hasMax {
					schema.set("maximum", limit)
				}
			}
			schema.set("x-precision", precision).set("x-scale", scale)

		case ontology.ConstraintMin, ontology.ConstraintMax:
			key := map[string]string{ontology.ConstraintMin: "minimum", ontology.ConstraintMax: "maximum"}[constraint.Kind]
			schema.set(key, defaultValue(ontology.FieldType{Kind: ontology.KindNumber}, constraint.Value))

		case ontology.ConstraintMinLength, ontology.ConstraintMaxLength:
			key := map[string]string{ontology.ConstraintMinLength: "minLength", ontology.ConstraintMaxLength: "maxLength"}[constraint.Kind]
			schema.set(key, defaultValue(ontology.FieldType{Kind: ontology.KindNumber}, constraint.Value))

		case ontology.ConstraintJSON:
			// @INFO: Already part of the schema.

		default:
			if constraint.Kind != "" {
				schema.set("x-constraint-"+ontology.NormalizeIdentifier(constraint.Kind), constraint.Value)
			}
		}
	}
}
