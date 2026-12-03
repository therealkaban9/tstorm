package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"
)

func yamlFieldName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
	return name
}

// Schema returns the JSON Schema for the YAML document before environment expansion.
// Cross-reference and runtime constraints are checked separately by Validate.
func Schema() ([]byte, error) {
	defs := map[string]any{}
	root := schemaType(reflect.TypeFor[Scenario](), defs)
	return json.MarshalIndent(map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"$ref":    root["$ref"],
		"$defs":   defs,
		"title":   "tstorm/v1 Scenario",
	}, "", "  ")
}

func schemaType(t reflect.Type, defs map[string]any) map[string]any {
	if t.Kind() == reflect.Pointer {
		return schemaType(t.Elem(), defs)
	}
	switch {
	case t == reflect.TypeFor[time.Duration]():
		return map[string]any{"type": "string", "description": "Go duration, e.g. 10ms or 5m"}
	case t.Kind() == reflect.Struct:
		ref := map[string]any{"$ref": "#/$defs/" + t.Name()}
		if _, ok := defs[t.Name()]; ok {
			return ref
		}
		props := map[string]any{}
		def := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		defs[t.Name()] = def
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			name := yamlFieldName(field)
			if field.PkgPath == "" && name != "-" {
				props[name] = schemaType(field.Type, defs)
			}
		}
		switch t.Name() {
		case "Scenario":
			def["required"] = []string{"apiVersion", "kind", "metadata", "profiles", "generators", "exporters", "pipelines"}
			props["apiVersion"] = map[string]any{"const": APIVersion}
			props["kind"] = map[string]any{"const": Kind}
			props["pipelines"] = map[string]any{"type": "array", "minItems": 1, "items": schemaType(reflect.TypeFor[Pipeline](), defs)}
		case "Metadata":
			def["required"] = []string{"name"}
		case "Pipeline":
			def["required"] = []string{"name", "signal", "generator", "profile", "rate_unit", "batch", "queue", "exporters"}
		case "Profile", "Generator", "Exporter":
			def["required"] = []string{"type"}
		}
		return ref
	case t.Kind() == reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaType(t.Elem(), defs)}
	case t.Kind() == reflect.Slice:
		return map[string]any{"type": "array", "items": schemaType(t.Elem(), defs)}
	}

	typ := "string"
	switch t.Kind() {
	case reflect.Bool:
		typ = "boolean"
	case reflect.Int, reflect.Int64:
		typ = "integer"
	case reflect.Float64:
		typ = "number"
	}
	if typ == "string" {
		return map[string]any{"type": typ}
	}
	return map[string]any{
		"anyOf": []any{
			map[string]any{"type": typ},
			map[string]any{"type": "string", "pattern": "^\\$\\{[A-Za-z_][A-Za-z0-9_]*\\}$"},
		},
	}
}
