package ontology

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type YAMLParser struct {
	Warnings []string

	// @HINT: Pair `A -> B` with `B -> A`
	//		  even without an explicit `inverse_of`.
	InferInverses bool
}

type MapEntry struct {
	Key   *yaml.Node
	Value *yaml.Node
}

// @HINT: Contents of the root `ontology.yml` file.
type manifest struct {
	name        string
	description string
	entities    []string
	enums       []string
	actors      []Actor
}

func NewYAMLParser() *YAMLParser {
	return &YAMLParser{InferInverses: true}
}

func (p *YAMLParser) warn(format string, args ...any) {
	p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...))
}

// @HINT: Returns every document in the file (YAML allows many, split by `---`).
func (p *YAMLParser) parseFile(path string) ([]*yaml.Node, error) {
	/*!
	  @TODO:

	  Using `os.ReadFile(...)` for now. Will need to
	  change to something else for larger YAML files.
	*/
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("unable to parse file (%s); reason: %w", path, err)
	}

	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	decoder := yaml.NewDecoder(strings.NewReader(quoteConstraints(string(data))))

	var documents []*yaml.Node

	for {
		var root yaml.Node

		err := decoder.Decode(&root)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("unable to parse file (%s); reason: %w", path, err)
		}

		if len(root.Content) > 0 && root.Content[0].Tag != "!!null" {
			documents = append(documents, root.Content[0])
		}
	}

	if len(documents) == 0 {
		p.warn("%s: skipped, the file is empty", path)
	}

	return documents, nil
}

func yamlFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// @HINT: `.git`, `.github` and friends never hold ontology files.
			if path != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".yml", ".yaml":
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

func (p *YAMLParser) ParseDirectory(dir string) (*Ontology, error) {
	ontology := &Ontology{
		Entities:        make(map[string]*Entity),
		Enums:           make(map[string]*Enum),
		Characteristics: make(map[string]*Characteristic),
	}

	fail := func(err error) (*Ontology, error) {
		return nil, fmt.Errorf("failed to complete parsing for ontology definitions in (%s); reason: %w", dir, err)
	}

	files, err := yamlFiles(dir)
	if err != nil {
		return fail(err)
	}

	var root *manifest
	var specs []specDocument

	for _, path := range files {
		documents, err := p.parseFile(path)
		if err != nil {
			return fail(err)
		}

		for _, document := range documents {
			known := false

			for _, entry := range MappingEntries(document) {
				switch entry.Key.Value {
				case "entity":
					entity, err := p.parseEntity(document, path)
					if err != nil {
						return fail(fmt.Errorf("%s: %w", path, err))
					}
					if _, exists := ontology.Entities[entity.Name]; exists {
						return fail(fmt.Errorf("%s: duplicate entity definition '%s'", path, entity.Name))
					}
					ontology.Entities[entity.Name] = entity

				case "enum":
					enum, err := p.parseEnum(document)
					if err != nil {
						return fail(fmt.Errorf("%s: %w", path, err))
					}
					if _, exists := ontology.Enums[enum.Name]; exists {
						return fail(fmt.Errorf("%s: duplicate enum definition '%s'", path, enum.Name))
					}
					ontology.Enums[enum.Name] = enum

				case "ontology":
					if root != nil {
						return fail(fmt.Errorf("%s: more than one 'ontology' manifest found", path))
					}
					root = parseManifest(entry.Value)

				// @HINT: Specs refer to entities, so they wait until all entities are known.
				case "characteristic", "behaviour", "behavior":
					specs = append(specs, specDocument{path: path, kind: entry.Key.Value, node: entry.Value})

				default:
					continue
				}
				known = true
			}

			if !known {
				p.warn("%s: skipped, no 'ontology', 'entity', 'enum', 'characteristic' or 'behaviour' key found", path)
			}
		}
	}

	if len(ontology.Entities) == 0 {
		return fail(errors.New("no entity definitions found"))
	}

	if err := p.applyManifest(ontology, root); err != nil {
		return fail(err)
	}
	if err := p.checkReferences(ontology); err != nil {
		return fail(err)
	}
	if err := p.reconcile(ontology); err != nil {
		return fail(err)
	}
	if err := p.parseSpecs(ontology, specs); err != nil {
		return fail(err)
	}

	ontology.Warnings = append(ontology.Warnings, p.Warnings...)

	return ontology, nil
}

func parseManifest(node *yaml.Node) *manifest {
	result := &manifest{
		name:        StringValue(MappingValue(node, "name")),
		description: StringValue(MappingValue(node, "description")),
		entities:    SequenceStrings(MappingValue(node, "entities")),
		enums:       SequenceStrings(MappingValue(node, "enums")),
	}

	// @HINT: `actors:` is either a list of names or a `name: description` mapping.
	actors := MappingValue(node, "actors")
	for _, name := range SequenceStrings(actors) {
		result.actors = append(result.actors, Actor{Name: name})
	}
	for _, entry := range MappingEntries(actors) {
		result.actors = append(result.actors, Actor{Name: entry.Key.Value, Description: StringValue(entry.Value)})
	}

	return result
}

func (p *YAMLParser) applyManifest(o *Ontology, m *manifest) error {
	for _, name := range SortedKeys(o.Enums) {
		if _, exists := o.Entities[name]; exists {
			return fmt.Errorf("'%s' is defined both as an entity and as an enum", name)
		}
	}

	if m == nil {
		return nil
	}

	o.Name, o.Description, o.Actors = m.name, m.description, m.actors

	compare := func(kind string, listed, defined []string) {
		if listed == nil {
			return
		}
		for _, name := range listed {
			if !contains(defined, name) {
				p.warn("manifest lists %s '%s' but no file defines it%s", kind, name, didYouMean(name, defined))
			}
		}
		for _, name := range defined {
			if !contains(listed, name) {
				p.warn("%s '%s' is defined but the manifest does not list it", kind, name)
			}
		}
	}

	compare("entity", m.entities, SortedKeys(o.Entities))
	compare("enum", m.enums, SortedKeys(o.Enums))

	return nil
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// @HINT: Types that need no enum; the keys are lower case.
var builtinTypes = map[string]bool{
	"uuid": true, "string": true, "text": true,
	"datetime": true, "timestamp": true, "date": true, "time": true,
	"integer": true, "int": true, "int32": true, "int64": true,
	"float": true, "double": true, "decimal": true, "number": true,
	"boolean": true, "bool": true,
	"object": true, "json": true,
}

func (p *YAMLParser) checkType(o *Ontology, owner string, property *Property) error {
	enum, isEnum := o.Enums[property.Type]

	if !isEnum && !builtinTypes[strings.ToLower(property.Type)] {
		candidates := append(SortedKeys(o.Enums), SortedKeys(builtinTypes)...)
		p.warn("%s.%s has unknown type '%s' and is treated as a string%s",
			owner, property.Name, property.Type, didYouMean(property.Type, candidates))
	}

	if property.Default != nil && isEnum && !enum.Has(*property.Default) {
		return fmt.Errorf("default '%s' of %s.%s is not a value of enum '%s'", *property.Default, owner, property.Name, enum.Name)
	}

	return nil
}

func (p *YAMLParser) checkReferences(o *Ontology) error {
	entityNames := SortedKeys(o.Entities)
	tables := make(map[string]string)

	for _, name := range entityNames {
		entity := o.Entities[name]

		table := NormalizeIdentifier(name)
		if other, exists := tables[table]; exists {
			return fmt.Errorf("entities '%s' and '%s' both map to the table name '%s'", other, name, table)
		}
		tables[table] = name

		columns := make(map[string]string)
		for i := range entity.Properties {
			property := &entity.Properties[i]
			column := NormalizeIdentifier(property.Name)
			if other, exists := columns[column]; exists {
				return fmt.Errorf("properties '%s' and '%s' of entity '%s' both map to the column name '%s'", other, property.Name, name, column)
			}
			columns[column] = property.Name

			if err := p.checkType(o, name, property); err != nil {
				return err
			}
		}

		for _, relationship := range entity.Relationships {
			if _, exists := o.Entities[relationship.Target]; !exists {
				relationship.Unresolved = true
				p.warn("%s.%s targets '%s' which is not defined, so it is left out of the generated files%s",
					name, relationship.Name, relationship.Target, didYouMean(relationship.Target, entityNames))
			}
			if relationship.Through != "" {
				if _, exists := o.Entities[relationship.Through]; !exists {
					return fmt.Errorf("%s.%s goes through '%s' which is not defined%s",
						name, relationship.Name, relationship.Through, didYouMean(relationship.Through, entityNames))
				}
			}
		}
	}

	return nil
}

// @HINT: A misspelt key must be loud; YAML itself would just ignore it.
func unknownKeys(node *yaml.Node, allowed ...string) []string {
	var unknown []string
	for _, entry := range MappingEntries(node) {
		if !contains(allowed, entry.Key.Value) {
			unknown = append(unknown, fmt.Sprintf("'%s' (line %d%s)",
				entry.Key.Value, entry.Key.Line, didYouMean(entry.Key.Value, allowed)))
		}
	}
	return unknown
}

func (p *YAMLParser) parseEntity(root *yaml.Node, path string) (*Entity, error) {
	node := MappingValue(root, "entity")

	if node == nil {
		return nil, errors.New("issue while attempting to parse entity; reason: missing entity")
	}

	entity := &Entity{
		Name:          StringValue(MappingValue(node, "name")),
		Description:   StringValue(MappingValue(node, "description")),
		Properties:    []Property{},
		Relationships: []*Relationship{},
	}

	if entity.Name == "" {
		return nil, errors.New("issue while attempting to parse entity; reason: entity name is required")
	}

	for _, key := range unknownKeys(node, "name", "description", "properties", "relationships") {
		p.warn("%s: ignored unknown key %s", path, key)
	}

	properties, err := p.parseProperties(entity.Name, MappingValue(node, "properties"))
	if err != nil {
		return nil, fmt.Errorf("issue while attempting to parse entity; %w", err)
	}
	entity.Properties = properties

	relationships := MappingValue(node, "relationships")
	if relationships != nil && relationships.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("issue while attempting to parse entity; reason: relationships of '%s' must be a mapping", entity.Name)
	}

	seen := make(map[string]int)

	/*!
	  @NOTE:

	  DO NOT convert this mapping into `map[string]yaml.Node`.
	  This is so that duplicate relationship keys always survive.
	*/
	for _, entry := range MappingEntries(relationships) {
		name := entry.Key.Value
		relationship, err := p.parseEntityRelationship(name, entry.Value)
		if err != nil {
			return nil, fmt.Errorf("issue while attempting to parse entity; reason: %w", err)
		}

		// @INFO: Same name + different target is how the ontology is written; that is fine.
		key := name + " -> " + relationship.Target
		if seen[key]++; seen[key] > 1 {
			p.warn("%s: relationship '%s' is declared %d times", path, key, seen[key])
		}

		entity.Relationships = append(entity.Relationships, &relationship)
	}

	return entity, nil
}

func (p *YAMLParser) parseProperties(owner string, node *yaml.Node) ([]Property, error) {
	result := []Property{}

	if node == nil {
		return result, nil
	}
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("reason: properties of '%s' must be a mapping", owner)
	}

	seen := make(map[string]bool)

	for _, entry := range MappingEntries(node) {
		name := entry.Key.Value
		if seen[name] {
			return nil, fmt.Errorf("reason: property '%s' of '%s' is declared twice (line %d)", name, owner, entry.Key.Line)
		}
		seen[name] = true

		property, err := p.parseEntityProperty(owner, name, entry.Value)
		if err != nil {
			return nil, err
		}
		result = append(result, property)
	}

	return result, nil
}

func (p *YAMLParser) parseEntityProperty(
	owner string,
	name string,
	node *yaml.Node,
) (Property, error) {
	label := owner + "." + name
	typeNode := MappingValue(node, "type")

	prop := Property{
		Name:        name,
		Type:        StringValue(typeNode),
		Description: StringValue(MappingValue(node, "description")),
		Unique:      BoolValue(MappingValue(node, "unique")),
	}

	// @HINT: Shorthand: `rider_id: uuid`
	if node.Kind == yaml.ScalarNode {
		prop.Type = StringValue(node)
	}

	if prop.Type == "" {
		return prop, fmt.Errorf("cannot process entity property; reason: property '%s' has no type", label)
	}

	for _, key := range unknownKeys(node, "type", "description", "unique", "nullable", "default", "constraint") {
		p.warn("%s: ignored unknown key %s", label, key)
	}

	if nullable := MappingValue(node, "nullable"); nullable != nil {
		value := BoolValue(nullable)
		prop.Nullable = &value
	} else if typeNode != nil && strings.Contains(strings.ToLower(typeNode.LineComment), "not null") {
		// @NOTE: A comment is not a rule; ask for the real thing.
		p.warn("%s: the comment says 'not null' but nothing enforces it; add `nullable: false`", label)
	}

	if value := MappingValue(node, "default"); value != nil && value.Kind == yaml.ScalarNode {
		text := value.Value
		prop.Default = &text
	}

	constraints, err := p.parseConstraints(label, MappingValue(node, "constraint"))
	if err != nil {
		return prop, fmt.Errorf("cannot process entity property; %w", err)
	}
	prop.Constraints = constraints

	return prop, nil
}

func (p *YAMLParser) parseEntityRelationship(
	name string,
	node *yaml.Node,
) (Relationship, error) {
	target := StringValue(MappingValue(node, "target"))

	if target == "" {
		return Relationship{}, fmt.Errorf("cannot process entity relationship; reason: relationship '%s' has no target", name)
	}

	for _, key := range unknownKeys(node, "target", "cardinality", "inverse_of", "through", "description") {
		p.warn("relationship '%s': ignored unknown key %s", name, key)
	}

	c, err := ParseCardinality(StringValue(MappingValue(node, "cardinality")))
	if err != nil {
		return Relationship{}, fmt.Errorf("cannot process entity relationship; reason: %w for relationship '%s'", err, name)
	}

	return Relationship{
		Name:        name,
		Target:      target,
		Cardinality: c,
		InverseOf:   StringValue(MappingValue(node, "inverse_of")),
		Through:     StringValue(MappingValue(node, "through")),
	}, nil
}

func (p *YAMLParser) parseEnum(
	root *yaml.Node,
) (*Enum, error) {
	node := MappingValue(root, "enum")

	if node == nil {
		return nil, errors.New("cannot process enum value; reason: missing enum")
	}

	name := StringValue(MappingValue(node, "name"))

	if name == "" {
		return nil, errors.New("cannot process enum value; reason: enum name is required")
	}

	values := SequenceStrings(
		MappingValue(node, "values"),
	)

	if len(values) == 0 {
		return nil, fmt.Errorf("cannot process enum value; reason: enum '%s' has no values", name)
	}

	seen := make(map[string]bool)
	for _, value := range values {
		if value == "" || seen[value] {
			return nil, fmt.Errorf("cannot process enum value; reason: enum '%s' has an empty or repeated value '%s'", name, value)
		}
		seen[value] = true
	}

	return &Enum{
		Name:   name,
		Values: values,
	}, nil
}

func MappingEntries(node *yaml.Node) []MapEntry {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}

	/*!
	  @HINT:

	  Single the key-value pairs number half of `node.Content`,
	  makes a slice half the size of `node.Content`
	*/
	entries := make([]MapEntry, 0, len(node.Content)/2)

	for i := 0; i < len(node.Content); i += 2 {
		entries = append(entries, MapEntry{
			Key:   node.Content[i],
			Value: node.Content[i+1],
		})
	}

	return entries
}

func MappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}

	for i := 0; i < len(node.Content); i += 2 {
		k := node.Content[i]
		v := node.Content[i+1]

		if k.Value == key {
			// @HINT: `key:` with nothing after it is the same as leaving the key out.
			if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
				return nil
			}
			return v
		}
	}

	return nil
}

func MappingValues(node *yaml.Node, key string) []*yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}

	result := make([]*yaml.Node, 0)

	for i := 0; i < len(node.Content); i += 2 {
		k := node.Content[i]
		v := node.Content[i+1]

		if k.Value == key {
			result = append(result, v)
		}
	}

	return result
}

func StringValue(node *yaml.Node) string {
	if node == nil || node.Kind != yaml.ScalarNode {
		return ""
	}

	return strings.TrimSpace(node.Value)
}

func BoolValue(node *yaml.Node) bool {
	if node == nil || node.Kind != yaml.ScalarNode {
		return false
	}

	/*!
	  @HINT:

	  strconv.ParseBool handles "1", "t", "T", "TRUE",
	  "true", "True", "0", "f", "F", "FALSE", "false",
	  "False"
	*/
	val, err := strconv.ParseBool(strings.TrimSpace(node.Value))

	if err == nil {
		return val
	}

	/*!
	  @HINT:

	  Handle additional standard YAML 1.1 boolean
	  representations ("yes", "no", "on", "off")
	*/
	switch strings.ToLower(strings.TrimSpace(node.Value)) {
	case "yes", "on":
		return true
	default:
		return false
	}
}

func SequenceStrings(node *yaml.Node) []string {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}

	values := make([]string, 0, len(node.Content))

	for _, item := range node.Content {
		values = append(values, strings.TrimSpace(item.Value))
	}

	return values
}
